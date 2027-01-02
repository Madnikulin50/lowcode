<template>
  <div class="container pt-2 pb-3">
    <c-content-header :title="$t('title')" />
    <c-ai-run-journal scope="all" />
  </div>
</template>

<script setup>
defineOptions({ i18nOptions: { namespaces: 'system.ai-runs' } })

import CAiRunJournal from '../../../../components/AiWorkers/CAiRunJournal.vue'</script>
