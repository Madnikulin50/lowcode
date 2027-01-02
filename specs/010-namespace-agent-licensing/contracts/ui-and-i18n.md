# Contract: UI-контракты (admin и compose), API-клиенты и локализация ru/en

**Feature**: `specs/010-namespace-agent-licensing/spec.md`
**Stack**: Vue 3 `<script setup>` + Composition API + Bootstrap 5 native CSS (без
`<b-*>` и `bootstrap-vue`) + Bootstrap `Modal` JS API; TypeScript в
`client3/lib/js` (`KV`, `AxiosRequestConfig`, `stdResolve` уже есть в файлах
`system.ts` — `system.ts:31-37`).

---

## 1. Методы API-клиента (`client3/lib/js`)

### 1.1. Почему URL без `/system` и нужен единый wrapper `licenseRequest`
Проверено по коду `client3/lib/js/src/api-clients/system.ts`:
- `System` инстанцируется с `baseURL`, который **уже заканчивается на `/system`**
  (поэтому существующие методы пишут `url: '/vault/items'` (`system.ts:7798`) и
  `url: '/llm/servers'` (`system.ts:7812`)). Поэтому в методах `System` пути
  пишутся как **`/license/...`** — иначе получился бы URL `.../system/system/license/...`.
  Для класса `Compose` `baseURL` оканчивается на `/compose` — путь метода
  пишется как `/license/availability`.
- Метод `api()` в `System` (`system.ts:80-94`) создаёт **чистый**
  `axios.create({ withCredentials, baseURL, headers })` **без response-интерцепторов**:
  - при HTTP 200 с телом `{error: ...}` срабатывает `.then(stdResolve)` и
    возвращает `Promise.reject(response.data.error)` — объект `{message, meta}`;
  - при реальном HTTP 403/409/400/413 axios отклоняет промис **сам** объектом
    `AxiosError`, у которого тело лежит в `err.response.data.error`, а статус —
    в `err.response.status`.

Чтобы UI всегда работал с одной формой ответа и одной формой ошибки, в
**ручном блоке** `system.ts` (вне generated секций) добавляется локальная
функция `licenseRequest` (или константа-хелпер вне класса рядом с `stdResolve`):
- Выполняет `this.api().request(cfg)` (внутри методов — `return licenseRequest(this.api(), cfg)`).
- Успешный ответ: если `response.data.error` truthy → отклоняет внутренним
  `error` объектом (как `stdResolve`); иначе резолвит `response.data.response`
  (payload без обёртки `response` — как `stdResolve` строка 35).
- Отклонённый axios промис: если `err?.response?.data?.error` присутствует —
  клонирует этот объект `error` и добавляет/ставит на него поле
  `httpStatus: err.response.status` (для ошибок от агента, где `error` — строка,
  нормализует в `{ message: err.response.data.error, code: err.response.data.error, reason: err.response.data.reason, httpStatus: status }` — если `reason` есть, тоже копирует), и возвращает `Promise.reject` этого объекта. Если `response` нет (сетевая ошибка) — передаёт исходный `err` дальше без изменений.
- В итоге **и** HTTP 200 envelope-ошибка, **и** HTTP 403/409/400 ошибка доходят до
  `.catch(err)` одного вида:
  `err = { message: string, meta?: { code?: string }, code?: string, reason?: string, httpStatus?: number }`.
  Функция извлечения кода в UI всё равно написана защитно (см. 1.3).

Все hand-written методы ниже используют сигнатуру в стиле `system.ts`:
`async name (a: KV = {}, extra: AxiosRequestConfig = {}): Promise<KV>` (у
методов с `namespaceID` аргумент — `KV` или конкретные поля объекта, но
для единообразия hand-written блока принимается `(a: KV = {}, extra: AxiosRequestConfig = {})`,
где `namespaceID` передаётся в `a`).

### 1.2. Таблица методов `System` (`client3/lib/js/src/api-clients/system.ts`)
URL в колонке — значение `cfg.url` (относительное к `baseURL` класса `System`).

| Метод TS | HTTP / `cfg.url` | Что берётся из `a` и как маппится | Resolved payload (`response` сервера) |
|----------|------------------|------------------------------------|----------------------------------------|
| `licenseStatus` | `GET` `/license/status` | без полей; `extra` пробрасывается | `LicenseStatusPayload` |
| `licenseFingerprints` | `GET` `/license/fingerprints` | без полей | `{ candidates, activeBinding }` |
| `licenseRequestCode` | `POST` `/license/request-code` | `data: { mode: a.mode, source: a.source }` (только эти 2 поля, не сырой `a` целиком) | `{ requestCode, mode, source, fingerprint, warningCode }` |
| `licensePrecheck` | `POST` `/license/precheck` | собирает `data` с обязательным `token: a.token` и опциональными ключами **только если они есть в `a`**: `serialConfirm` (если `a.serialConfirm` передан), `namespaceIDs` (только если ключ `'namespaceIDs' in a` — передаётся и `null`, и массив `[]`, чтобы UI мог явно очистить слоты при желании; если ключ не передан — ключ `namespaceIDs` в JSON не пишется!) | `PrecheckReport` |
| `licenseActivate` | `POST` `/license/activate` | то же правило построения `data`, что у `licensePrecheck` (`token`, опциональные `serialConfirm` и `namespaceIDs` только если переданы в `a` — критично, чтобы обычный rebind с `namespaceIDs` не передан не сбрасывал существующие слоты!) | `LicenseStatusPayload` |
| `licenseNamespaces` | `GET` `/license/namespaces` | `params: { query: a.query }` (если `query` undefined — axios не добавляет пустой параметр или добавляет пустой, оба допустимы сервером) | `{ items, slots }` |
| `licenseNamespaceReserve` | `PUT` с `url = "/license/namespaces/" + encodeURIComponent(String(a.namespaceID))` | До отправки проверяется `typeof a.reserved === 'boolean'` (иначе метод синхронно бросает `Error('reserved boolean is required')` и запрос не уходит); `data: { reserved: a.reserved }` (явные `true` и `false` передаются корректно, `undefined` не отправляется никогда) | `{ namespace, slots }` |
| `licenseActivations` | `GET` `/license/activations` | `params: { limit: a.limit, pageCursor: a.pageCursor }` | `{ items, hasMore, nextCursor, limit }` |
| `licenseAgents` | `GET` `/license/agents` | без полей | `{ grants, endpoints }` |
| `licenseProbeAgentLease` | `POST` `/license/agents/probe-lease` | `data: { handle: a.handle }`, и `baseURL` добавляется в `data` **только если** `a.baseURL` передан и непуст | `{ handle, baseURL, status, leaseSupport, leaseRequired, code }` |

Endpoint-helpers (опциональные методы класса в том же hand-written блоке, как
`llmPoolServerEndpoint`):
- `licenseBaseEndpoint(): string { return '/license' }` — остальные URL строятся
  через него или явными строками `'/license/...'`.
