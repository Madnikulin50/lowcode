# Чек-лист качества спецификации: Моделирование архитектуры C4, диаграммы C2 и многопроектный триаж угроз Threagile

**Назначение**: проверить полноту и качество спецификации перед переходом к планированию
**Создано**: 2026-12-20
**Обновлено**: 2026-12-31 (добавлен консультационный слой ИИ-работников: 12 новых встроенных шаблонов, endpoint списка шаблонов, обновление FR-019/FR-020, история P5, SC-010)
**Фича**: [spec.md](../spec.md)

## Качество содержания

- [x] Нет деталей реализации вне выбранных пользователем инструментов и внешнего контракта выбранного инструмента (C4 C2/C3, draw.io, Threagile `0.9.1`, контейнер в стенде test16, RBAC и стек UI по конституции; точные поля JSON/XLSX и HTTP-коды описаны как проверенный контракт выбранного Threagile, без навязывания внутренних Go-пакетов/маршрутов платформы — выбор библиотек ограничен уже существующими в проекте)
- [x] Сфокусировано на пользовательской ценности и бизнес-потребностях (проекты, C4 архитектура, диаграммы C2, свойства угроз пользователя, пакетный и совместный триаж, отчёты и разбор рисков)
- [x] Понятно написано для архитекторов и специалистов по ИБ (словарь терминов и решения в начале документа)
- [x] Все обязательные разделы заполнены

## Полнота требований

- [x] Не осталось маркеров [NEEDS CLARIFICATION] — все вопросы закрыты ответами пользователя: стандартные уровни C4 + «Контейнеры»; пользователь сам задаёт свойства Threagile; контейнер Threagile в test16 (Q3=A); «агент» = сам Threagile (без AI-агента и без `pnp-*`); триаж нескольких проектов — оба режима (`batch` и `combined`); верхнеуровневая сущность «Проект» внесена; вопрос про C3 закрыт экспериментальной проверкой (C2 — базовый уровень, точечный C3 — опциональный режим `C2+C3` через флаг пользователя)
- [x] Требования тестируемы и однозначны (19 FR-групп с конкретными проверками, перечислениями, инвариантами и статусами, 6 пользовательских историй с Given/When/Then)
- [x] Критерии успеха измеримы (SC-001..SC-009 с численными порогами, условиями 100%/0 расхождений и прямыми RBAC-автотестами)
- [x] Критерии успеха не зависят от внутренней архитектуры реализации (проверяются по скачиваемым файлам, XML, живому `/direct/check` и `/direct/analyze`, строкам в таблицах и отказам доступа)
- [x] Все приёмочные сценарии определены
- [x] Граничные случаи определены (пустой/одиночный набор проектов, одинаковые `code` в разных проектах, перенос между проектами, мягкое удаление с живыми ссылками, общие/внешние риски без проекта, длина `title` vs длина имени прогона, нормализация кириллических `code` в `id`, рестарт сервера с очередью, ручные YAML с одинаковыми непрефиксованными ID)
- [x] Объём работ чётко ограничен (без AI-агента и LLM, без внешнего `pnp-*` репозитория, без рисования C1/C3 draw.io, без автоматического связывания C3 с чужими контейнерами, без обратного импорта draw.io → таблицы, без затрагивания test13/test14)
- [x] Зависимости и допущения идентифицированы и эмпирически проверены на реальном контейнере (см. Приписки ниже)

## Готовность фичи

- [x] Все функциональные требования имеют понятные критерии приёмки
- [x] Пользовательские сценарии покрывают основные потоки (US1 P1 проекты+C4 таблицы → US2 P2 диаграммы C2 одна/несколько → US3 P3 явные свойства+YAML → US4 P4 пакетный и совместный триаж и отчёты с рисками/разбором → US5 P5 конвейер ИИ-работников поверх триажа)
- [x] Фича соответствует измеримым результатам, определённым в Success Criteria
- [x] В спецификацию не проникают нежелательные детали реализации

## Примечания (верифицированные факты из живых прогонов `threagile/threagile:0.9.1` на 2026-12-20)

Локальный референс результатов A/B прогонов сохранён в `/tmp/threagile-ab/` (временный
контейнер удалён, образ остался в локальном кэше Docker). Использовать эти файлы можно
для сверки форматов на этапе плана, но реализация и провижининг не должны от них зависеть.

