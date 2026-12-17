# Data Model: Пул Ollama-серверов

**Фича**: `specs/005-ollama-pool` | **Дата**: 2026-12-15

## 1. Персистентные сущности (БД)

Оба ресурса регистрируются в `server/codegen/def/system.go` в компоненте
`system` (конституция III) с ручными Store-адаптерами в
`server/store/adapters/rdbms/`. Теги схемы используют форму `dal=<spec>` через
`=` (ловушка из vault: голый `dal:text` молча выпадает из DAL-модели).

### 1.1. `LLMServer` (ресурс `llm-server`, таблица `system_llm_servers`)

| Поле Go | Колонка / тег схемы | Тип | Описание и валидация |
|---|---|---|---|
| `ID uint64` | `col=id,dal=id,unique` | ID | Первичный ключ |
| `Handle string` | `col=handle,dal=text:64,unique` | Text(64) | Уникальный машинный идентификатор (`default`, `gpu-78`); `[a-z0-9][a-z0-9_-]*`, обязателен |
| `Name string` | `col=name,dal=text:255` | Text(255) | Отображаемое название («GPU 192.168.173.78»), обязательно |
| `Backend string` | `col=backend,dal=text:32` | Text(32) | `ollama` (по умолчанию) или `openai` |
| `URL string` | `col=url,dal=text:512` | Text(512) | Базовый URL (`http://host:11434` или `http://host:8000/v1`); нормализуется, дубликат активного URL отклоняется (FR-009) |
| `Secret string` | `col=secret,dal=text` | Text | **Только шифротекст** (`json:"-"`), AAD `corteza:llm-server:<id>`; без `SECRET_FIELD_KEY(S)` запись непустого секрета падает |
| `Priority int` | `col=priority,dal=number` | Integer | Приоритет (меньше = выше), default `100` |
| `Enabled bool` | `col=enabled,dal=boolean` | Boolean | Участвует в маршрутизации, default `true` |
| `MaxInFlight int` | `col=max_in_flight,dal=number` | Integer | Потолок одновременных генераций на сервере (`0` = без лимита), `>= 0` |
| `MaxPromptBytes int` | `col=max_prompt_bytes,dal=number` | Integer | Максимальный размер промпта в байтах (`0` = без лимита); заменяет `OLLAMA_LARGE_PROMPT_BYTES` на уровне сервера |
| `NumCtx int` | `col=num_ctx,dal=number` | Integer | Переопределение `OLLAMA_NUM_CTX` для этого сервера (`0` = глобальный env) |
| `LastCheckedAt *time.Time` | `col=last_checked_at,dal=timestamp:nil,sortable` | Timestamp | Последняя проверка здоровья |
| `LastError string` | `col=last_error,dal=text` | Text | Текст последней ошибки health-check (пусто = здоров) |
| `CreatedAt / UpdatedAt / DeletedAt` | `dal=timestamp:*` | Timestamp | Аудит и мягкое удаление |
| `CreatedBy / UpdatedBy uint64` | `dal=userref` | Ref | Аудит автора изменений |

**Индексы**: `primary(id)`, `unique_handle(lower(handle)) WHERE deleted_at IS NULL`,
`unique_url(lower(url)) WHERE deleted_at IS NULL`.

**Уникальность URL (FR-009)**: при создании/обновлении URL нормализуется
(trim trailing slash, lowercase host, дефолтный порт по схеме/бэкенду) и
сравнивается с активными записями; дубликат → `store.ErrNotUnique` → HTTP 409.

### 1.2. `LLMModel` (ресурс `llm-model`, таблица `system_llm_models`)

| Поле Go | Колонка / тег схемы | Тип | Описание и валидация |
|---|---|---|---|
| `ID uint64` | `col=id,dal=id,unique` | ID | Первичный ключ |
| `ServerID uint64` | `col=server_id,store=rel_server,dal=ref:corteza::system:llm-server` | Ref | Сервер-носитель |
| `Name string` | `col=name,dal=text:255` | Text(255) | Имя модели на сервере (`qwen3.5:latest`), обязательно |
| `Enabled bool` | `col=enabled,dal=boolean` | Boolean | Допускать ли модель к маршрутизации, default `true` |
| `Structured bool` | `col=structured,dal=boolean` | Boolean | Поддержка schema/grammar (`format` в Ollama / `json_schema` в OpenAI) |
| `Tools bool` | `col=tools,dal=boolean` | Boolean | Поддержка native tool calling |
| `Vision bool` | `col=vision,dal=boolean` | Boolean | Поддержка изображений |
| `Embedding bool` | `col=embedding,dal=boolean` | Boolean | Модель эмбеддингов (не участвует в chat-маршрутизации) |
| `ContextWindow int` | `col=context_window,dal=number` | Integer | Максимальное окно контекста в токенах (`0` = неизвестно) |
| `FallbackModel string` | `col=fallback_model,dal=text:255` | Text(255) | Имя следующей модели при недоступности этой (пусто = без fallback) |
| `ManualCaps bool` | `col=manual_caps,dal=boolean` | Boolean | `true`, если возможности/окно изменены администратором вручную — discovery их не перезаписывает |
| `Discovered bool` | `col=discovered,dal=boolean` | Boolean | Обнаружена автоматически (`true`) или добавлена вручную (`false`) |
| `LastSeenAt *time.Time` | `col=last_seen_at,dal=timestamp:nil,sortable` | Timestamp | Когда модель последний раз видели в ответе сервера |
| `CreatedAt / UpdatedAt / DeletedAt` | `dal=timestamp:*` | Timestamp | Аудит и мягкое удаление |

