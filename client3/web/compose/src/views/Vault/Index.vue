<template>
  <div class="container-fluid py-3 vault-view">
    <div class="d-flex align-items-center mb-3 flex-wrap gap-2">
      <h4 class="mb-0 me-auto">
        <font-awesome-icon :icon="['fas', 'vault']" class="me-2" />
        Хранилище секретов
      </h4>
      <div class="d-flex gap-2">
        <input
          v-model="query"
          type="search"
          class="form-control"
          placeholder="Поиск по названию"
          @input="debouncedLoad"
        >
        <select v-model="kindFilter" class="form-select" style="max-width: 160px" @change="load">
          <option value="">Все типы</option>
          <option v-for="k in kinds" :key="k.value" :value="k.value">{{ k.label }}</option>
        </select>
        <button class="btn btn-primary" @click="openEditor()">
          <font-awesome-icon :icon="['fas', 'plus']" class="me-1" />
          Добавить
        </button>
      </div>
    </div>

    <div v-if="error" class="alert alert-danger">{{ error }}</div>

    <div v-if="loading" class="text-muted py-4">Загрузка…</div>

    <div v-else-if="!items.length" class="text-muted py-4">
      Пусто. Добавьте первый секрет кнопкой «Добавить».
    </div>

    <div v-else class="row">
      <div v-for="item in items" :key="item.vaultItemID" class="col-12 col-md-6 col-xl-4 mb-3">
        <div class="card h-100">
          <div class="card-body">
            <div class="d-flex align-items-start">
              <div class="me-auto">
                <div class="fw-bold">{{ item.name }}</div>
                <div class="small text-muted">
                  {{ kindLabel(item.kind) }}
                  <span v-if="item.tags"> · {{ item.tags }}</span>
                </div>
              </div>
              <span v-if="item.ownerID !== currentUserID" class="badge bg-light text-dark border">расшарено</span>
            </div>

            <div v-if="item.username" class="small mt-2">
              <span class="text-muted">Логин:</span> {{ item.username }}
            </div>
            <div v-if="item.url" class="small">
              <span class="text-muted">URL:</span>
              <a :href="item.url" target="_blank" rel="noopener noreferrer">{{ item.url }}</a>
            </div>
            <div v-if="item.notes" class="small text-muted mt-1">{{ item.notes }}</div>
            <div class="small text-muted mt-1">Обновлено: {{ fmtTime(item.updatedAt || item.createdAt) }}</div>

            <div class="d-flex gap-1 mt-3 flex-wrap">
              <button class="btn btn-sm btn-outline-secondary" title="Показать секрет" @click="reveal(item)">
                <font-awesome-icon :icon="['fas', 'eye']" />
              </button>
              <button class="btn btn-sm btn-outline-secondary" title="Изменить" @click="openEditor(item)">
                <font-awesome-icon :icon="['fas', 'pen']" />
              </button>
              <button class="btn btn-sm btn-outline-secondary" title="Доступ" @click="openShares(item)">
                <font-awesome-icon :icon="['fas', 'user-plus']" />
              </button>
              <button class="btn btn-sm btn-outline-secondary" title="Версии" @click="openVersions(item)">
                <font-awesome-icon :icon="['fas', 'history']" />
              </button>
              <button
                v-if="item.ownerID === currentUserID"
                class="btn btn-sm btn-outline-danger ms-auto"
                title="Удалить"
                @click="remove(item)"
              >
                <font-awesome-icon :icon="['fas', 'trash']" />
              </button>
            </div>

            <div v-if="revealed[item.vaultItemID]" class="input-group input-group-sm mt-2">
              <input :value="revealed[item.vaultItemID]" type="text" class="form-control font-monospace" readonly>
              <button class="btn btn-outline-secondary" title="Скопировать" @click="copy(revealed[item.vaultItemID])">
                <font-awesome-icon :icon="['fas', 'copy']" />
              </button>
            </div>
          </div>
        </div>
      </div>
    </div>

    <!-- редактор -->
    <div v-if="editor" class="modal show d-block" tabindex="-1" @click.self="editor = null">
      <div class="modal-dialog">
        <div class="modal-content">
          <div class="modal-header">
            <h5 class="modal-title">{{ editor.vaultItemID ? 'Изменить' : 'Новый секрет' }}</h5>
            <button type="button" class="btn-close" @click="editor = null" />
          </div>
          <div class="modal-body">
            <div class="mb-2">
              <label class="form-label">Тип</label>
              <select v-model="editor.kind" class="form-select">
                <option v-for="k in kinds" :key="k.value" :value="k.value">{{ k.label }}</option>
              </select>
            </div>
            <div class="mb-2">
              <label class="form-label">Название *</label>
              <input v-model="editor.name" type="text" class="form-control">
            </div>
            <div class="mb-2">
              <label class="form-label">Логин</label>
              <input v-model="editor.username" type="text" class="form-control" autocomplete="off">
            </div>
            <div class="mb-2">
              <label class="form-label">Секрет {{ editor.vaultItemID ? '(пусто — не менять)' : '*' }}</label>
              <div class="input-group">
                <input
                  v-model="editor.secret"
                  :type="showSecret ? 'text' : 'password'"
                  class="form-control font-monospace"
                  autocomplete="new-password"
                >
                <button class="btn btn-outline-secondary" type="button" @click="showSecret = !showSecret">
                  <font-awesome-icon :icon="['fas', showSecret ? 'eye-slash' : 'eye']" />
                </button>
              </div>
            </div>
            <div class="mb-2">
              <label class="form-label">URL</label>
              <input v-model="editor.url" type="text" class="form-control">
            </div>
            <div class="mb-2">
              <label class="form-label">Заметки</label>
              <textarea v-model="editor.notes" class="form-control" rows="2" />
            </div>
            <div class="mb-2">
              <label class="form-label">Метки (через запятую)</label>
              <input v-model="editor.tags" type="text" class="form-control">
            </div>
          </div>
          <div class="modal-footer">
            <button class="btn btn-outline-secondary" @click="editor = null">Отмена</button>
            <button class="btn btn-primary" :disabled="saving" @click="save">
              {{ saving ? 'Сохранение…' : 'Сохранить' }}
            </button>
          </div>
        </div>
      </div>
    </div>

    <!-- доступ -->
    <div v-if="sharesFor" class="modal show d-block" tabindex="-1" @click.self="sharesFor = null">
      <div class="modal-dialog">
        <div class="modal-content">
          <div class="modal-header">
            <h5 class="modal-title">Доступ: {{ sharesFor.name }}</h5>
            <button type="button" class="btn-close" @click="sharesFor = null" />
          </div>
          <div class="modal-body">
            <table v-if="shares.length" class="table table-sm align-middle">
              <thead>
                <tr>
                  <th>Кому</th>
                  <th>Уровень</th>
                  <th />
                </tr>
              </thead>
              <tbody>
                <tr v-for="s in shares" :key="s.shareID">
                  <td>{{ s.userID ? `Пользователь ${s.userID}` : `Роль ${roleName(s.roleID)}` }}</td>
                  <td>{{ levelLabel(s.level) }}</td>
                  <td class="text-end">
                    <button class="btn btn-sm btn-outline-danger" @click="unshare(s)">
                      <font-awesome-icon :icon="['fas', 'times']" />
                    </button>
                  </td>
                </tr>
              </tbody>
            </table>
            <p v-else class="text-muted">Пока никому не расшарено.</p>

            <div class="border-top pt-3 mt-2">
              <div class="row g-2 align-items-end">
                <div class="col-4">
                  <label class="form-label">Кому</label>
                  <select v-model="shareDraft.target" class="form-select">
                    <option value="user">Пользователь</option>
                    <option value="role">Роль</option>
                  </select>
                </div>
                <div class="col-4">
                  <label class="form-label">{{ shareDraft.target === 'role' ? 'Роль' : 'ID пользователя' }}</label>
                  <select v-if="shareDraft.target === 'role'" v-model="shareDraft.roleID" class="form-select">
                    <option v-for="r in roles" :key="r.roleID" :value="r.roleID">{{ r.name || r.handle }}</option>
                  </select>
                  <input v-else v-model="shareDraft.userID" type="text" class="form-control" placeholder="ID">
                </div>
                <div class="col-3">
                  <label class="form-label">Уровень</label>
                  <select v-model="shareDraft.level" class="form-select">
                    <option value="read">Чтение</option>
                    <option value="reveal">Чтение + показ</option>
                    <option value="manage">Полный</option>
                  </select>
                </div>
                <div class="col-1">
                  <button class="btn btn-primary" :disabled="saving" @click="share">
                    <font-awesome-icon :icon="['fas', 'plus']" />
                  </button>
                </div>
              </div>
            </div>
          </div>
        </div>
      </div>
    </div>

    <!-- версии -->
    <div v-if="versionsFor" class="modal show d-block" tabindex="-1" @click.self="versionsFor = null">
      <div class="modal-dialog">
        <div class="modal-content">
          <div class="modal-header">
            <h5 class="modal-title">Версии: {{ versionsFor.name }}</h5>
            <button type="button" class="btn-close" @click="versionsFor = null" />
          </div>
          <div class="modal-body">
            <table v-if="versions.length" class="table table-sm align-middle">
              <thead>
                <tr>
                  <th>Версия</th>
                  <th>Когда</th>
                  <th>Кто</th>
                  <th />
                </tr>
              </thead>
              <tbody>
                <tr v-for="v in versions" :key="v.versionID">
                  <td class="font-monospace">{{ v.versionID }}</td>
                  <td>{{ fmtTime(v.createdAt) }}</td>
                  <td>{{ v.createdBy }}</td>
                  <td class="text-end">
                    <button class="btn btn-sm btn-outline-secondary" @click="restoreVersion(v)">
                      Восстановить
                    </button>
                  </td>
                </tr>
              </tbody>
            </table>
            <p v-else class="text-muted">Версий нет.</p>
          </div>
        </div>
      </div>
    </div>
  </div>