1. **C2 vs C3 — контрольные результаты анализа одной системы** (полный `/direct/analyze`):
   - M1 (C2: 6 контейнеров/узлов, сетевые зоны DMZ/App/Data): **41 риск** — есть
     `missing-waf: 2`, `unguarded-direct-datastore-access: 3`, `missing-authentication: 1`,
     `cross-site-request-forgery: 1`, `cross-site-scripting: 1`, `sql-nosql-injection: 2`,
     `unencrypted-communication: 3`, `dos-risky-access-across-trust-boundary: 2`,
     `server-side-request-forgery: 1`, `path-traversal: 1`, `missing-file-validation: 1`.
   - M2 (наивная чистая C3 заменой внутренних контейнеров компонентами): **37 рисков**,
     потеряны `cross-site-scripting`, `cross-site-request-forgery`, `server-side-request-forgery`,
     `missing-authentication` (связи `in-process-library-call` и `technology` модулей).
     При замене `technology` UI-входа на `web-application` (M5) XSS/CSRF вернулись, но
     структурные перекосы C3 остались (`missing-authentication` всё равно потерян, выросли
     `unencrypted-communication` и сетевые ложные связи на C3→C2 активы).
   - Причина в коде Threagile: цель `in-process-library-call` обязана иметь `technology: library`
     (иначе `wrong-communication-link-content`); а `library` не проходит в правила по веб-технологии
     (`IsWebApplication`/`IsWebService`) и `unencrypted-communication`/`missing-authentication`
     явно пропускают `Protocol.IsProcessLocal()` (`in-process-library-call`, `local-file-access`,
     `container-spawning`).
   - M4 чистый гибрид (**C2 контейнеры остаются** + 3 явно выбранных C3 модуля с `technology: library`,
     внутренние связи C3 только внутри контейнера по `in-process-library-call`, с заполненными
     согласованными `data_assets_*`, без межуровневых дублирующих DAO→БД связей): **42 риска,
     0 потерянных рисков/категорий базового C2**, и добавлены точечные `untrusted-deserialization`
     на конкретный XML-парсер и `missing-file-validation` на конкретный модуль импорта файлов.
   - Отсюда решение в спеке: по умолчанию триаж на **C2**, а для проекта опционально доступен
     режим **`C2+C3`**, где пользователь явно включает нужные C3-компоненты флагом и сам задаёт их
     свойства, плюс неблокирующие предупреждения валидатора по инвариантам Threagile.

2. **Поведение `/direct/check` и `/direct/analyze` в реальном контейнере**:
   - `GET /meta/version` → `{"version":"1.0.0"}`, `GET /meta/ping` → `{"message":"pong"}`,
     `GET /meta/types` → живые enum (`authorization` включает `enduser-identity-propagation`,
     `authentication` — 7 значений с `externalized`).
   - Оба эндпоинта принимают `multipart/form-data` поле `file` с именем `threagile.yaml`.
     Ошибки возвращаются как HTTP 400 с JSON `{"error": "..."}`.
   - Полный `/direct/analyze` возвращает `threagile-result.zip` ровно с 9 файлами в корне:
     `threagile.yaml`, `data-flow-diagram.png`, `data-asset-diagram.png`, `report.pdf`,
     `risks.xlsx`, `tags.xlsx`, `risks.json`, `technical-assets.json`, `stats.json`.
   - **Ловушка `title`**: лист `risks.xlsx` называется `model.ParsedModelRoot.Title`. При `title`
     длиннее 31 символа `/direct/analyze` падает с `400` и текстом `the sheet name length exceeds
     the 31 characters limit`, а `/direct/check` при этом отвечает `200 model is ok`! Проверены
     оба случая на живом контейнере. Поэтому сервер обязан валидировать `title` сам (≤31 символ,
     без `:\/?*[]`).
   - **Внутренний путь листа XLSX**: в реальном `risks.xlsx` лист лежит как `xl/worksheets/sheet2.xml`
     (не `sheet1.xml`), имя в `workbook.xml` = `title` модели. Читать только через
     `excelize.GetSheetList()[0]` / `workbook.xml` rels, никогда не хардкодить `Sheet1` или `sheet1.xml`.
   - **Join JSON↔XLSX**: `synthetic_id` в `risks.json` == значение колонки `O` (`ID`) в `risks.xlsx`:
     проверено 0 несовпадений на всех 135 строках (41+37+57). В `risks.json` текстов `Mitigation`/`Action`
     нет — брать из колонок `L` (`Action`), `M` (`Mitigation`), `N` (`Check`) по заголовкам строки 1.
   - **`risk_status` в `risks.json` = применённый статус `risk_tracking`**: проверено на точном ключе
     (`accepted` ровно у 1 нужного риска, остальные `unchecked`) и на wildcard (`unencrypted-asset@*`
     сработал сразу на 5 рисков `unencrypted-asset`).
   - **Orphaned `risk_tracking`**: без флага неизвестный ключ в `risk_tracking` роняет и `/direct/check`
     (400), и `/direct/analyze` (400) с `Risk tracking references unknown risk...`. При запуске
     контейнера с `-server 8080 -ignore-orphaned-risk-tracking` тот же YAML проходит с HTTP 200
     за ~1 с — решения можно передавать все из БД, не теряя и не фильтруя хрупко.
   - **Fontconfig / uid 1000**: дефолтный контейнер идёт с `HOME=/` (не записываем для uid 1000) —
     stderr заполняется `Fontconfig error: No writable cache directories` (и попадает в `error` при
     падениях). С env `HOME=/tmp` — **0 ошибок Fontconfig и 10/10 успешных полных анализов подряд**
     по ~1,05–1,36 с на контрольной модели.
   - **Синтаксис `id`**: принимает только `^[a-zA-Z0-9-]+$` (`only letters, numbers, and hyphen allowed`);
     точка, подчёркивание, кириллица, `@`, `:` отклоняются с 400. Ключи map (`technical_assets`,
     `data_assets`) могут быть кириллическими с пробелами (проверено — `model is ok`).
   - **ID связи**: внутренний идентификатор `communication_link` в `most_relevant_communication_link`
     имеет вид `<sourceAssetId>><нормализованный ключ map communication_links>` (например,
     `c3-user-dao>db-write` из ключа `"DB write"`). Поэтому ключом map связей должен служить
     стабильный `codeSlug` связи, а не меняющийся `label` — тогда переименование подписи не ломает
     `synthetic_id` и `risk_tracking`.
   - **Другие правила, влияющие на предупреждения валидатора** (прочитаны в исходниках тега `v0.9.1`):
     - `wrong-communication-link-content`: `readonly=false` требует непустой `data_assets_sent`,
       `readonly=true` — непустой `data_assets_received`; `in-process-library-call` требует у цели
       `technology: library`, `local-file-access` — `local-file-system`.
     - `unnecessary-communication-link`: срабатывает, когда и `sent`, и `received` пусты.
     - `unnecessary-data-transfer`: срабатывает, если переданный/принятый актив данных не входит в
       `data_assets_processed` или `data_assets_stored` проверяемого конца.
     - `container-baseimage-backdooring`: срабатывает на любой актив с `machine: container` и
       `out_of_scope: false` (даже на библиотеку `technology: library`!).
     - `incomplete-model`: срабатывает на `unknown-technology` и `unknown-protocol`.
   - **Скорость**: полный анализ с PDF/PNG на 6–15 активах — 0,8–1,4 с; `/direct/check` — ~0,7 с.