**Индексы**: `primary(id)`, `unique_server_model(server_id, lower(name)) WHERE deleted_at IS NULL`,
`by_name(name)` (быстрый поиск носителей модели при построении снапшота).

**Fallback-цепочка**: строится динамически обходом `FallbackModel` от
запрошенной модели. Защита от циклов: множество посещённых имён + максимум 4
звена (исходная + 3 fallback). Несуществующая `FallbackModel` просто не даёт
кандидатов на этом звене.

## 2. Рантайм-состояние (в памяти, не в БД)

Хранится в `llmpool.Pool` и сбрасывается при рестарте процесса (по аналогии с
record cache и `kafka_ingest`, AGENTS.md).

### 2.1. `ServerRuntime` (на сервер)

| Поле | Тип | Описание |
|---|---|---|
| `Health` | `unknown` \| `healthy` \| `unhealthy` \| `disabled` | `unknown` до первого health-check (допускается к маршрутизации); `disabled`, если `Enabled=false` |
| `InFlight` | `int` | Активные генерации (инкремент при `Acquire`, декремент ровно один раз при `Lease.Release()`) |
| `TotalCalls` | `uint64` | Всего начатых генераций с момента старта процесса |
| `TotalErrors` | `uint64` | Всего завершённых с ошибкой генераций |
| `TotalRetriesServed` | `uint64` | Сколько вызовов пришло сюда как повтор после сбоя другого сервера |
| `LastRoutedAt` | `time.Time` | Время последнего выбора сервера |
| `CooldownUntil` | `time.Time` | Временная пауза после транзиентного сбоя (default 30s); при `CooldownUntil > now` сервер пропускается, если есть другие кандидаты, иначе допускается как последняя надежда |
| `ConsecutiveFails` | `int` | Серия подряд идущих сбоев вызовов; сбрасывается при успехе или успешном health-check |

### 2.2. `RouteEvent` (кольцевой буфер последних 200 событий)

`{ timestamp, requestID, modelRequested, modelUsed, serverHandle, attempt, outcome (ok|retried|failed|rejected), errorCode, durationMs }`.
Нужен только для экрана наблюдаемости (US4) — без хранения промптов и ответов.

## 3. Состояния и переходы

### Сервер

```text
        регистрация
             │
             ▼
         [unknown] ──health ok──► [healthy] ──health fail──► [unhealthy]
             │                       ▲                            │
             └────────health fail──► │                            │
                                     └────────health ok───────────┘
             │                       │
        Enabled=false          Enabled=false
             ▼                       ▼
         [disabled] ◄──────── [disabled]
```

- Мягкое удаление (`DeletedAt != nil`) или `Enabled=false` исключает сервер из
  снапшота маршрутизации немедленно (при следующем `ApplySnapshot`).
- Активные генерации на отключаемом сервере не прерываются: их `Lease.Release()`
  доводит счётчик до нуля, новые вызовы туда не назначаются.

### Вызов (`Acquire`)

1. Резолв роли/имени модели (`chat.ResolveModel`).
2. Построение цепочки моделей `[M0, M1, ...]` по `FallbackModel`.
3. Фильтрация кандидатов по возможностям и `MaxPromptBytes`.
4. Сортировка: `InFlight` ↑, `Priority` ↑, round-robin.
5. `InFlight++`, возврат `Lease{ServerID, BaseURL, Secret, BackendModel, ...}`.
6. По завершении: `Release(err)` → `InFlight--`, обновление счётчиков и cooldown.

## 4. Сидирование при старте

Если `system_llm_servers` пуста (включая soft-deleted):

| Источник | Сервер | URL | `MaxPromptBytes` | Примечание |
|---|---|---|---|---|
| `ai.ollama-url` → `OLLAMA_URL` → `OLLAMA_HOST` → `http://127.0.0.1:11434` | `default` | `EffectiveOllamaURL()` | `OLLAMA_LARGE_PROMPT_BYTES` (default 102400) | Приоритет 100 |
| `OLLAMA_URL_2` (+ `OLLAMA_MODEL_2`) | `env-secondary-2` | из env | `0` (без лимита) | Создаётся только если URL непустой и отличается от `default` |
| `OLLAMA_URL_3` (+ `OLLAMA_MODEL_3`) | `env-secondary-3` | из env | `0` | Аналогично |

Если `OLLAMA_MODEL_2`/`_3` задан и отличается от имени модели на сервере,
создаётся запись `LLMModel{Name: OLLAMA_MODEL_2, Discovered: false}` — чтобы
сохранить семантику текущего `pickOllamaBackend`, где один запрос модели
маршрутизируется на разные теги на разных машинах.