</template>

<script setup>
import { inject, onMounted, reactive, ref } from 'vue'

const $SystemAPI = inject('$SystemAPI')

const kinds = [
  { value: 'password', label: 'Пароль' },
  { value: 'secret', label: 'Секрет' },
  { value: 'note', label: 'Заметка' },
  { value: 'token', label: 'Токен' },
  { value: 'key', label: 'Ключ' },
  { value: 'other', label: 'Другое' },
]

const items = ref([])
const roles = ref([])
const loading = ref(false)
const saving = ref(false)
const error = ref('')
const query = ref('')
const kindFilter = ref('')

const editor = ref(null)
const showSecret = ref(false)
const sharesFor = ref(null)
const shares = ref([])
const shareDraft = reactive({ target: 'user', userID: '', roleID: '', level: 'read' })
const versionsFor = ref(null)
const versions = ref([])
const revealed = reactive({})

let queryTimer = null
let revealTimer = null

const currentUserID = (window.__auth?.user || {}).userID

function debouncedLoad () {
  clearTimeout(queryTimer)
  queryTimer = setTimeout(load, 300)
}

async function load () {
  loading.value = true
  error.value = ''
  try {
    const { response } = await $SystemAPI.vaultList({
      query: query.value,
      kind: kindFilter.value,
      limit: 200,
    })
    items.value = response?.set || []
  } catch (e) {
    error.value = eMessage(e)
  } finally {
    loading.value = false
  }
}

