# Research: Прием данных от Kafka

Дата: 2026-11-29. Источник — разведка кодовой базы (пути/строки приведены);
спорные места проверены чтением кода.

## Факты платформы (разведка)

1. **Жизненный цикл модуля**: `module.Create` (service/module.go:321, пост-коммит
   ~424), единая граница update/delete — `updater` (513-653, пост-коммит
   650-652). События `ModuleAfter*` стреляют **внутри транзакции** — для
   запуска consumer'а не подходят. Рест — единый вход, но правка REST не
   покрывает chat/MCP-сохранения — поэтому хук в сервисном слое.
2. **Старт сервера**: compose `Activate` (service/service.go:310, вызов из
   app/boot_levels.go:535-538) идёт **раньше** подключения rule-engine:
   `DefaultRuleEngine` ставится в `SetRuleEngine` при `mcp.InitMcp` в
   рамках `HttpServer.Activate` (compose/mcp/bridge.go:167-170). Consumer,
   стартовавший в `Activate`, не должен падать при отсутствии engine.
3. **BrokerSubscriber — локален**: создаётся в bridge.go:119, не экспортирован.
   Его семантика — коммит после прогона ingest-цепочки, без гарантий записи.
4. **Цепочки исполняются по ID** (handle нет): `Engine.Run` — прямой lookup
   по map (`engine.go:66-70`); из compose — `service.DefaultRuleEngine.
   RunWithLog(ctx, chainID, input, triggerType)` (persist.go:145), input —
   map переменных.
5. **Результат цепочки**: `ChainResult.Output` — финальные переменные
   цепочки (`engine.go:178 result.Output = ec.Variables`). Это и есть
   канонический «результат обработки» для записи.
6. **Workflow**: `automationService.ExecWorkflowByRef(ctx, ref, input, async)`
   (automation/service/exec_by_ref.go:23; ref = handle или ID); синхронный
   запуск вернёт `WorkflowRunResult.Results` — выходные переменные workflow.
7. **Run-as**: канонический паттерн полных ролей — контекст `auth.ServiceUser()`
   → `system/service.DefaultUser.FindByAny(ctx, userID)` (подгружает роли,
   user.go:230-260) → `auth.SetIdentityToContext(ctx, user)`; прецедент —
   automation/service/workflow.go:728-744.
8. **DLQ-прецедентов нет**: anomaly пишет в собственные таблицы (codegen —
   тяжело); backup provision'ит модули через JS-REST на установке. Рантайм-
   provisioner скрытого модуля на Go — новый (небольшой) код.
9. **Валидация конфига модуля**: сегодня только `validateModuleDedupRules`
   (module.go:724, 1116-1118); конфиг копируется без проверки (773-776).
   Общая точка: helper `validateModuleConnectorConfig` в Create + handleUpdate.
10. **Маппинг**: `mapToRecordSet(items, mod)` (connector.go:478-515) уже
    умеет FieldMapping + same-name fallback для одного item — переиспользуем
    для одного сообщения.
11. **UI**: ConnectorSettings.vue уже рисует kafka-поля с алертом
    «not implemented» (346-388) и общий field mapping (557-631); RU-лейблы
    brokers/topic/group есть (locale/ru/.../module.yaml:467-474).
12. **Проверка соединения**: `POST /api/compose/connector/test` →
    `connectorSvc.Test` (rest/handlers/connector.go:41); kafka сегодня —
    «not implemented» (connector.go:79-80).

## Решение 1: Свой consumer-менеджер, а не переиспользование BrokerSubscriber

- **Decision**: новый сервис `kafkaIngest` (compose/service/kafka_ingest.go)
  со своим циклом на `segmentio/kafka-go` (механика по образцу
  rulesgo/broker_subscriber.go: keyed cancels, backoff, FetchMessage).
- **Rationale**: семантика коммита иная (коммит только после успешной записи
  + DLQ + статус + run-as), ключ подписки — moduleID, жизненный цикл —
  конфиг модуля. BrokerSubscriber остаётся для узла `kafka.subscribe`
  в цепочках (другой владелец жизненного цикла).
- **Alternatives considered**: переиспользовать BrokerSubscriber с
  сгенерированной ingest-цепочкой на модуль — потребовало бы создавать
  системные цепочки и обходить запись записей из цепочки; больше магии,
  сложнее отладка (вариант C из Q1 отклонён пользователем ровно поэтому).

## Решение 2: Reconcile в пост-коммит хуках + Activate

- **Decision**: после транзакции в `module.Create` (~module.go:424) и в
  `updater` после успеха (650-652) — вызов `DefaultKafkaIngest.ReconcileModule
  (ctx, module)` (best-effort, ошибки в лог); при старте сервера —
  полный `ReconcileAll(ctx)` из compose `Activate` (service.go:310) после
  `ReloadDALModels`.
- **Rationale**: единая граница для update/delete/undelete; покрывает REST,
  chat/MCP и внутренние вызовы. Модуль сразу после коммита — консистентное
  состояние.
- **Alternatives considered**: события `ModuleAfter*` — внутри транзакции;
  polling вместо событий — лишняя задержка и нагрузка.

