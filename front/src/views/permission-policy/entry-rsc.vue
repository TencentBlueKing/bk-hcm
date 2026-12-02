<script setup lang="ts">
import { computed, provide } from 'vue';
import PermissionPolicyContent from './index.vue';

defineOptions({ name: 'PermissionPolicyEntryRsc' });

const currentBizId = computed(() => 0);

provide('isResourcePage', true);
provide('isBusinessPage', false);
provide('currentBizId', currentBizId);
</script>

<template>
  <PermissionPolicyContent />
</template>