async function loadRoles () {
  try {
    const { response } = await $SystemAPI.roleList({ limit: 200 })
    roles.value = response?.set || []
  } catch (e) {
    // роли недоступны — останется ввод ID
  }
}

function openEditor (item) {
  showSecret.value = false
  editor.value = item
    ? { ...item, secret: '' }
    : { kind: 'password', name: '', username: '', secret: '', url: '', notes: '', tags: '' }
}

async function save () {
  saving.value = true
  error.value = ''
  try {
    const e = editor.value
    if (e.vaultItemID) {
      await $SystemAPI.vaultUpdate({
        vaultItemID: e.vaultItemID,
        kind: e.kind,
        name: e.name,
        username: e.username,
        secret: e.secret,
        url: e.url,
        notes: e.notes,
        tags: e.tags,
      })
    } else {
      await $SystemAPI.vaultCreate({
        kind: e.kind,
        name: e.name,
        username: e.username,
        secret: e.secret,
        url: e.url,
        notes: e.notes,
        tags: e.tags,
      })
    }
    editor.value = null
    await load()
  } catch (e) {
    error.value = eMessage(e)
  } finally {
    saving.value = false
  }
}

async function remove (item) {
  if (!window.confirm(`Удалить «${item.name}»?`)) return
  try {
    await $SystemAPI.vaultDelete({ vaultItemID: item.vaultItemID })
    await load()
  } catch (e) {
    error.value = eMessage(e)
  }
}

