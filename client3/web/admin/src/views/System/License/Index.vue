<template>
  <div class="container-xl py-4">
    <div class="d-flex align-items-center justify-content-between mb-3">
      <h1 class="h3 mb-0">
        {{ $t('licensePage.title') }}
      </h1>
      <button
        type="button"
        class="btn btn-outline-primary btn-sm"
        :disabled="loading"
        @click="load"
      >
        {{ $t('licensePage.refresh') }}
      </button>
    </div>

    <div
      v-if="error"
      class="alert alert-danger"
    >
      {{ error }}
    </div>

    <ul class="nav nav-tabs mb-3">
      <li
        v-for="tab in tabs"
        :key="tab.key"
        class="nav-item"
      >
        <a
          class="nav-link"
          :class="{ active: activeTab === tab.key }"
          href="#"
          @click.prevent="activeTab = tab.key"
        >{{ tab.label }}</a>
      </li>
    </ul>

    <div v-if="loading && !status">
      <p>{{ $t('licensePage.loading') }}</p>
    </div>

    <template v-else-if="status">
      <!-- Обзор -->
      <div v-if="activeTab === 'overview'">
        <div class="row">
          <div class="col-md-6">
            <div class="card mb-3">
              <div class="card-header">
                {{ $t('licensePage.overview.title') }}
              </div>
              <div class="card-body">
                <dl class="row mb-0">
                  <dt class="col-sm-4">
                    {{ $t('licensePage.overview.state') }}
                  </dt>
                  <dd class="col-sm-8">
                    <span
                      class="badge"
                      :class="stateBadgeClass"
                    >{{ stateName }}</span>
                  </dd>

                  <dt class="col-sm-4">
                    {{ $t('licensePage.overview.mode') }}
                  </dt>
                  <dd class="col-sm-8">
                    {{ modeName }}
                    <span
                      v-if="status.invalidModeValue"
                      class="text-warning"
                    >({{ status.configuredMode }})</span>
                  </dd>

                  <template v-if="details">
                    <dt class="col-sm-4">
                      {{ $t('licensePage.overview.serial') }}
                    </dt>
                    <dd class="col-sm-8">
                      {{ details.serial || '—' }}
                    </dd>

                    <dt class="col-sm-4">
                      {{ $t('licensePage.overview.revision') }}
                    </dt>
                    <dd class="col-sm-8">
                      {{ details.revision || '—' }}
                    </dd>

                    <dt class="col-sm-4">
                      {{ $t('licensePage.overview.customer') }}
                    </dt>
                    <dd class="col-sm-8">
                      {{ details.customer || '—' }}
                    </dd>

                    <dt class="col-sm-4">
                      {{ $t('licensePage.overview.expiresAt') }}
                    </dt>
                    <dd class="col-sm-8">
                      {{ status.expiresAt || '—' }}
                    </dd>

                    <dt
                      v-if="status.graceUntil"
                      class="col-sm-4"
                    >
                      {{ $t('licensePage.overview.graceUntil') }}
                    </dt>
                    <dd
                      v-if="status.graceUntil"
                      class="col-sm-8"
                    >
                      {{ status.graceUntil }}
                    </dd>
                  </template>
                </dl>
              </div>
            </div>
          </div>

          <div class="col-md-6">
            <div
              v-if="details && details.binding"
              class="card mb-3"
            >
              <div class="card-header">
                {{ $t('licensePage.overview.binding.title') }}
              </div>
              <div class="card-body">
                <dl class="row mb-0">
                  <dt class="col-sm-4">
                    {{ $t('licensePage.overview.binding.mode') }}
                  </dt>
                  <dd class="col-sm-8">
                    {{ details.binding.mode || '—' }}
                  </dd>
                  <dt class="col-sm-4">
                    {{ $t('licensePage.overview.binding.source') }}
                  </dt>
                  <dd class="col-sm-8">
                    {{ details.binding.source || '—' }}
                  </dd>
                  <dt class="col-sm-4">
                    {{ $t('licensePage.overview.binding.fingerprint') }}
                  </dt>
                  <dd class="col-sm-8 text-break">
                    {{ details.binding.fingerprint || '—' }}
                  </dd>
                </dl>
              </div>
            </div>

            <div
              v-if="details"
              class="card mb-3"
            >
              <div class="card-header">
                {{ $t('licensePage.overview.limits.title') }}
              </div>
              <div class="card-body">
                <p class="mb-1">
                  {{ $t('licensePage.overview.limits.usedSlots') }}:
                  {{ details.limits.usedSlots }}
                  <template v-if="details.limits.maxNamespaces !== null && details.limits.maxNamespaces !== undefined">
                    / {{ details.limits.maxNamespaces }}
                  </template>
                  <span
                    v-else
                    class="text-muted"
                  >({{ $t('licensePage.slots.unlimited') }})</span>
                </p>
                <p
                  v-if="details.limits.namespaceSlugs && details.limits.namespaceSlugs.length"
                  class="mb-0"
                >
                  {{ $t('licensePage.overview.limits.namespaceSlugs') }}:
                  <code>{{ details.limits.namespaceSlugs.join(', ') }}</code>
                </p>
              </div>
            </div>

            <div
              v-if="details && details.warn && (details.warn.namespaceViolations > 0 || details.warn.agentViolations > 0)"
              class="card mb-3 border-warning"
            >
              <div class="card-header">
                {{ $t('licensePage.overview.warn.title') }}
              </div>
              <div class="card-body">
                <p class="mb-0">
                  {{ $t('licensePage.overview.warn.namespaceViolations') }}:
                  {{ details.warn.namespaceViolations }};
                  {{ $t('licensePage.overview.warn.agentViolations') }}:
                  {{ details.warn.agentViolations }}
                </p>
              </div>
            </div>
          </div>
        </div>
      </div>

      <!-- Активация -->
      <div v-else-if="activeTab === 'activate'">
        <c-license-activate-card
          :can-activate-perm="canActivatePerm"
          @activated="onActivated"
        />
      </div>

      <!-- Слоты -->
      <div v-else-if="activeTab === 'slots'">
        <c-license-slots-table
          :can-assign="canAssign"
          :refresh-key="slotsRefreshKey"
          @error="error = $event"
          @changed="load"
        />
      </div>

      <!-- Агенты (US2) -->
      <div v-else-if="activeTab === 'agents'">
        <c-license-agents-card />
      </div>

      <!-- История -->
      <div v-else-if="activeTab === 'history'">
        <div class="card">
          <div class="card-header">
            {{ $t('licensePage.history.title') }}
          </div>
          <div class="card-body p-0">
            <table class="table table-hover mb-0">
              <thead>
                <tr>
                  <th>{{ $t('licensePage.history.columns.serial') }}</th>
                  <th>{{ $t('licensePage.history.columns.revision') }}</th>
                  <th>{{ $t('licensePage.history.columns.customer') }}</th>
                  <th>{{ $t('licensePage.history.columns.activatedAt') }}</th>
                  <th>{{ $t('licensePage.history.columns.active') }}</th>
                </tr>
              </thead>
              <tbody>
                <tr
                  v-for="a in activations"
                  :key="a.activationID"
                >
                  <td><code>{{ a.serial }}</code></td>
                  <td>{{ a.revision }}</td>
                  <td>{{ a.customer }}</td>
                  <td>{{ a.activatedAt }}</td>
                  <td>
                    <span
                      v-if="a.active"
                      class="badge bg-success"
                    >✓</span>
                  </td>
                </tr>
              </tbody>
            </table>
          </div>
          <div
            v-if="hasMore"
            class="card-footer"
          >
            <button
              type="button"
              class="btn btn-outline-primary btn-sm"
              @click="loadMoreActivations"
            >
              {{ $t('licensePage.history.loadMore') }}
            </button>
          </div>
        </div>
      </div>
    </template>
  </div>