Все эти методы не отправляют `namespaceIDs: undefined` (JSON.stringify опускает
undefined автоматически, но явное условие `'namespaceIDs' in a` в плане надёжнее и
проверяется unit-тестом).

Метод в `client3/lib/js/src/api-clients/compose.ts` (тот же паттерн, свой
`composeLicenseRequest` или тот же паттерн `stdResolve`+catch нормализация в
ручном блоке `compose.ts`):
- `licenseAvailability(a: KV = {}, extra: AxiosRequestConfig = {})` → `GET`,
  `url: '/license/availability'`, возвращает `{ mode, state, observedCode, denyCode, items }`.
  (В compose webapp доступ через `$ComposeAPI.licenseAvailability(...)` или
  общий `$SystemAPI.licenseStatus(...)` для баннера — оба клиента существуют в
  compose webapp: для баннера берётся `$SystemAPI.licenseStatus()`, для списка
  доступности при необходимости `$ComposeAPI.licenseAvailability()`.)

Тест клиентских методов:
- Файл `client3/lib/js/src/api-clients/license.test.ts` (запускается стандартным
  `yarn test` в `client3/lib/js`: скрипт `test:unit` = `mocha`, а `.mocharc.cjs`
  уже задаёт `spec: ['src/**/*.test.ts']`, `extension: ['ts']`, `require: ['tsx/cjs']`
  — новый файл подхватывается автоматически, проверено по `.mocharc.cjs`).
- В тестах используется подмена axios-адаптера через `extra.adapter` (Axios
  поддерживает кастомную `adapter` в `AxiosRequestConfig` — методы пробрасывают
  `...extra` в `cfg`, поэтому `extra.adapter` перехватывает запрос без сети и
  позволяет проверить точный `cfg.url`, `cfg.data` и вернуть синтетический
  `AxiosResponse` с любым HTTP status!). Проверяется:
  - `cfg.url` равен `/license/...` (не `/system/license/...`), `namespaceIDs`
    не передаётся когда ключ не передан, передаётся как `[]` и `null` когда передан;
  - при HTTP 200 `{response: X}` промис резолвится `X`;
  - при HTTP 200 `{error:{message,meta:{code}}}` промис отклоняется с `meta.code`;
  - при HTTP 409 `{error:{message,meta:{code:'license_slot_conflict'}}}` промис
    отклоняется объектом с `meta.code == 'license_slot_conflict'` и `httpStatus == 409`.

### 1.3. Универсальные helper'ы разбора ошибки в webapp
Для кода в `catch` (axios из наших методов, чужие `$ComposeAPI` методы, или
native `fetch` в блоках ПТО):
```ts
// Типизация unknown + узкие проверки — без `any` в публичном API, локально допустимы
function licenseCodeFromError (err: unknown): string
```
Логика проверки по порядку (первое найденное непустое значение):
1. `e?.meta?.code` (строка) — наш нормализованный reject и `stdResolve`;
2. `e?.response?.data?.error?.meta?.code` — сырой AxiosError с конвертом Corteza;
3. `e?.code` (строка, если это строка и начинается с `license_`/`binding_`/`namespace_`/`agent_`)
   — наша нормализация строкового `error` агента или `APIError` в JS;
4. `e?.error?.meta?.code` — если передали сразу внутренний `error` объект или тело ответа fetch;
5. если `typeof e?.error === 'string'` — `e.error` (тело от агента `{"error":"license_lease_invalid"}`).
Возвращает `''`, если код не найден. Общего npm-модуля между двумя webapp нет, поэтому
модуль helper'а в каждом приложении свой (одинаковый алгоритм, JS с JSDoc):
- admin: `client3/web/admin/src/components/License/licenseError.js` — экспортирует
  `licenseCodeFromError(err)` и `licenseErrorText(t, err)` (берёт код через
  `licenseCodeFromError`, переводит через правило §4.2, `fallbackMessage` =
  `err?.message || err?.response?.data?.error?.message || ''` только если оно не
  равно сырому JSON-ключу);
- compose: `client3/web/compose/src/lib/license-error.js` — экспортирует
  `licenseCodeFromError(err)`, `translateLicenseError(t, code, fallbackMessage)` и
  `isPageBlockLicenseCode(code)`.

