<template>
  <div class="container pt-2 pb-3">
    <c-content-header :title="$t('title')" />
    <div class="d-flex justify-content-end mb-2">
      <router-link
        class="btn btn-primary"
        :to="{ name: 'system.ai.workers.new' }"
      >
        {{ $t('add') }}
      </router-link>
    </div>

    <div class="card">
      <table class="table mb-0">
        <thead>
          <tr>
            <th>{{ $t('col-name') }}</th>
            <th>{{ $t('col-handle') }}</th>
            <th>{{ $t('col-template') }}</th>
            <th>{{ $t('col-model') }}</th>
            <th>{{ $t('col-enabled') }}</th>
            <th />
          </tr>
        </thead>
        <tbody>
          <tr
            v-for="w in workers"
            :key="w.id"
          >
            <td>{{ w.name }}</td>
            <td><code>{{ w.handle }}</code></td>
            <td>{{ w.templateKey || 'custom' }}</td>
            <td>{{ w.model || '—' }}</td>
            <td>
              <b-badge :variant="w.enabled ? 'success' : 'secondary'">
                {{ w.enabled ? $t('enabled-yes') : $t('enabled-no') }}
              </b-badge>
            </td>
            <td class="text-end">
              <router-link :to="{ name: 'system.ai.workers.edit', params: { workerID: w.id } }">
                {{ $t('open') }}
              </router-link>
            </td>
          </tr>
          <tr v-if="!workers.length">
            <td colspan="6" class="text-muted">{{ $t('empty') }}</td>
          </tr>
        </tbody>
      </table>
    </div>
  </div>
</template>

<script setup>
defineOptions({ i18nOptions: { namespaces: 'system.ai-workers' } })

import { ref, onMounted } from 'vue'

const workers = ref([])

onMounted(() => {
  window.__SystemAPI.aiWorkerList().then(({ set }) => {
    workers.value = set || []
  })
})
</script>