async function reveal (item) {
  if (revealed[item.vaultItemID]) {
    delete revealed[item.vaultItemID]
    return
  }
  try {
    const { response } = await $SystemAPI.vaultReveal({ vaultItemID: item.vaultItemID })
    revealed[item.vaultItemID] = response?.secret || ''
    clearTimeout(revealTimer)
    revealTimer = setTimeout(() => {
      for (const k of Object.keys(revealed)) delete revealed[k]
    }, 60000)
  } catch (e) {
    error.value = eMessage(e)
  }
}

async function openShares (item) {
  sharesFor.value = item
  await loadShares()
}

async function loadShares () {
  try {
    const { response } = await $SystemAPI.vaultListShares({ vaultItemID: sharesFor.value.vaultItemID })
    shares.value = response?.set || []
  } catch (e) {
    error.value = eMessage(e)
  }
}

async function share () {
  saving.value = true
  try {
    await $SystemAPI.vaultShare({
      vaultItemID: sharesFor.value.vaultItemID,
      userID: shareDraft.target === 'user' ? shareDraft.userID : undefined,
      roleID: shareDraft.target === 'role' ? shareDraft.roleID : undefined,
      level: shareDraft.level,
    })
    await loadShares()
  } catch (e) {
    error.value = eMessage(e)
  } finally {
    saving.value = false
  }
}

async function unshare (s) {
  try {
    await $SystemAPI.vaultUnshare({ vaultItemID: sharesFor.value.vaultItemID, shareID: s.shareID })
    await loadShares()
  } catch (e) {
    error.value = eMessage(e)
  }
}

async function openVersions (item) {
  versionsFor.value = item
  try {
    const { response } = await $SystemAPI.vaultListVersions({ vaultItemID: item.vaultItemID })
    versions.value = response?.set || []
  } catch (e) {
    error.value = eMessage(e)
  }
}

async function restoreVersion (v) {
  if (!window.confirm(`Восстановить версию ${v.versionID}? Будет создана новая версия.`)) return
  try {
    await $SystemAPI.vaultRestoreVersion({ vaultItemID: versionsFor.value.vaultItemID, versionID: v.versionID })
    versionsFor.value = null
    await load()
  } catch (e) {
    error.value = eMessage(e)
  }
}

async function copy (text) {
  try {
    await navigator.clipboard.writeText(text)
  } catch (e) {
    // clipboard недоступен — игнорируем
  }
}

function kindLabel (v) {
  return (kinds.find(k => k.value === v) || {}).label || v
}

function levelLabel (v) {
  return { read: 'Чтение', reveal: 'Чтение + показ', manage: 'Полный' }[v] || v
}

function roleName (id) {
  const r = roles.value.find(r => String(r.roleID) === String(id))
  return r ? (r.name || r.handle) : id
}

function fmtTime (v) {
  if (!v) return ''
  try {
    return new Date(v).toLocaleString()
  } catch (e) {
    return v
  }
}

function eMessage (e) {
  return e?.message || (e?.response?.error ? `${e.response.error} (${e.response.message || ''})`.trim() : String(e))
}

onMounted(() => {
  load()
  loadRoles()
})
</script>

<style scoped>
.vault-view .modal {
  background: rgba(0, 0, 0, 0.4);
}
</style>