Для native `fetch` (используется в `Pto*Base.vue`) правило единое:
```text
const body = await res.clone().json().catch(() => null)
```
и передача `{ ...(body || {}), httpStatus: res.status, error: body?.error }` в тот
же экстрактор (при `!res.ok` или когда `body.error` присутствует на HTTP 200 от
старых endpoint'ов). Тело читается через `res.clone()`, чтобы основной код ошибки
при необходимости мог прочитать текст.

---

## 2. Страница лицензирования в Admin webapp

### 2.1. Маршрут, меню и RBAC в UI
- Маршрут в `client3/web/admin/src/views/routes.js`:
  - импорт `import SystemLicenseIndex from './System/License/Index.vue'`,
    ключ `'System/License/Index': SystemLicenseIndex` в `lookup` (`routes.js:56+`)
    и строковый ключ `'System/License/Index'` в вызове `r(...)` — функция `r`
    (`routes.js:108-115`) берёт `lookup[component] || Dashboard`, поэтому ключ
    обязан присутствовать в `lookup` (проверяется в тесте/живом UI, что открывается
    не `Dashboard`);
  - дочерний маршрут в массиве `children` блока `wrap('system', '/system')`
    (`routes.js:156`):
    `r('system.license', 'license', 'System/License/Index')` — итоговый URL
    админки `/system/license` (относительно base роутера админки), route name
    `system.license`.
- Навигационный пункт в `client3/web/admin/src/components/CTheMainNav.vue`:
  - в `items` группы с `header.label == 'groups.platform'` (`CTheMainNav.vue:68`)
    добавляется объект
    `{ label: 'licensePage.navLabel', fallback: 'Лицензия', route: 'system.license', icon: 'key', licenseItem: true }`
    **без** поля `can` (в admin `can` — заглушка `return true`, D-19), показом
    управляет `allowed(itm)` (`CTheMainNav.vue:126-133`): первой строкой
    `if (itm.licenseItem) return canReadLicenseMenu.value`, дальше прежний код
    без изменений. `canReadLicenseMenu` — общий экспортируемый `ref(false)` из
    нового модуля `client3/web/admin/src/components/License/licenseMenuState.js`
    вместе с функцией `refreshLicenseMenuAccess(systemApi)` (вызывает
    `systemApi.licenseStatus()`, ставит `canReadLicenseMenu.value =
    res?.permissions?.read === true`, при ошибке `false`). Поскольку `allowed`
    вызывается внутри `computed` `navigation`, чтение `.value` отслеживается
    реактивно. `CTheMainNav` вызывает `refreshLicenseMenuAccess` в `onMounted`
    через `inject('$SystemAPI')` (`main.js:103` делает `app.provide('$SystemAPI', ...)`),
    а `Index.vue` — после успешной активации и при загрузке статуса. Прочие пункты
    меню не меняются — у них `licenseItem` undefined и условие их не трогает.
  - Локализация заголовка пункта: `tr('licensePage.navLabel', 'Лицензия')` через
    существующий `useNsI18n()` работает, потому что (а) `'system.license'`
    добавляется в стартовый список namespaces `client3/web/admin/src/i18n.js`
    (см. §4.4), поэтому `mergeMessages` сразу кладёт в глобальные сообщения и
    `system.license.licensePage.navLabel`, и unprefixed alias
    `licensePage.navLabel`; (б) `resolveScoped` в `useNsI18n` после промаха в
    `navigation.*` переходит на глобальный `t('licensePage.navLabel')`
    (`i18n.ts:132`). Пункт меню виден сразу после старта приложения без посещения
    страницы лицензии.
- Компоненты (все `<script setup>` + `defineOptions({ i18nOptions: { namespaces: 'system.license' } })`
  где используются locale ключи, нативные Bootstrap 5 классы):
  - `client3/web/admin/src/views/System/License/Index.vue` — главный контейнер:
    - загрузка `licenseStatus` при монтировании и кнопка «Обновить»; автообновление
      `setInterval` **60 000 мс** с `onBeforeUnmount(() => clearInterval(timer))`
      (и повторное чтение по событию `document.visibilitychange`, когда вкладка
      снова видима — таймер не плодит несколько интервалов: один `timer` в ref/null);
    - верхний alert-баннер состояния по `state` и `denyCode`/`observedCode`
      (цвета: `valid` — `alert-success` или компактный badge без крупного баннера;
      `grace` — `alert-warning` с датой `graceUntil` и кнопкой «Продлить/Активировать»
      при `permissions.activate`; `expiringSoon` на `valid` — жёлтый badge рядом со
      сроком; `warn` с `observedCode` или `details.warn.*Violations > 0` —
      `alert-info`/`alert-warning` «режим наблюдения: операции не блокируются»;
      `enforce` и `state` не `valid`/`grace` — `alert-danger` с переведённой
      причиной и кнопкой перехода к форме активации);
    - если `!permissions.read` — плашка `licensePage.noPermission`, дальнейшие
      запросы `fingerprints`/`namespaces`/`activations` не выполняются;
    - при `permissions.read` рендерит ровно **5 вкладок** нативными кнопками
      `nav nav-tabs` Bootstrap 5 с локальным `ref` `activeTab` (без JS tab plugin
      и порталов): `overview` («Обзор и привязка»), `activate` («Активация»),
      `slots` («Слоты пространств»), `agents` («Агенты»), `history` («История»).
      Секции `overview` и `history` рендерятся прямо в `Index.vue`; `activate`
      монтирует `<CLicenseActivateCard />`, `slots` — `<CLicenseSlotsTable />`.
      В US1 вкладка `agents` рендерит в `Index.vue` простую локализованную
      плашку `licenseAgents.title`, а задача US2 заменяет её на монтирование
      `<CLicenseAgentsCard />` (тогда `Index.vue` импортирует этот компонент).

### 2.2. Вкладка «Обзор и привязка» (`overview`)
- Карточка текущей лицензии (из `details`, если есть токен):
  - `serial` + кнопка копирования в clipboard (`navigator.clipboard` с fallback),
    `licenseId` (полный UUID или сокращённо с title) и `revision`;
  - `customer`, даты `issuedAt`, `notBefore`, `expiresAt` (`«Бессрочно»` при `null`),
    `graceHours` и текущее окно льготы `graceUntil` при `state === 'grace'`;
  - `state` и `tokenState` бейджами (при `mode === 'off'` рядом явно видно
    «Режим off — ограничения не применяются; состояние токена: …» через `tokenState`);
  - привязка: `binding.mode`, `binding.source`, хеш (показывается сокращённо
    `первые 12…последние 8 hex` с `title` полного хеша и кнопкой копирования),
    бейдж совпадения `available && matches`.
- Карточка выбора отпечатка для запроса лицензии:
  - переключатель режима `host` / `container` (`form-check form-switch` или
    radio-кнопки — стандартные `input.form-check-input` + `label.form-check-label`);
  - таблица/список кандидатов выбранного режима (`GET /system/license/fingerprints`):
    колонки «Источник», «Доступность», «Хеш (сокращённо)», «Рекомендуемый»,
    «Предупреждение» (по `warningCode` через i18n; недоступный кандидат —
    disabled radio и `unavailableReason` по i18n);
  - при выборе `mode === 'container'` всегда показывается заметный
    `alert-warning` с текстом: лицензия привязывается к конкретному экземпляру
    контейнера/пода и **перестанет действовать при его пересоздании** (новый
    `up -d`/пересоздание контейнера потребует нового запроса и перевыпуска
    `revision+1`); рекомендуется режим `host` для обычных Docker Compose серверов;
  - при выборе `warningCode != ''` — `alert-warning` о риске несмонтированного
    `/etc/machine-id` и пояснение, что вендорский инструмент потребует явного
    подтверждения этого предупреждения;
  - кнопка «Сформировать код запроса» (`licenseRequestCode({mode, source})`,
    disabled если `!candidate.available`) → показывает `requestCode` в
    `<textarea readonly>` с кнопками «Копировать» и «Скачать `.lreq`» (Blob
    с типом `text/plain`, имя `license-request-<source>.lreq` — генерация
    ObjectURL и отзыв `URL.revokeObjectURL` после клика).

### 2.3. Вкладка «Активация» (`activate`) — компонент `CLicenseActivateCard.vue`
- Вход: `<input type="file" class="form-control" accept=".lic,.txt">` (читает
  файл через `await file.text()`, ограничивает размер файла ≤ 64 КиБ на клиенте
  сразу с понятной ошибкой) и `<textarea class="form-control font-monospace" rows="4">`.
  Поле серийного номера для сверки `serialConfirm` — необязательный `<input>`.
- Блок «Какие пространства зарезервировать»:
  - чекбокс «Изменить выбор пространств сейчас» (`editSlots`, по умолчанию
    **выключен** — это важный безопасный дефолт для повторных активаций!);
  - когда `editSlots === false`: в запросы `licensePrecheck` и `licenseActivate`
    поле `namespaceIDs` **не передаётся вообще** (сохраняются текущие резервы,
    сервер проверяет их совместимость);
  - когда `editSlots === true`: загружается список `licenseNamespaces()`, и
    показывается список чекбоксов неудалённых пространств с выбранными ID (ref
    `selectedNamespaceIDs: string[]`, инициализируется текущими `reserved=true`
    пространствами). В запросы передаётся **копия** `namespaceIDs: [...selected]`
    (при снятии всех чекбоксов передаётся явный пустой массив `[]` — осознанное
    действие пользователя с модальным подтверждением!). Над чекбоксами видна
    строка «Выбрано N из максимум M» (`maxNamespaces` из precheck или текущей
    лицензии; при `null` — «без ограничения»). Локальная подсветка превышения
    выбранного числа над `maxNamespaces` — подсказка, но истина всё равно серверный
    `precheck`.
- Кнопка «Проверить (precheck)» (`licensePrecheck`) вызывается вручную и
  автоматически (debounce 400 мс) при смене текста токена/`serialConfirm` или
  `selectedNamespaceIDs` (если `editSlots === true` и токен начинается с `LIC1.`
  после удаления пробелов):
  - результат `PrecheckReport` отображается карточкой:
    - при `canActivate === true` — `alert-success` «Лицензия действительна и
      совместима с привязкой и слотами», сводка `serial`, `revision`, срок,
      `stateIfActivated`, лимит слотов и число резервов после активации;
    - при `valid === true && canActivate === false` — `alert-warning` «Лицензия
      подлинная, но выбранные слоты конфликтуют с её лимитами» + таблица
      `conflicts` (`namespaceID`, `slug`, перевод `code`/`reasonCode`) + подсказка
      включить «Изменить выбор пространств» или снять лишние слоты;
    - при `valid === false` — `alert-danger` с переводом `code` и текстом `message`.
- Кнопка «Активировать»:
  - активна только когда `canActivate === true` из **последнего свежего**
    `precheck` для текущих введённых значений токена/`serialConfirm`/`namespaceIDs`
    (хранится hash/строка последних входных данных `lastPrecheckKey` — если
    пользователь поменял текст токена или чекбокс после precheck, кнопка сразу
    блокируется до завершения нового precheck! Не даём нажать «Активировать»
    по устаревшему отчёту — хотя сервер всё равно перепроверяет сам);
  - по нажатию открывается модал **Bootstrap `Modal`** (создаётся `new Modal(el)`
    в `onMounted` по `ref` элемента и `dispose()` в `onBeforeUnmount`, события
    `hidden.bs.modal` через `addEventListener` с очисткой — по конвенции проекта):
    - сводка: `serial` и `licenseId`, `revision`, `customer`, новая дата
      `expiresAt`, режим/источник привязки (совпадает с этой машиной — да),
      текущее число слотов и новое число слотов (`reservedAfter`);
    - предупреждение, если прежнее активное состояние не `valid`/`grace` или если
      меняется список зарезервированных пространств (в режиме `enforce` операции
      снятых с резерва пространств сразу прекратятся!);
    - кнопки «Отмена» и «Подтвердить активацию» (последняя показывает spinner и
      блокируется на время запроса, чтобы не послать двойной клик);
  - после успешного `licenseActivate`: модал закрывается (`modal.hide()`),
    страница обновляет `licenseStatus`, выбранные данные в слотах и таблицу
    истории, показывает `toast`/`alert-success`, поле токена очищается (чтобы
    не висеть в DOM вместе с конфликтными кнопками повторного клика), а
    `licenseCanReadMenu` в навигации при необходимости обновляется;
  - при ошибке `activate`: модал можно закрыть, ошибка показывается на карточке
    (`licenseErrorText(err)` — перевод по `licenseCodeFromError(err)` + fallback
    на `err.message`), список `meta.details?.conflicts` (если пришёл при 409)
    отображается в таблице конфликтов. Кнопка разблокируется.

### 2.4. Вкладка «Слоты пространств» (`slots`) — `CLicenseSlotsTable.vue`
- Таблица из `GET /system/license/namespaces` с поисковым полем `query` (запрос
  при submit формы/кнопке «Найти» и кнопке сброса, без лишних запросов на каждый
  keystroke или debounce 300 мс) и сводкой `slots` (`maxNamespaces`, `usedSlots`,
  `availableSlots` — визуальный progress bar при конечном лимите).
- Колонки:
  - Название / `slug` (`name` и мелкий код `slug`);
  - `Enabled` пространства — отдельный badge «Включено в платформе» / «Выключено
    в платформе» (показывает, что лицензия **не меняет** этот флаг);
  - Резерв слота (`reserved` + `slotIndex`/`slotKey`);
  - Доступность по лицензии (`licenseAllowed` badge «Покрыто» / «Не покрыто») и
    реальная работа сейчас (`usable` — подсказка в `title`/`reasonCode` через
    `licenseErrors` / причины пространства);
  - Действие: кнопка «Снять слот» (`btn-outline-danger btn-sm`) при
    `reserved === true` и кнопка «Назначить слот» (`btn-primary btn-sm`) при
    `reserved === false`. Кнопки показываются/активны только при
    `status.permissions.assign === true`.
- Снятие слота при `enabled === true` сопровождается **модальным подтверждением**
  («Пространство останется включённым в платформе (`Enabled` не изменится), но его
  бизнес-операции в режиме `enforce` будут остановлены до повторного назначения
  слота»). Назначение выполняется сразу после клика с кнопкой loading; ответ
  `PUT` содержит свежую строку `namespace` и `slots` — они обновляют локальный
  список без полной перезагрузки (или делается перезапрос `licenseNamespaces()`
  после успешного PUT — проще и надёжнее от рассинхрона `usedSlots`, поэтому после
  каждого успешного изменения вызывается повторная загрузка `licenseNamespaces()`
  и `licenseStatus()`).

### 2.5. Вкладки «Агенты» (`agents`) и «История» (`history`)
- «Агенты» (`licenseAgents()`):
  - сводная карточка грантов из токена (`grants`): таблица `handle` и разрешённые
    пространства (`namespaceSlugs` — бейдж `*` или список `slug`);
  - таблица известных `endpoints`:
    - колонки `handle`, `baseURL`, источник (`source`), `toolkitEnabled`,
      `licensed` («Грант разрешён»/«Нет гранта»), `leaseSupport` бейдж
      («Поддерживает v1» / «Не поддерживает» / «Неизвестно»), `leaseRequired`
      (`Да`/`Нет`/`Неизвестно (нет /meta)`), статус последней проверки
      (`lastProbeStatus` и `lastProbeCode` через локализацию `probeCode`);
    - кнопка «Проверить разрешения» в строке вызывает `licenseProbeAgentLease({ handle, baseURL: row.baseURL })`
      (для `handle` с несколькими базами передаётся конкретный `baseURL` строки,
      сервер всё равно сверяет его с реестром — SSRF исключён); по завершении
      обновляет данные строки и общий список `licenseAgents()` (свежий кэш на
      сервере уже записан);
    - под таблицей поясняющий текст: полная проверка прямого вызова работает при
      включённом на стороне агента `AGENT_LICENSE_REQUIRED=true` и совпадающем
      секрете, причём включать флаг безопасно только при статусе проверки «ОК»
      (`200`), иначе агент начнёт отклонять запуски платформы с HTTP 403. Старые
      агенты продолжают работать через платформу с выключенным флагом, но прямой
      сетевой вызов их контейнеров платформой не перехватывается.
- «История» (`licenseActivations({ limit: 50, pageCursor })`):
  - таблица без сырого токена: `activatedAt`, `serial`, `licenseId` (сокращённо),
    `revision`, `customer`, `expiresAt`, `bindingMode`/`bindingSource`, бейдж
    «Активна» (`active`), `tokenSHA256` (сокращённо для сверки с `inspect` CLI);
  - кнопка «Загрузить ещё» при `hasMore === true` запрашивает следующую страницу
    с `pageCursor: nextCursor` и **добавляет** (`push`) строки к существующим;
    при ошибке/изменении лицензии кнопка «Обновить список» сбрасывает `items` и
    `nextCursor` и грузит с первой страницы.

---

## 3. Compose webapp (баннер, навигация, обработка отказов, ПТО)

### 3.1. Баннер состояния лицензии
- Новый лёгкий компонент (например
  `client3/web/compose/src/components/License/CLicenseBanner.vue`) с
  `defineOptions({ i18nOptions: { namespaces: 'license' } })`:
  - `const $SystemAPI = inject('$SystemAPI')` — ключ подтверждён: в
    `client3/web/compose/src/main.js:78` `$SystemAPI` провайдится под ключами
    `'$SystemAPI'` и `'systemAPI'`, так же делает существующий
    `RecordListConfigurator.vue:575`. Новый экземпляр axios не создаётся;
  - читает `$SystemAPI.licenseStatus()` при монтировании, раз в **60 с** и на
    `document.visibilitychange` (видимая вкладка); очищает таймер и event
    listener в `onBeforeUnmount`; при ошибке сети отображает `null` (не ломает
    layout и не показывает ложный «лицензия просрочена» из-за сбоя сети);
  - условия показа (computed `bannerInfo`):
    - скрыт полностью при `mode === 'off'` (не мешает разработке и существующим UI);
    - при `mode === 'warn'`: если `observedCode` непустой или
      (`details` нет — у обычного пользователя `details` скрыт, поэтому для `warn`
      баннер ориентируется на публичные поля: `state` не `valid`/`disabled` ИЛИ
      `expiringSoon`) — показывает информационный `alert-info` «Режим проверки
      лицензии (наблюдение): возможны ограничения, которые сейчас не блокируются»;
    - при `mode === 'enforce'`:
      - `state === 'grace'` → `alert-warning`: «Лицензия просрочена, действует
        льготный период до {date}»;
      - `expiringSoon` → `alert-warning`: «Лицензия истекает {date}»;
      - `denyCode` непустой → `alert-danger`: «Действие лицензии ограничено:
        {переведённая причина}»; кросс-webapp маршрут в router compose **не**
        выдумывается: при `permissions.read === true` выводится текстовая
        подсказка с путём `/system/license` в админке (ключ `banner.blockedAdminHint`
        из §4.2, где прямо записан путь `/system/license` без плейсхолдеров).

### 3.2. Навигация и блокировка страницы пространства
- Переключатели пространств и sidebar Compose получают списки пространств через
  стандартный `namespaceList` (`GET /compose/namespace/`), который на сервере уже
  фильтруется правилом `namespace.Find` (`rest-api.md` 5.5): для обычного
  пользователя в `enforce` нелицензированные пространства просто **не приходят**
  в списках. Изменений в `lib/vue` и в общем switcher не требуется — это
  избавляет от пересборки `client3/lib/vue` (и её тестов), хотя проверяется на
  живом стенде.
- Прямой заход по ссылке на пространство без слота:
  - любой бизнес-запрос данных вернёт HTTP **403** с
    `error.meta.code` (`namespace_not_licensed` или код глобальной лицензии);
  - в `client3/web/compose/src/views/Namespace/View.vue` — проверенной единой точке
    загрузки `Promise.all` (`moduleStore.load`, `chartStore.load`, `pageStore.load`,
    `pageLayoutStore.load`, строки 119–126): там сейчас `errHandler` ставит
    `error.value` (который шаблон даже не рисует — вечный спиннер) и делает
    `return Promise.reject(err)` (даёт uncaught rejection); исправляется именно
    эта точка (плюс обработка `nsStore.load` catch), а не 40 отдельных блоков и не
    `Public/Pages/View.vue` (который получает уже загруженный `page` пропсом):
    если `isPageBlockLicenseCode(licenseCodeFromError(err)) === true` (функция из
    `src/lib/license-error.js` проверяет вход в фиксированное множество:
    `namespace_not_licensed`, `license_missing`, `license_expired`,
    `license_not_yet_valid`, `license_clock_invalid`, `license_signature_invalid`,
    `license_schema_invalid`, `license_key_unknown`,
    `license_verifier_unconfigured`, `license_revision_rollback`,
    `binding_mismatch`, `binding_source_unavailable` — без `license_grace_active`
    и без `license_lease_*`) —
    показывается локализованный блок `license.blocked.*` (иконка/заголовок,
    объяснение, кнопка «К списку пространств») вместо бесконечного спиннера или
    пустого белого экрана; ошибка не выбрасывается uncaught в `window`.
  - Общий axios/сервисный слой при этом **не должен** перехватывать HTTP 403
    как «протух токен сессии» и перенаправлять на `/login`: проверяется
    существующий перехватчик обновления токена в `client3/lib/js` — он срабатывает
    на **401** (или `token expired`), а наш отказ имеет **403** — именно поэтому
    мы выбрали 403, а не 401. На этапе реализации проверяется grep `'401'` в
    `client3/lib/js/src/api-clients` / `client3/lib/js/src` interceptor (если
    перехватчик смотрит ещё и на 403 с пустым `meta.code` — у нашего 403 всегда
    есть `meta.code`, но проверка `401` зафиксирована в задачах верификации).

### 3.3. Блоки ПТО передают `namespaceID`
В трёх файлах Compose webapp:
- `client3/web/compose/src/components/PageBlocks/PtoActionsBase.vue`;
- `client3/web/compose/src/components/PageBlocks/PtoVorBase.vue`;
- `client3/web/compose/src/components/PageBlocks/PtoExtractionBase.vue`
(и если в `PtoActionsBase.vue` есть дополнительные `fetch` к `agentBase` для
перезапуска/статуса — все идущие через прокси URL `agentBase` запросы):
- к URL запросов, направляемых через серверный прокси `.../compose/pto`, добавляется
  query-параметр `namespaceID` текущего пространства страницы (получается из
  контекста блока/record/page store — проверить существующий prop или base
  composable; использовать `URL`/`URLSearchParams` или аккуратную конкатенацию с
  `?`/`&` в зависимости от наличия query в URL, значение `encodeURIComponent`);
- не перезаписываются существующие параметры URL (`vor.json` и т.п. не имеют
  query, у `files` тоже — `URL` API безопасно работает с относительными URL
  через `new URL(url, window.location.origin)` и обратно `pathname + search +
  hash`, чтобы не сломать относительный `/api/compose/pto/...` префикс);
- при ошибке ответа прокси (`!res.ok` или присутствующий `body.error`) блок
  извлекает код через `licenseCodeFromError({ ...(body || {}), httpStatus: res.status })`
  и показывает перевод `translateLicenseError(t, code, fallbackMessage)` по
  ключу `licenseErrors.<code>` (общий модуль
  `client3/web/compose/src/lib/license-error.js`, создаваемый в US1; `fallbackMessage` —
  `body?.error?.message` или `body?.message` или локализованный общий текст ошибки,
  но не сырой JSON и не сырой ключ i18n), не падая при рендере.

---

## 4. Локализация `ru` и `en` — точные файлы, ключи и правила

Проверенные правила загрузчика `client3/lib/vue/src/i18n.ts`:
- Namespace ресурса `n` = имя файла без `.yaml` (для `system.license.yaml` это
  `system.license`, как для `system.ai.yaml` — `system.ai`). Ключи объединяются
  с префиксом `n.` через `flattenMessages(raw, n)`, плюс unprefixed aliases
  (`i18n.ts:47-58`).
- Поэтому:
  1. В файле `system.license.yaml` **не** кладём корневой ключ `system`, а в
     файле `license.yaml` **не** кладём корневой ключ `license` — иначе получился
     бы удвоенный префикс `license.license.*`.
  2. Компоненты указывают `defineOptions({ i18nOptions: { namespaces: ... } })`
     и обращаются к ключу через scoped `$t(...)`/`useI18n()`/`useNsI18n()`:
     - для `system.license.yaml` (`namespaces: 'system.license'`): ключи вида
       `licensePage.title`, `licenseErrors.namespace_not_licensed` — scoped
       пробник ищет `system.license.licensePage.title` (совпадает с prefixed
       ключом файла!), а unprefixed alias `licensePage.title` уникален;
     - для `license.yaml` (`namespaces: 'license'`): ключи вида
       `banner.grace`, `blocked.title` (prefixed `license.banner.grace` и
       `license.blocked.title`), а для ошибок — секция верхнего уровня
       **`licenseErrors`** в обоих наборах файлов, чтобы ключ перевода ошибки был
       **одинаковым** и в admin, и в compose: `licenseErrors.<code>` (scoped в
       admin найдёт `system.license.licenseErrors.<code>`, scoped в compose —
       `license.licenseErrors.<code>`, а глобальный вызов `$t('licenseErrors.<code>')`
       найдёт unprefixed alias `licenseErrors.<code>` — в пределах каждого webapp
       этот ключ уникален).
  3. Избегаем скалярных родителей: например в секции `licenseStatus` не может быть
     одновременно скалярного поля `state: "..."` и объекта `state: { valid: ... }`
     — для текста состояния используются вложенные ключи `licenseStates.valid` и
     т.д. в отдельной секции `licenseStates` (не внутри `state`).
  4. Все ключи добавляются синхронно в **4 файла** (содержимое ru — русское, en —
     английское, без `ru == en` фраз, кроме нейтральных технических терминов):
     - `locale/ru/corteza-webapp-admin/system.license.yaml`
     - `locale/en/corteza-webapp-admin/system.license.yaml`
     - `locale/ru/corteza-webapp-compose/license.yaml`
     - `locale/en/corteza-webapp-compose/license.yaml`
     И **синхронная копия** в серверную сборочную копию локалей (конституция VI и
     AGENTS): соответствующие файлы в `server/pkg/locale/src/ru/corteza-webapp-admin/`,
     `server/pkg/locale/src/en/corteza-webapp-admin/`, `server/pkg/locale/src/ru/corteza-webapp-compose/`,
     `server/pkg/locale/src/en/corteza-webapp-compose/` (проверить наличие
     каталогов `server/pkg/locale/src/...` при реализации — это gitignored копия
     для embedded FS, синхронизируется копированием и проверяется в тесте/на
     стенде, что эндпоинт локалей отдаёт новые ключи; в git коммитятся исходные
     файлы `locale/...`).

### 4.1. Дерево ключей `system.license.yaml` (admin)
- `licensePage`: `navLabel`, `title`, `subtitle`, `refresh`, `noPermission`,
  `tabOverview`, `tabActivate`, `tabSlots`, `tabAgents`, `tabHistory`,
  `copy`, `copied`, `downloadRequest`, `loading`, `retry`, `perpetual`,
  `notAvailable`, `yes`, `no`, `unknown`, `openActivation`.
- `licenseModes`: `off`, `warn`, `enforce` (названия режимов с пояснением).
- `licenseStates`: `disabled`, `unlicensed`, `valid`, `grace`, `expired`,
  `invalid`, `not_yet_valid`, `binding_mismatch`, `binding_unavailable`,
  `revision_rollback`, `verifier_unconfigured`.
- `licenseStatus`: `modeTitle`, `configuredMode`, `invalidModeValue`,
  `effectiveState`, `tokenState`, `serial`, `licenseId`, `revision`, `customer`,
  `issuedAt`, `notBefore`, `expiresAt`, `graceHours`, `graceUntil`, `expiringSoon`,
  `expiresAtLabel`, `graceActive`, `bindingTitle`, `bindingMatches`, `bindingMismatch`,
  `bindingUnavailable`, `slotsUsed`, `namespaceSlugsAny`, `warnTitle`,
  `warnModeHint`, `modeOffHint`, `sourceLabel`, `fingerprintLabel`, `serverTime`,
  `checkedAt`, `stateFileLabel`, `stateFileWarning`, `reloadError`.
- `licenseFingerprints`: `title`, `modeHost`, `modeContainer`, `source`,
  `availability`, `available`, `unavailable`, `recommended`, `fingerprint`,
  `warning`, `chooseHint`, `requestButton`, `requestTitle`, `requestPlaceholder`,
  `modeHostHint`, `modeContainerWarning`, `invalidSourcePair`,
  `unavailable_cgroup_id_not_found`, `unavailable_cgroup_id_ambiguous`,
  `unavailable_env_not_set`, `unavailable_file_not_found`,
  `unavailable_permission_denied`, `unavailable_empty_or_placeholder`,
  `unavailable_invalid_format`, `warning_machine_id_not_host_mounted`.
  Ключи для `unavailableReason` и `warningCode` берутся через явный словарь в JS
  (`unavailableReason` → один из 7 ключей `unavailable_*`, `warningCode` → ключ
  `warning_machine_id_not_host_mounted`), с fallback на
  `t('licensePage.notAvailable')` для неизвестного кода — без динамического
  поиска неизвестных ключей и без показа сырого ключа на экране.
- `licenseActivate`: `title`, `fileLabel`, `tokenLabel`, `tokenPlaceholder`,
  `serialConfirmLabel`, `serialConfirmHint`, `slotsModeLabel`, `slotsModeKeep`,
  `slotsModeChange`, `slotsSelected`, `slotsUnlimited`, `precheckButton`,
  `prechecking`, `validOk`, `validButSlotsConflict`, `tokenInvalid`,
  `canActivateHint`, `activateButton`, `confirmTitle`, `confirmText`,
  `confirmSlotsChangeWarning`, `confirmButton`, `cancel`, `success`,
  `conflictsTitle`, `conflictNamespace`, `conflictSlug`, `conflictReason`,
  `fileTooLarge`, `tokenRequired`, `namespaceIDInvalid`, `refreshAfter`.
- `licenseSlots`: `title`, `searchPlaceholder`, `search`, `reset`, `name`,
  `enabledInPlatform`, `enabledYes`, `enabledNo`, `reserved`, `reservedYes`,
  `reservedNo`, `slotNumber`, `slotUnlimited`, `licenseAllowed`, `usableNow`,
  `action`, `assign`, `unassign`, `unassignConfirmTitle`,
  `unassignConfirmText`, `summary`.
- `licenseAgents`: `title`, `grantsTitle`, `noGrants`, `handle`,
  `namespaceSlugs`, `endpointsTitle`, `baseURL`, `source`, `toolkitEnabled`,
  `licensedGrant`, `noGrant`, `leaseSupport`, `leaseRequired`, `leaseSupported`,
  `leaseUnsupported`, `leaseRequiredYes`, `leaseRequiredNo`,
  `leaseRequiredUnknown`, `leaseUnknown`, `probeButton`, `probing`,
  `lastProbe`, `leaseHint`, `source_meta`, `source_probe`, `source_none`,
  `probe_ok`, `probe_secret_or_time_mismatch`, `probe_unsupported`,
  `probe_unreachable`, `probe_never`,
  и подсекция `probeCode` (`signature`, `expired`, `not_yet_valid`, `stream`,
  `body`, `namespace`, `replay`, `malformed`, `request`, `header`,
  `license_lease_not_configured`, `agent_unreachable`) — ключи сегментов без
  точек, обращение через явный TS-словарь функций `t`.
- `licenseHistory`: `title`, `empty`, `loadMore`, `activatedAt`, `serial`,
  `revision`, `customer`, `expiresAt`, `binding`, `active`, `tokenSHA256`,
  `activeBadge`.
- `licenseErrors` — полный набор ключей ровно по именам кодов (см. таблицу 4.3).

### 4.2. Дерево ключей `license.yaml` (compose)
- `banner`: `grace`, `expiringSoon`, `warnObservation`, `blocked`, `blockedAdminHint`
  (параметры `{date}` для дат в `grace`/`expiringSoon`; `blockedAdminHint` содержит
  текст пути `/system/license` без плейсхолдеров);
- `blocked`: `title`, `message`, `backToNamespaces`;
- `licenseErrors` — **тот же набор ключей**, что `licenseErrors` в admin файле
  (те же строки кодов!), чтобы единая функция перевода ошибки
  `t('licenseErrors.' + code)` работала идентично в обоих приложениях — с
  безопасным fallback на `fallbackMessage` от сервера, если код неизвестен).
  Обе реализации helper'ов (`translateLicenseError(t, code, fallbackMessage)` в
  `compose/src/lib/license-error.js` и `licenseErrorText(t, err)` в
  `admin/src/components/License/licenseError.js`) **принимают `t` параметром**
  (компонент передаёт глобальный `t` из `useI18n()`, без `keyPrefix`; сам helper
  в `.js` модуле не вызывает `useI18n()`, чтобы не зависеть от контекста setup)
  и выполняют ровно:
  `const v = code ? t(key) : ''; return (v && v !== key) ? v : (fallbackMessage || '')`
  где `key = 'licenseErrors.' + code`. Сравнение `v !== key` (а не `te`) выбрано
  потому, что `mergeMessages` в `i18n.ts` хранит **плоский** словарь ключей с
  точками, и именно такой способ (`v !== k`) уже использует `resolveScoped` в
  `i18n.ts:108-111`. Наличие unprefixed alias `licenseErrors.<code>` в этом
  плоском словаре гарантировано стартовой загрузкой обоих namespaces (раздел 4.4)
  и уникальностью имени секции `licenseErrors`.

