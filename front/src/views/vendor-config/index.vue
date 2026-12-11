<script setup lang="ts">
import { computed, provide } from 'vue';
import { onBeforeRouteUpdate, useRoute } from 'vue-router';
import { useI18n } from 'vue-i18n';
import { Message } from 'bkui-vue';
import { VendorEnum } from '@/common/constant';
import { MENU_RESOURCE_PERMISSION_POLICY } from '@/constants/menu-symbol';
import { isViewAuthorized } from '@/constants/view-auth';
import { useAuthStore } from '@/store/auth';
import routerAction from '@/router/utils/action';
import VendorSelector from '@/components/vendor-selector/index.vue';
import { DEFAULT_VENDOR_CONFIG_VENDOR, isSupportedVendorConfigVendor } from './route-config';

defineOptions({ name: 'VendorConfig' });

const { t } = useI18n();
const route = useRoute();
const authStore = useAuthStore();

const tabPanels = [{ name: 'permission-policy', routeName: MENU_RESOURCE_PERMISSION_POLICY, label: t('权限策略库') }];

// 按视图权限过滤可见 tab；直接落入无权限页时由外层 RouterView 接管，不会进入本壳
const visibleTabPanels = computed(() => tabPanels.filter((panel) => isViewAuthorized(panel.routeName, authStore)));

// 一级路由参数：云厂商（只接受支持白名单内的厂商，异常参数兜底为默认厂商，防止非法入参发请求）
const currentVendor = computed<VendorEnum>(() =>
  isSupportedVendorConfigVendor(route.params.vendor) ? route.params.vendor : DEFAULT_VENDOR_CONFIG_VENDOR,
);

// 同页内手动修改 URL 中的 :vendor 参数时，同样拦截不支持的厂商并保留原路由状态
onBeforeRouteUpdate((to) => {
  if (!to.params.vendor || isSupportedVendorConfigVendor(to.params.vendor)) return true;
  Message({ theme: 'warning', message: t('暂不支持该云厂商') });
  return false;
});

// 二级路由：当前激活的 tab 模块
const tabActive = computed(
  () =>
    visibleTabPanels.value.find((panel) => panel.routeName === route.name)?.name ??
    visibleTabPanels.value[0]?.name ??
    tabPanels[0].name,
);

const handleTabChange = (name: string) => {
  const target = visibleTabPanels.value.find((panel) => panel.name === name);
  if (!target || target.routeName === route.name) return;
  routerAction.redirect({ name: target.routeName, params: { vendor: currentVendor.value } }, { replace: true });
};

const handleVendorChange = (vendor: VendorEnum) => {
  if (!isSupportedVendorConfigVendor(vendor)) {
    Message({ theme: 'warning', message: t('暂不支持该云厂商') });
    return;
  }
  const target =
    visibleTabPanels.value.find((panel) => panel.name === tabActive.value) ?? visibleTabPanels.value[0] ?? tabPanels[0];
  routerAction.redirect({ name: target.routeName, params: { vendor } }, { replace: true });
};

provide('currentVendor', currentVendor);
</script>

<template>
  <div class="vendor-config-page">
    <div class="page-header">
      <Teleport defer to="#breadcrumbLeft">
        <VendorSelector
          style="margin-left: 12px"
          :model-value="currentVendor"
          :disabled="true"
          @change="handleVendorChange"
        />
      </Teleport>
    </div>
    <div class="page-content">
      <bk-tab :active="tabActive" type="unborder-card" @change="handleTabChange">
        <bk-tab-panel v-for="panel in visibleTabPanels" :key="panel.name" :name="panel.name" :label="panel.label">
          <RouterView v-if="tabActive === panel.name" />
        </bk-tab-panel>
      </bk-tab>
    </div>
  </div>
</template>

<style lang="scss" scoped>
.vendor-config-page {
  height: 100%;
  display: flex;
  flex-direction: column;

  .page-header {
    flex-shrink: 0;
    padding: 0 24px;
    margin-bottom: 16px;
  }

  .page-content {
    flex: 1;
    overflow: hidden;

    :deep(.bk-tab) {
      height: 100%;

      .bk-tab-header {
        padding: 0 24px;
        background: #fff;
        border-bottom: none;
      }

      .bk-tab-content {
        height: calc(100% - 42px);
        padding: 0;
        background: none;
        overflow: auto;
      }
    }
  }
}
</style>
