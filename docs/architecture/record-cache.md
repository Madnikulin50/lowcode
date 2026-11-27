# Record cache: кэширование чтений compose-записей

Кэш-слой между `compose/service` и DAL для горячих чтений: большие списки записей
(`record.Find`/`FindN`), агрегаты/дашборды (`record.Report`, chart data), позднее —
чтения по ID. Цель: не ходить в PostgreSQL повторно за тем же результатом и
схлопывать параллельные одинаковые запросы (singleflight).

## Принцип: generation-инвалидация, а не удаление ключей

У каждого модуля есть монотонный **generation-счётчик**. Любая успешная запись в
модуль (create/update/delete/undelete, в т.ч. bulk, iterator, synthetic)
инкрементирует его. Каждая кэш-запись хранит generation на момент выборки
(`Entry.Gen`) и валидна, только пока `Entry.Gen == текущий Generation(module)`.
Промах проверяется за O(1), перебирать ключи не нужно.

Явной инвалидации нет — записи «протухают» сами при несовпадении generation.
Read-your-writes: запись бампит счётчик немедленно после успешного DAL-апдейта,
поэтому читатель после чужого изменения получит промах и свежие данные.

### Где живут счётчики (важное отклонение от первоначального плана)

Счётчики живут **в backend кэша**, а не в таблице PostgreSQL:

- `memory`-backend (single-pod): счётчики в мапе процесса — ноль SQL на
  generation-проверку при каждом hit.
- `redis`-backend (multi-pod, этап 6): `INCR` в общем Redis — все pod'ы видят
  бампы друг друга.

Причины: DAL-записи и `store.Tx` идут по разным коннекциям (бамп «в той же
транзакции» потребовал бы вмешательства в DAL), а рестарт pod'а обнуляет и кэш,
и счётчики — консистентно. Пропущенный бамп (краш между записью и бампом)
ограничен TTL — TTL поэтому является обязательной страховкой, а не механизмом
свежести.

Multi-pod с `backend=memory` не поддерживается: pod'ы не видят чужие бампы и
будут отдавать протухшее. `backend=redis` без Redis-зависимости в бинаре
(этап 6) отключает кэш fail-safe, а не падает к memory.

## Ключ

```go
Key{Kind, ModuleID, RolesHash, QueryHash}
```

- `Kind`: `list` | `report` | `chart` | `record` (последний — этап 5).
- `RolesHash` — sha1 отсортированных roleID вызывающего. **Обязательно**: выборки
  отфильтрованы по RBAC внутри dal, без ролей в ключе будет утечка между
  пользователями.
- `QueryHash` — sha1 канонического JSON фильтра (`json.Marshal` сортирует ключи
  мап → стабилен при перестановке полей; порядок sort-выражений значим и
  сохраняется как есть). Включает filter/sort/cursor/paging/incTotal/prefilter.

## Force-refresh (принудительная свежесть)

Запрос с `Cache-Control: no-cache` или `?fresh=1`: чтение кэша пропускается,
запрос идёт в БД, **результат пишется в кэш** (остальные получают свежее).
В UI — кнопка «Обновить» в RecordList/дашборде. Отладочный заголовок ответа
`X-Cache: hit|miss` — видно в DevTools.

## Контракт уровней свежести

- Списки (`list`): строгий режим — отдаём только при совпадении generation,
  иначе промах. TTL 60 с — страховка от пропущенного бампа.
- Отчёты/чарты (`report`/`chart`): мягкий режим stale-while-revalidate
  (этап 4) — отдаём `CachedAt` не старше stale-окна, пересчёт уходит в
  `messagebus`.

## Границы (не кэшируется / bypass)

- **Export, revisions, bulk-edit read paths** — только прямой проход в БД:
  маскирование Secret-полей (`rest makePayload`, `revisionsMaskIterator`) и
  аудит не должны получать данные из кэша.
- **Secret-поля**: кэш существует только в памяти процесса (тот же trust
  domain, где записи и так расшифрованы). В Redis-режиме payload'ы с секретами
  шифруются (`pkg/secrets`) перед записью (этап 6).

## Конфигурация

```
RECORD_CACHE_ENABLED=false        # мастер-выключатель, default off
RECORD_CACHE_BACKEND=memory       # memory|redis (redis — этап 6)
RECORD_CACHE_LIST_TTL=60s
RECORD_CACHE_REPORT_TTL=5m
RECORD_CACHE_DEFS_TTL=5m
```

## Write-пути, бампающие generation (этап 2)

Все бампы — после успешного DAL-апдейта, через `svc.bumpRecordCache(moduleID)`,
за `RECORD_CACHE_ENABLED`. Точки в `server/compose/service/record.go`:

- `create` / `update` (внутренние; покрывают `Create`, `Update`, `patch`,
  `RestoreRevision`, `Bulk` и automation, идущую через `DefaultRecord`)
- `processDelete` / `processUndelete` (покрывают `DeleteByID`/`UndeleteByID`,
  `BulkModifyByFilter`)
- `Iterator` (прямые DAL-записи в `WalkIterator`: clone/update/delete/undelete)
- `Organize` (переупорядочивание), `CreateSynthetic`, `RemoveSynthetic`

Import/ETL, пишущие через DAL напрямую (`import_session`, `etl`): бамп
один на батч после коммита (этап 3, вместе с обёрткой `Find`).

## Этапы

| # | Этап | Статус |
|---|------|--------|
| 1 | `server/pkg/recordcache`: Config, Key, Entry, Backend, memory-backend, singleflight `Do`, `ConfigFromEnv` | ✅ |
| 2 | Бампы generation во всех write-путях record service за фиче-флагом | ✅ |
| 3 | Обёртка `Find`/`FindN`: `Do` + RBAC-роли в ключе + `fresh=1` + `X-Cache` | ⬜ |
| 4 | Report/Chart на единый слой + SWR через `messagebus` | ⬜ |
| 5 | Кэш `FindByID` (нужен record-level generation) | ⬜ |
| 6 | Redis-backend (`INCR` счётчиков, шифрование payload'ов с секретами) | ⬜ |
| 7 | UI: «Обновить» с флагом, индикатор `X-Cache` | ⬜ |