### 4.3. Нормативная таблица сообщений `licenseErrors` (ru и en)
Каждая строка — ключ `licenseErrors.<код>` в обоих наборах locale файлов (ключи
пишутся в YAML в секции `licenseErrors:` вложенными именами `<код>: текст`, где
`<код>` содержит только буквы и `_`, без точек — YAML-флаттенер `flattenMessages`
корректно соберёт `<секция>.<код>`).

| Код (`<код>` подсекции) | Текст `ru` | Текст `en` |
|-------------------------|------------|------------|
| `license_missing` | Действующая лицензия не активирована. Обратитесь к администратору. | No active license is installed. Contact your administrator. |
| `license_expired` | Срок действия лицензии и льготный период истекли. Требуется активация новой лицензии. | The license term and grace period have expired. A new license must be activated. |
| `license_grace_active` | Лицензия просрочена: действует льготный период. Продлите лицензию до конца льготы. | The license has expired and is in its grace period. Renew it before the grace period ends. |
| `license_signature_invalid` | Недействительная подпись лицензии или повреждённый файл лицензии. | Invalid license signature or a corrupted license file. |
| `license_schema_invalid` | Некорректный формат лицензии или параметров запроса. Проверьте содержимое файла и поля формы. | Invalid license format or request parameters. Check the file contents and form fields. |
| `license_key_unknown` | Лицензия подписана неизвестным серверу ключом вендора (`kid`). | The license was signed with a vendor key ID (`kid`) that this server does not trust. |
| `license_verifier_unconfigured` | В серверной сборке не настроен доверенный публичный ключ вендора. Активация временно невозможна. | The server build has no trusted vendor public key configured. Activation is temporarily unavailable. |
| `license_not_yet_valid` | Срок действия лицензии ещё не наступил. Проверьте дату начала действия и часы сервера. | The license validity period has not started yet. Check the start date and the server clock. |
| `license_clock_invalid` | Несоответствие системного времени сервера и даты выпуска лицензии. Проверьте часы и синхронизацию времени. | The server clock differs significantly from the license issue time. Check the clock and time synchronization. |
| `binding_mismatch` | Лицензия выписана для другого оборудования или другого контейнера. Отпечаток этой инсталляции не совпадает. | This license was issued for different hardware or a different container. The fingerprint of this installation does not match. |
| `binding_source_unavailable` | Не удалось прочитать источник отпечатка, указанный в лицензии. Проверьте монтирование и права чтения либо перевыпустите лицензию. | The fingerprint source specified in the license could not be read. Check its mount and read permissions, or reissue the license. |
| `license_revision_rollback` | Загруженная ревизия лицензии старше уже принятой на этой инсталляции. Используйте файл актуальной или новой ревизии. | The license revision is older than one already accepted on this installation. Use a file with the current or a newer revision. |
| `namespace_not_licensed` | Пространство не входит в действующую лицензию (нет лицензионного слота). | This namespace is not covered by the active license (no license slot assigned). |
| `namespace_quota_exceeded` | Достигнут лимит пространств по лицензии. Освободите слот или активируйте лицензию с большим лимитом. | The namespace limit of the license has been reached. Free a slot or activate a license with a larger quota. |
| `namespace_slug_not_licensed` | Идентификатор (`slug`) этого пространства не разрешён условиями лицензии. | The namespace slug is not allowed by the license terms. |
| `license_slot_conflict` | Выбранный набор слотов не соответствует лимитам или списку пространств новой лицензии. | The selected slot assignment conflicts with the limits or namespace list of the new license. |
| `agent_not_licensed` | Этот внешний агент не включён в лицензию. | This external agent is not included in the license. |
| `agent_namespace_not_licensed` | Этот агент не имеет права работать в указанном пространстве по условиям лицензии. | This agent is not licensed to operate in the specified namespace. |
| `agent_endpoint_not_licensed` | Сетевой адрес назначения агента не зарегистрирован для этого агента или не соответствует лицензии. | The target network address is not registered for this agent or is not allowed by the license. |
| `license_lease_required` | Агент требует подписанное разрешение платформы на запуск операции. Прямой вызов запрещён. | The agent requires a signed platform permit to start an operation. Direct calls are forbidden. |
| `license_lease_invalid` | Разрешение на вызов агента недействительно, просрочено, уже использовано или не соответствует запросу. | The agent call permit is invalid, expired, already used, or does not match this request. |
| `license_interactive_user_required` | Эта операция с лицензией доступна только интерактивной сессии пользователя (не сервисному токену агента). | This license operation requires an interactive user session (service tokens of agents cannot perform it). |

