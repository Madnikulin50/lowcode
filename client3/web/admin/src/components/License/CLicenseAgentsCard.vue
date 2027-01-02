<template>
  <div class="card">
    <div class="card-header d-flex align-items-center justify-content-between">
      <span>{{ $t('licensePage.overview.agents.title') }}</span>
      <button
        type="button"
        class="btn btn-outline-primary btn-sm"
        :disabled="probing"
        @click="load"
      >
        {{ $t('licensePage.refresh') }}
      </button>
    </div>
    <div class="card-body">
      <h6 class="text-muted">
        {{ $t('licensePage.overview.agents.title') }}
      </h6>
      <p
        v-if="!grants.length"
        class="text-muted"
      >
        {{ $t('licensePage.overview.agents.empty') }}
      </p>
      <ul
        v-else
        class="list-unstyled"
      >
        <li
          v-for="g in grants"
          :key="g.handle"
        >
          <code>{{ g.handle }}</code>
          → {{ (g.namespaceSlugs || []).join(', ') }}
        </li>
      </ul>

      <h6 class="text-muted mt-3">
        Endpoints
      </h6>
      <table class="table table-sm table-hover">
        <thead>
          <tr>
            <th>{{ $t('licensePage.overview.agents.handle') }}</th>
            <th>URL</th>
            <th>permit</th>
            <th />
          </tr>
        </thead>
        <tbody>
          <tr
            v-for="ep in endpoints"
            :key="ep.handle + ep.baseURL"
          >
            <td><code>{{ ep.handle }}</code></td>
            <td class="text-break">
              {{ ep.baseURL }}
            </td>
            <td>
              <span
                class="badge"
                :class="ep.leaseSupport ? 'bg-success' : 'bg-secondary'"
              >{{ ep.leaseSupport || '—' }}</span>
              <span
                v-if="ep.leaseRequired"
                class="badge bg-warning text-dark ms-1"
              >required</span>
            </td>
            <td class="text-end">
              <button
                type="button"
                class="btn btn-outline-primary btn-sm"
                :disabled="probing"
                @click="probe(ep)"
              >
                probe
              </button>
            </td>
          </tr>
        </tbody>
      </table>

      <div
        v-if="probeResult"
        class="alert mt-3"
        :class="probeResult.ok ? 'alert-success' : 'alert-warning'"
      >
        <code>{{ probeResult.handle }}</code>: {{ probeResult.code }}
        <span
          v-if="probeResult.reason"
          class="text-muted"
        >— {{ probeResult.reason }}</span>
      </div>
    </div>
  </div>
</template>

<script setup>
// Вкладка «Агенты» лицензии (specs/010 US2): гранты агентов, endpoint'ы,
// проба permit (probe-lease).
defineOptions({ i18nOptions: { namespaces: ['system.license'] } })

import { ref, onMounted } from 'vue'

const SystemAPI = window.__SystemAPI

const grants = ref([])
const endpoints = ref([])
const probing = ref(false)
const probeResult = ref(null)

async function load () {
  try {
    const out = await SystemAPI.licenseAgents()
    grants.value = out.grants || []
    endpoints.value = out.endpoints || []
  } catch (e) {
    // permissions.read отсутствует — карточка скрыта выше.
  }
}

async function probe (ep) {
  probing.value = true
  probeResult.value = null
  try {
    probeResult.value = await SystemAPI.licenseProbeAgentLease({ handle: ep.handle, baseURL: ep.baseURL })
  } catch (e) {
    probeResult.value = { handle: ep.handle, ok: false, code: (e && e.meta && e.meta.code) || 'error', reason: e && e.message }
  } finally {
    probing.value = false
  }
}

onMounted(load)
</script>
