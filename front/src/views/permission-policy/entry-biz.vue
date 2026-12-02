<script setup lang="ts">
import { computed, provide } from 'vue';
import { useRoute } from 'vue-router';
import PermissionPolicyContent from './index.vue';

defineOptions({ name: 'PermissionPolicyEntryBiz' });

const route = useRoute();
const currentBizId = computed(() => Number(route.params.bizId) || 0);

provide('isBusinessPage', true);
provide('currentBizId', currentBizId);
</script>

<template>
  <PermissionPolicyContent />
</template>