Все **22** ключа таблицы присутствуют и в `ru`, и в `en` в обоих наборах файлов
с **разными** переведёнными текстами (совпадение `ru == en` для них недопустимо).
Для probe-подсказок `lastProbeCode` в admin секции `licenseAgents.probeCode`
переводятся значения (`signature` — «не совпадает общий секрет разрешений»,
`expired`/`not_yet_valid` — «часы сервера и агента расходятся более чем на 30 с»,
`license_lease_not_configured` — «на агенте не задан секрет разрешений» и т.д.).
Поиск подписи `probeCode` идёт через явный JS-словарь функций `t`; если
`lastProbeCode` не входит в этот словарь (например служебное `agent_http_500`
или `license_lease_required`), UI показывает саму строку `lastProbeCode` как
текст, а не ключ вида `licenseAgents.probeCode.agent_http_500`.

---

### 4.4. Обязательная регистрация namespaces в стартовых `src/i18n.js` (проверено по `i18n.ts`)

В `client3/lib/vue/src/i18n.ts`:
- `i18next` инициализируется списком `ns` из аргументов `i18n(app, appName, ...namespaces)`
  (`i18n.ts:150-203`) — **другие файлы каталога приложения `i18next` не загружает**;
- `loadAllNamespaces` + `mergeMessages` (`i18n.ts:227-238`) мержат в плоский
  словарь `vue-i18n` сообщения **только** тех namespaces, которые присутствуют в
  `i18next.services.resourceStore.data[locale]` (то есть загруженных при старте);