3. **Состояние окружения после проверки**:
   - Временный контейнер `threagile-tmp-check` удалён (`docker rm -f` выполнен, проверено выводом команды).
   - Образ `docker.io/threagile/threagile:0.9.1` оставлен в локальном кэше Docker (пригодится стенду test16).
   - Файлы в `/tmp/threagile-ab/` — временные артефакты исследования хоста, к коду/провижинингу не подключены.
   - В `AGENTS.md` параллельно идут чужие правки про пул LLM (`AcquireWait` и др.) — не перезаписывать
     и не коммитить чужие изменения; наш раздел про Threagile добавлять аккуратно в отдельную секцию.

---

## Дополнение (2026-12-31): консультационный слой ИИ-работников

- **Решение**: поверх детерминированного ядра (без LLM) принят консультационный
  слой ИИ-работников (openspec/changes/add-ai-workers). Добавлены 12 встроенных
  шаблонов: `threat-modeler`, `risk-analyst`, `dpo`, `grc-analyst`,
  `devsecops-engineer`, `network-security`, `crypto-engineer`, `sre`,
  `pentester`, `soc-analyst`, `business-analyst`, `tech-writer`
  (`server/pkg/aiworker/templates/*.yaml`, формат базовых шаблонов
  `engineer`/`estimator`/`lawyer`). Границы (FR-020): работники read-only, не
  меняют модель/решения/запуски, не участвуют в расчёте рисков; вызов по праву
  `call`, лицензирование по `template_key` (spec 010).
- **Кодовые изменения**: endpoint `GET /ai-workers/templates`
  (`server/system/rest/ai_worker.go`), клиент `aiWorkerTemplates`
  (`client3/lib/js/src/api-clients/system.ts`), админка Editor.vue загружает
  список шаблонов с сервера вместо захардкоженных карточек (заодно убран
  рассинхрон `jurist`/`lawyer`), тест клиента расширен. Дополнение зафиксировано
  в `openspec/changes/add-ai-workers/proposal.md`.
- **Проверки**: 15/15 шаблонов валидны по зеркалу правил `template.go`
  (KnownFields, ключ `^[a-z0-9][a-z0-9_-]{0,63}$`, уникальность, обязательные
  поля, булевы tools) — пойманы и исправлены 6 YAML-ломающих двоеточий в
  description/role; клиентский mocha-тест `ai-worker.test.ts` — 5/5 зелёный.
  **Go-тесты (`go test ./pkg/aiworker/`) и сборку прогнать не удалось**: на
  хосте сломан snapd (snap-confine: `cap_dac_override not found` — не
  запускаются snap-приложения `go` и `docker`). Это блокер окружения, не кода;
  перед коммитом обязателен прогон `go test ./pkg/aiworker/ ./system/rest/...`
  после восстановления snapd.