</template>

<script setup>
// Страница лицензирования Admin (specs/010, FR-040): обзор/активация/слоты/история.
defineOptions({ i18nOptions: { namespaces: ['system.license'] } })

import { ref, computed, onMounted, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { licenseErrorText } from '../../../components/License/licenseError'
import CLicenseAgentsCard from '../../../components/License/CLicenseAgentsCard.vue'
import CLicenseActivateCard from '../../../components/License/CLicenseActivateCard.vue'
import CLicenseSlotsTable from '../../../components/License/CLicenseSlotsTable.vue'

const { t } = useI18n()

const SystemAPI = window.__SystemAPI

const loading = ref(false)
const error = ref('')
const status = ref(null)
const activeTab = ref('overview')

const slotsRefreshKey = ref(0)
const activations = ref([])
const hasMore = ref(false)
let nextCursor = ''

const tabs = computed(() => [
  { key: 'overview', label: t('licensePage.overview.title') },
  { key: 'activate', label: t('licensePage.activate.title') },
  { key: 'slots', label: t('licensePage.slots.title') },
  { key: 'workers', label: t('licensePage.workers.title') },
  { key: 'agents', label: t('licensePage.overview.agents.title') },
  { key: 'history', label: t('licensePage.history.title') },
])

const details = computed(() => status.value?.details)
const canActivatePerm = computed(() => status.value?.permissions?.activate)
const canAssign = computed(() => status.value?.permissions?.assign)

async function load () {
  loading.value = true
  error.value = ''
  try {
    status.value = await SystemAPI.licenseStatus()
    if (!details.value && status.value.permissions?.read === false && activeTab.value !== 'overview') {
      activeTab.value = 'overview'
    }
  } catch (e) {
    error.value = licenseErrorText(t, e) || e.message
  } finally {
    loading.value = false
  }
}

async function loadActivations (reset = true) {
  try {
    const out = await SystemAPI.licenseActivations({ limit: 50, pageCursor: reset ? undefined : nextCursor })
    activations.value = reset ? (out.items || []) : activations.value.concat(out.items || [])
    hasMore.value = !!out.hasMore
    nextCursor = out.nextCursor || ''
  } catch (e) {
    error.value = licenseErrorText(t, e) || e.message
  }
}

function loadMoreActivations () {
  loadActivations(false)
}

watch(activeTab, (tab) => {
  if (tab === 'history' && !activations.value.length) loadActivations()
})

function onActivated () {
  slotsRefreshKey.value++
  activeTab.value = 'overview'
  load()
}

onMounted(() => {
  load()
})
</script>
