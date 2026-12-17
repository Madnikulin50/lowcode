# Contracts: REST API управления пулом LLM-серверов

**Фича**: `specs/005-ollama-pool` | **Дата**: 2026-12-15

Базовый путь: `/api/system/llm` (внутри защищённой группы
`auth.HttpTokenValidator("api")`, см. `server/system/rest/router.go`).
Реализация — hand-written в `server/system/rest/llm_pool.go` (по образцу
`vault.go`). Все ID сериализуются строками (`json:"...,string"`).

**Конвенция ошибок Corteza**: ответы идут через `api.Send` — при ошибке
валидации, RBAC (`401`/`403`) или уникальности (`notUnique`) HTTP-статус остаётся
`200`, а тело содержит `{"error": {"type": "...", "message": "..."}}` (клиент
`stdResolve` в `lib/js` превращает это поле в `Promise.reject`).

## RBAC

Ресурсы и операции (регистрируются в codegen def `system.go` и
`system/service/access_control*.go`):

- `corteza::system:llm-server`: `read`, `create`, `update`, `delete`, `test`
- `corteza::system:llm-model`: `read`, `update`

Пользователь без соответствующего права получает `403 forbidden` (SC-005).
Чтение каталога моделей для pick-листов (`GET /llm/models`) доступно также
пользователям с правом создания workflow (как `ModelChoices`), без раскрытия
секретов.

## Endpoints

### `GET /llm/servers`
Список серверов с живым статусом. Право: `llm-server.read`.

Ответ `200`:
```json
{
  "servers": [
    {
      "id": "1",
      "handle": "default",
      "name": "Local Ollama",
      "backend": "ollama",
      "url": "http://127.0.0.1:11434",
      "secretSet": false,
      "secret": "",
      "priority": 100,
      "enabled": true,
      "maxInFlight": 0,
      "maxPromptBytes": 102400,
      "numCtx": 0,
      "health": "healthy",
      "inFlight": 0,
      "totalCalls": 12,
      "totalErrors": 1,
      "lastCheckedAt": "2026-12-15T10:00:00Z",
      "lastError": "",
      "models": [
        {"id": "10", "name": "qwen3.5:latest", "enabled": true, "structured": true, "tools": true, "vision": false, "contextWindow": 45056}
      ],
      "createdAt": "2026-12-15T09:00:00Z",
      "updatedAt": "2026-12-15T09:00:00Z"
    }
  ]
}
```
Примечание: `secret` наружу возвращается только как `secrets.Mask` (`••••••••`),
если токен задан, иначе `""`; `secretSet` дублирует признак для UI.

### `POST /llm/servers`
Создание сервера. Право: `llm-server.create`.

Тело: поля сервера (`handle`, `name`, `backend`, `url`, `secret` в открытом
виде — только по TLS/внутри контура, `priority`, `enabled`, `maxInFlight`,
`maxPromptBytes`, `numCtx`).
Ответы: `201` (объект сервера), `400` (валидация), `409` (дубликат `handle` или
`url` — FR-009). Если токен задан, а ключи `SECRET_FIELD_KEY(S)` не настроены —
`400 secret_key_missing` (конституция IV).

### `GET /llm/servers/{id}`
Один сервер с моделями. Право: `llm-server.read`.

### `PUT /llm/servers/{id}`
Обновление сервера. Право: `llm-server.update`.
- `secret` равный маске или пустой строке → старый секрет сохраняется (keep-old).
- Явный флаг `"clearSecret": true` → секрет очищается.
- Изменение применяется к снапшоту маршрутизации сразу после коммита.

### `DELETE /llm/servers/{id}`
Мягкое удаление сервера и его моделей из активного снапшота. Право:
`llm-server.delete`. Активные генерации завершаются штатно; новые не назначаются.

### `POST /llm/servers/{id}/test`
Проверка соединения и принудительный сбор моделей. Право: `llm-server.test`.
Ответ `200`:
```json
{
  "ok": true,
  "latencyMs": 14,
  "modelsFound": 3,
  "modelsAdded": ["qwen3:8b"],
  "error": ""
}
```
При недоступности сервера — `200` с `{"ok": false, "error": "..."}` (сервер
помечается `unhealthy`, запись в реестре сохраняется — FR-009).

### `POST /llm/servers/test-draft`
Проверка соединения до сохранения (для кнопки «Проверить» в модалке создания).
Право: `llm-server.create`. Возвращает список найденных моделей без записи в БД.

### `GET /llm/models`
Плоский список всех моделей всех серверов (для pick-листов и диагностики).
Право: `llm-model.read` или право создания workflow.

### `PUT /llm/models/{id}`
Ручная настройка модели. Право: `llm-model.update`.
Тело: `enabled`, `structured`, `tools`, `vision`, `contextWindow`,
`fallbackModel`. Выставляет `manualCaps = true` (discovery не затирает).
Валидация: `contextWindow >= 0`, `fallbackModel` не образует цикл с текущей
моделью (предупреждение `warnings[]`, но не ошибка).

### `GET /llm/status`
Сводка наблюдаемости пула. Право: `llm-server.read`.
```json
{
  "enabledServers": 2,
  "healthyServers": 1,
  "totalInFlight": 1,
  "totals": {"calls": 120, "errors": 4, "failovers": 3},
  "events": [
    {"timestamp": "...", "modelRequested": "qwen3.5:latest", "modelUsed": "qwen3.5:latest", "serverHandle": "gpu-78", "attempt": 2, "outcome": "ok", "durationMs": 1840}
  ]
}
```

## События actionlog

| Действие | Ресурс | Когда пишется |
|---|---|---|
| `system:llm-server.create` | `corteza::system:llm-server` | Создание сервера |
| `system:llm-server.update` | `corteza::system:llm-server` | Изменение сервера (в diff входит `secretChanged: bool`, сам секрет никогда) |
| `system:llm-server.delete` | `corteza::system:llm-server` | Удаление сервера |
| `system:llm-server.test` | `corteza::system:llm-server` | Ручная проверка соединения |
| `system:llm-model.update` | `corteza::system:llm-model` | Ручное изменение возможностей / fallback |

## Клиентские методы (`client3/lib/js/src/api-clients/system.ts`)

Hand-written блок (восстанавливается после любой регенерации клиента,
конституция III):
- `llmPoolServers()` → `GET /llm/servers`
- `llmPoolServerCreate(payload)` → `POST /llm/servers`
- `llmPoolServerRead(id)` → `GET /llm/servers/{id}`
- `llmPoolServerUpdate(id, payload)` → `PUT /llm/servers/{id}`
- `llmPoolServerDelete(id)` → `DELETE /llm/servers/{id}`
- `llmPoolServerTest(id)` → `POST /llm/servers/{id}/test`
- `llmPoolServerTestDraft(payload)` → `POST /llm/servers/test-draft`
- `llmPoolModels()` → `GET /llm/models`
- `llmPoolModelUpdate(id, payload)` → `PUT /llm/models/{id}`
- `llmPoolStatus()` → `GET /llm/status`