- `i18nOptions.namespaces` в `defineOptions` компонента сам по себе сетевую
  загрузку **не запускает** — `resolveScoped` (`i18n.ts:101-133`) только ищет
  уже загруженные ключи `<ns>.<key>` и затем `<key>` в глобальных сообщениях;
- серверный endpoint `GET /system/locale/{lang}/corteza-webapp-{app}` вызывает
  `locale.Global().EncodeExternal(w, r.Application, ll...)` (`system/rest/locales.go:92`)
  и отдаёт все namespaces приложения из embedded FS `pkg/locale` (которая
  собирается из `server/pkg/locale/src`), поэтому серверного кода локалей править
  не нужно — нужны YAML в `server/pkg/locale/src`, пересборка сервера для стенда
  и регистрация namespace в `src/i18n.js` webapp.

Поэтому обязательны две точечные правки (без них ни один ключ новых файлов не
окажется в `vue-i18n`, включая меню `CTheMainNav` и `licenseErrors.*`):
- `client3/web/admin/src/i18n.js` — в список аргументов `i18n(app, 'admin', ...)`
  добавлен `'system.license'` (по образцу уже присутствующего `'system.ai'`);
- `client3/web/compose/src/i18n.js` — в список аргументов `i18n(app, 'compose', ...)`
  добавлен `'license'`.