## Решение 3: Ожидание rule-engine при старте

- **Decision**: consumer стартует в `Activate` и читает сообщения сразу;
  если обработка требует chain/workflow, а engine ещё не подключён —
  обработка возвращает ошибку (неоткоммиченное сообщение перечитывается
  после появления engine; retry/backoff из FR-009). Прямая запись
  (маппинг) от engine не зависит.
- **Rationale**: нет гонок и дополнительных сигналов; поток сам
  восстанавливается. Реальное окно (Activate→InitMcp) — секунды.
- **Alternatives considered**: reconcile по событию `SetRuleEngine`
  (bridge.go:170) — добавляет скрытую связку compose→bridge; приёмлемый
  запасной вариант, если потребуется точнее.

## Решение 4: DLQ — лениво создаваемый compose-модуль `kafka_dlq`

- **Decision**: при первом падении сообщения в DLQ в namespace менеджер
  под ServiceUser-контекстом создаёт (handle `kafka_dlq`) или находит
  модуль и пишет запись-конверт (поля — contracts). Обычный видимый
  модуль; доступ по RBAC (по умолчанию — администраторы namespace).
- **Rationale**: без новых таблиц и codegen (конституция III), записи DLQ
  сразу доступны в UI (фильтры/права/экспорт бесплатно), живёт вместе с
  namespace (бэкап/экспорт работают). Проще аномалийного стека на порядок.
- **Alternatives considered**: собственная таблица (codegen, миграции,
  REST) — тяжело и вне идиомы «данные в модулях»; actionlog — неструктурно
  и не даёт перезаписи.

## Решение 5: Retry/коммит — последовательный цикл с backoff

- **Decision**: на сообщение — локальный счётчик попыток (по умолчанию 3,
  `KafkaMaxAttempts`); между попытками — backoff 1с/2с/4с (cap 30с); успех —
  `CommitMessages`; исчерпание — запись в DLQ → коммит; ошибка записи в
  DLQ — без коммита (сообщение вернётся после рестарта).
- **Rationale**: «отравленное» сообщение не встаёт поперёк партиции
  (FR-009/B), ничего не теряется молча (SC-003).
- **Alternatives considered**: бесконечный retry и коммит-всегда —
  отклонены на этапе спеки (Q2).

## Решение 6: Валидация конфига — helper в сервисном слое

- **Decision**: `validateModuleConnectorConfig(ctx, m)` (module.go),
  вызывается в `Create` (до store.CreateComposeModule) и `handleUpdate`
  (рядом с dedup-валидацией); правила — contracts/kafka-ingest-config.md.
  При включённом приеме: brokers/topic/group (group по умолчанию
  `lowcode-ingest-<moduleID>`), `fieldMapping` или chain/workflow,
  attempts ≥ 1; существование chain (в engine) и workflow (по ref) —
  проверяется мягко: отсутствие = ошибка сохранения с понятным текстом.
- **Rationale**: единая точка для всех вызывающих; abort транзакции при
  невалидном конфиге — пользователь видит ошибку до включения (FR-003,
  FR-010).
- **Alternatives considered**: валидация только в connector.Test — не
  покрывает сохранение модуля.

## Решение 7: Контракт обработки — выходные переменные chain/workflow

- **Decision**: chain получает envelope-переменные (`topic`, `key`,
  `value`, `partition`, `offset`); результат записи — `ChainResult.Output`
  (финальные переменные). Workflow: вход — те же переменные; результат —
  `WorkflowRunResult.Results`. В обоих случаях: переменные с именами
  полей модуля → значения записи; зарезервированная переменная `__skip`
  (truthy) — отклонить сообщение без ошибки (счётчик rejected, коммит).
- **Rationale**: канонический способ «вернуть данные» из chain/workflow в
  этой платформе; без новых узлов и протоколов.
- **Alternatives considered**: отдельный узел «create record» в rulesgo —
  отдельная фича, больше поверхность; конвенция по output-переменным
  покрывает 90% сценариев без новых механизмов.

## Решение 8: Статус/счетчики — в памяти + REST

- **Decision**: менеджер держит на модуль `{state, lastError, counters}` в
  памяти; REST `GET .../module/{id}/kafka-ingest/status` (новый файл
  rest/kafka_ingest.go + маршрут). После рестарта — состояние сбрасывается
  (счётчики с нуля, state пересчитывается; DLQ-записи — персистентны).
- **Rationale**: FR-011 без новых таблиц; точность «до рестарта»
  приемлема для v1 (задокументировано).
- **Alternatives considered**: персист lastError в конфиг модуля — мутирует
  конфиг из рантайма, шум в версиях модуля.

## Решение 9: Выбор chain/workflow в UI — текстовый ввод ID/handle (v1)

- **Decision**: в ConnectorSettings.vue поля «rule chain ID» и «workflow
  (handle или ID)» — текстовый ввод с подсказкой. Дропдаун-выбор —
  отдельный follow-up (нужен эндпоинт листинга цепочек из in-memory
  engine).
- **Rationale**: не блокирует фичу новым эндпоинтом; цепочки сегодня
  резолвятся только по ID в engine.
