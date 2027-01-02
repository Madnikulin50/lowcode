<template>
  <div class="container pt-2 pb-3">
    <c-content-header :title="$t('title')" />
    <div class="d-flex justify-content-end mb-2">
      <router-link
        class="btn btn-primary"
        :to="{ name: 'system.ai.pipelines.new' }"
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
            <th>{{ $t('col-steps') }}</th>
            <th>{{ $t('col-enabled') }}</th>
            <th />
          </tr>
        </thead>
        <tbody>
          <tr
            v-for="p in pipelines"
            :key="p.id"
          >
            <td>{{ p.name }}</td>
            <td><code>{{ p.handle }}</code></td>
            <td>{{ stepCount(p) }}</td>
            <td>
              <b-badge :variant="p.enabled ? 'success' : 'secondary'">
                {{ p.enabled ? $t('enabled-yes') : $t('enabled-no') }}
              </b-badge>
            </td>
            <td class="text-end">
              <router-link :to="{ name: 'system.ai.pipelines.edit', params: { pipelineID: p.id } }">
                {{ $t('open') }}
              </router-link>
            </td>
          </tr>
          <tr v-if="!pipelines.length">
            <td colspan="5" class="text-muted">{{ $t('empty') }}</td>
          </tr>
        </tbody>
      </table>
    </div>
  </div>
</template>

<script setup>
defineOptions({ i18nOptions: { namespaces: 'system.ai-pipelines' } })

import { ref, onMounted } from 'vue'

const pipelines = ref([])

onMounted(() => {
  window.__SystemAPI.aiWorkerPipelineList().then(({ set }) => {
    pipelines.value = set || []
  })
})

function stepCount (p) {
  try {
    return JSON.parse(p.steps || '[]').length
  } catch (e) {
    return 0
  }
}
</script>
