<template>
  <b-card data-test-id="ai-worker-documents">
    <h5>{{ $t('title') }}</h5>
    <p class="text-muted small">
      {{ $t('formats') }}
    </p>

    <div class="mb-3">
      <input
        ref="fileInput"
        type="file"
        data-test-id="input-file"
        class="form-control"
        :disabled="uploading"
        @change="upload"
      >
    </div>

    <table class="table">
      <thead>
        <tr>
          <th>{{ $t('col-name') }}</th>
          <th>{{ $t('col-status') }}</th>
          <th>{{ $t('col-error') }}</th>
          <th />
        </tr>
      </thead>
      <tbody>
        <tr
          v-for="doc in documents"
          :key="doc.id"
          data-test-id="document-row"
        >
          <td>{{ doc.name }}</td>
          <td>
            <b-badge :variant="statusVariant(doc.status)">
              {{ $t(`status.${doc.status}`, doc.status) }}
            </b-badge>
          </td>
          <td class="small text-muted">
            {{ doc.error }}
          </td>
          <td class="text-end">
            <b-button
              size="sm"
              variant="outline-secondary"
              data-test-id="btn-reindex"
              :disabled="doc.status === 'queued' || doc.status === 'indexing'"
              @click="reindex(doc)"
            >
              {{ $t('reindex') }}
            </b-button>
            <b-button
              size="sm"
              variant="outline-danger"
              data-test-id="btn-delete"
              @click="remove(doc)"
            >
              {{ $t('delete') }}
            </b-button>
          </td>
        </tr>
        <tr v-if="!documents.length">
          <td
            colspan="4"
            class="text-muted"
            data-test-id="empty"
          >
            {{ $t('empty') }}
          </td>
        </tr>
      </tbody>
    </table>
  </b-card>
</template>

<script setup>
defineOptions({ i18nOptions: { namespaces: 'system.ai-workers', keyPrefix: 'documents' } })

import { ref, onMounted } from 'vue' 

const props = defineProps({
  workerID: { type: String, required: true },
})

const emit = defineEmits(['error'])

const documents = ref([])
const fileInput = ref(null)
const uploading = ref(false)

const api = () => window.__SystemAPI

onMounted(load)

function load () {
  api().aiWorkerDocumentList({ workerID: props.workerID }).then(({ set }) => {
    documents.value = set || []
  }).catch(err => emit('error', err))
}

function upload (e) {
  const file = e.target.files && e.target.files[0]
  if (!file) return
  uploading.value = true
  api().aiWorkerDocumentUpload({ workerID: props.workerID, file }).then(() => {
    load()
  }).catch(err => emit('error', err)).finally(() => {
    uploading.value = false
    if (fileInput.value) fileInput.value.value = ''
  })
}

function reindex (doc) {
  api().aiWorkerDocumentReindex({ workerID: props.workerID, documentID: doc.id }).then(load).catch(err => emit('error', err))
}

function remove (doc) {
  api().aiWorkerDocumentDelete({ workerID: props.workerID, documentID: doc.id }).then(load).catch(err => emit('error', err))
}

function statusVariant (status) {
  switch (status) {
    case 'ready': return 'success'
    case 'error': return 'danger'
    case 'needs_reindex': return 'warning'
    case 'indexing': return 'info'
    default: return 'secondary'
  }
}

defineExpose({ load, statusVariant })
</script>