При этом проверяется, что среди всех **уже существующих** ключей других файлов
`corteza-webapp-admin` и `corteza-webapp-compose` нет коллизий unprefixed alias
с верхнеуровневыми секциями наших файлов (`licensePage`, `licenseModes`,
`licenseStates`, `licenseStatus`, `licenseFingerprints`, `licenseActivate`,
`licenseSlots`, `licenseAgents`, `licenseHistory`, `licenseErrors` для admin;
`banner`, `blocked`, `licenseErrors` для compose — проверяется скриптом по всем
существующим YAML этих каталогов: ни один такой плоский ключ не встречается в
других файлах, поэтому `mergeMessages` не пропустит наш alias из-за `!(k in merged)`).

---

## 5. Доступность, визуальная верификация и проверка i18n

- На странице `/system/license` все интерактивные элементы доступны с клавиатуры
  (нативные `<button>`, `<input>`, `<select>`), у полей есть `<label for>`, у
  статусных цветовых бейджей есть текстовые подписи (смысл не только в цвете),
  у модальных окон корректный `role="dialog"`/стандартная разметка Bootstrap 5
  (`modal-header`, `modal-title`, `modal-body`, `modal-footer`, кнопка закрытия
  `btn-close` с `aria-label`), фокус не теряется при открытии `Modal` (Bootstrap
  API сам управляет фокусом при `show()`).
- Обязательная проверка перед завершением фичи (см. `quickstart.md`):
  - сборки `client3/web/admin` и `client3/web/compose` через `yarn build` зелёные;
  - статическая проверка yaml на парсибельность и одинаковый набор ключей в ru и
    en (включая `licenseErrors.*`) + проверка отсутствия скалярных родителей
    (скрипт проверки в задачах верификации или тест — не путать с
    `checklists/requirements.md`);
  - живой прогон в браузере на стенде (chrome-devtools / браузерное тестирование):
    страница `/system/license` открывается, все 5 вкладок переключаются без
    ошибок в консоли, переключение ru/en меняет тексты заголовков и ошибок (нет
    сырых ключей `license...` на экране и нет ошибок vue-i18n
    `Message compilation error` или scalar parent), precheck показывает
    конфликт, модал активации открывается через Bootstrap и закрывается без
    зависших backdrop, баннер compose отображает grace/блокировку, ПТО блок
    передаёт `namespaceID` в URL запроса.
