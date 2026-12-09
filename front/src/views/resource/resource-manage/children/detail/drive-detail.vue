<script lang="ts" setup>
import { CloudType } from '@/typings/account';

import DetailTab from '../../common/tab/detail-tab';
import DetailInfo from '../../common/info/detail-info';
import { formatDiskBoolean, formatDiskExpiry, formatDiskZone } from '../../common/disk-format';
// import { useAccountStore } from '@/store';

import { computed, h, withDirectives, inject, watchEffect } from 'vue';
import { useRoute, useRouter } from 'vue-router';
import { InfoBox, bkTooltips } from 'bkui-vue';
import { useI18n } from 'vue-i18n';
import { useResourceStore } from '@/store/resource';
import { useResourceDetail } from '../../hooks/use-detail';
import useMountedDrive from '../../hooks/use-choose-host-drive';
import useUninstallDrive from '../../hooks/use-uninstall-drive';
import { useRegionsStore } from '@/store/useRegionsStore';
import { useBusinessMapStore } from '@/store/useBusinessMap';
import useBreadcrumb from '@/hooks/use-breadcrumb';
import { timeFormatter } from '@/common/util';
import {
  MENU_BUSINESS_HOST_DETAILS,
  MENU_BUSINESS_RECYCLEBIN,
  MENU_RESOURCE_ACCOUNT_DETAIL,
  MENU_RESOURCE_DETAIL,
  MENU_RESOURCE_RECYCLEBIN,
} from '@/constants/menu-symbol';
import routerAction from '@/router/utils/action';
import { Senarios, useWhereAmI } from '@/hooks/useWhereAmI';
import { FieldList } from '../../common/info-list/types';
import { useResourceDetailRoute } from '../../hooks/use-resource-detail-route';

const { getRegionName } = useRegionsStore();
const { getNameFromBusinessMap } = useBusinessMapStore();
const isResourcePage: any = inject('isResourcePage');
const { setTitle } = useBreadcrumb();

const hostTabs = [
  {
    name: '基本信息',
    value: 'detail',
  },
];

const { detailId } = useResourceDetailRoute();
const { loading, detail, getDetail } = useResourceDetail('disks', detailId.value);
const isAttached = computed(() => {
  const { vendor, instance_id, extension, status } = detail.value;
  return Boolean(
    instance_id || (vendor === 'tcloud' && (extension?.attached || extension?.instance_id || status === 'ATTACHED')),
  );
});

const vendorFields = computed<FieldList>(() => {
  const { vendor, extension, is_system_disk } = detail.value;
  if (vendor !== 'tcloud' && vendor !== 'huawei') return [];

  const fields: FieldList = [{ name: '硬盘用途', value: is_system_disk ? '系统盘' : '数据盘' }];
  const isTCloud = vendor === 'tcloud';
  if (isTCloud) {
    fields.unshift({ name: '是否随实例销毁', value: formatDiskBoolean(extension?.delete_with_instance) });
    fields.push({ name: '到期欠费保护', value: formatDiskBoolean(extension?.backup_disk) });
  }

  const chargeType = isTCloud ? extension?.disk_charge_type : extension?.charge_type;
  const expireTime = isTCloud ? extension?.deadline_time : extension?.expire_time;
  const chargeLabels: Record<string, string> = isTCloud
    ? { PREPAID: '包年/包月', POSTPAID_BY_HOUR: '按量计费' }
    : { prePaid: '包年/包月', postPaid: '按量计费' };
  fields.push(
    { name: '计费模式', value: chargeLabels[chargeType] },
    { name: '到期时间', value: formatDiskExpiry(expireTime) },
  );
  return fields;
});

const settingFields = computed<FieldList>(() => [
  {
    name: 'ID',
    prop: 'id',
  },
  {
    name: '资源ID',
    prop: 'cloud_id',
    render(cell = '') {
      const index = cell.lastIndexOf('/') <= 0 ? 0 : cell.lastIndexOf('/') + 1;
      const value = cell.slice(index);
      return withDirectives(h('span', [value || '--']), [[bkTooltips, cell]]);
    },
    copyContent: (cell) => cell,
  },
  {
    name: '资源名称',
    prop: 'name',
  },
  {
    name: '账号',
    prop: 'account_id',
    txtBtn(accountId: string) {
      routerAction.redirect({ name: MENU_RESOURCE_ACCOUNT_DETAIL, params: { accountId } }, { history: true });
    },
  },
  {
    name: '业务',
    prop: 'bk_biz_id',
    render: (val: number) => (val === -1 ? '未分配' : `${getNameFromBusinessMap(val)} (${val})`),
  },
  {
    name: '状态',
    prop: 'status',
  },
  {
    name: '云厂商',
    prop: 'vendor',
    render(cell: keyof typeof CloudType) {
      return CloudType[cell] || '--';
    },
  },
  {
    name: '地域',
    prop: 'region',
    render(cell: string) {
      return getRegionName(detail.value.vendor, cell);
    },
  },
  {
    name: '可用区',
    value: formatDiskZone(detail.value),
  },
  {
    name: '硬盘分类',
    prop: 'is_system_disk',
    render(cell: boolean) {
      return cell ? '系统盘' : '数据盘';
    },
  },
  ...(detail.value.vendor === 'azure'
    ? [
        { name: '资源组', value: detail.value.extension?.resource_group_name },
        { name: '硬盘类型', value: detail.value.extension?.sku_name },
      ]
    : [{ name: '硬盘类型', prop: 'disk_type' }]),
  {
    name: '硬盘容量(GB)',
    prop: 'disk_size',
  },
  {
    name: '是否加密',
    value: formatDiskBoolean(detail.value.extension?.encrypted),
  },
  !detail.value.instance_id && detail.value.vendor === 'tcloud' && isAttached.value
    ? {
        name: '挂载主机',
        value: detail.value.extension?.instance_id
          ? `${detail.value.extension.instance_id}（待同步）`
          : '主机关联待同步',
      }
    : {
        name: '挂载主机',
        prop: 'instance_id',
        txtBtn(id: string) {
          const routeInfo: any = {};
          if (whereAmI.value === Senarios.business) {
            Object.assign(routeInfo, {
              name: MENU_BUSINESS_HOST_DETAILS,
              params: { bizId: route.params.bizId, id },
              query: { vendor: detail.value.vendor },
            });
          } else {
            // 挂载主机与硬盘厂商相同
            Object.assign(routeInfo, {
              name: MENU_RESOURCE_DETAIL,
              params: { resourceType: 'host', id },
              query: { accountId: route.query.accountId, vendor: detail.value.vendor },
            });
          }
          routerAction.redirect(routeInfo, { history: true });
        },
      },
  {
    name: '是否挂载',
    value: formatDiskBoolean(isAttached.value),
  },
  {
    name: '创建时间',
    prop: 'created_at',
    render: (cell: string) => timeFormatter(cell),
  },
  {
    name: '备注',
    type: 'textarea',
    prop: 'memo',
    // edit: true,
  },
  ...vendorFields.value,
]);
const resourceStore = useResourceStore();
const route = useRoute();
const { whereAmI } = useWhereAmI();
const router = useRouter();
// const accountStore = useAccountStore();

// const isResourcePage = computed(() => {   // 资源下没有业务ID
//   return !accountStore.bizs;
// });

const { t } = useI18n();

const { isShowMountedDrive, handleMountedDrive, MountedDrive } = useMountedDrive();

const { isShowUninstallDrive, handleUninstallDrive, UninstallDrive } = useUninstallDrive();

watchEffect(() => {
  if (detail.value?.id) {
    setTitle(`云硬盘：ID（${detail.value.id}）`);
  }
});

const handleShowDelete = () => {
  InfoBox({
    title: '请确认是否回收',
    subTitle: `将回收【${detail.value.cloud_id}${detail.value.name ? ` - ${detail.value.name}` : ''}】`,
    theme: 'danger',
    headerAlign: 'center',
    footerAlign: 'center',
    contentAlign: 'center',
    extCls: 'recycle-resource-infobox',
    onConfirm() {
      return resourceStore
        .recycled('disks', {
          infos: [{ id: detail.value.id }],
        })
        .then(() => {
          router.replace({
            name: isResourcePage.value ? MENU_RESOURCE_RECYCLEBIN : MENU_BUSINESS_RECYCLEBIN,
            params: route.params.bizId ? { bizId: route.params.bizId } : {},
            query: { type: 'disk' },
          });
        });
    },
  });
};

const bkTooltipsOptions = computed(() => {
  // 资源下，是否分配业务
  if (isResourcePage.value && detail.value?.bk_biz_id !== -1)
    return {
      content: '该硬盘仅可在业务下操作',
      disabled: detail.value.bk_biz_id === -1,
    };
  // 业务/资源下，是否已被回收
  if (detail.value?.recycle_status === 'recycling')
    return {
      content: '已回收的资源，不支持操作',
      disabled: detail.value.recycle_status !== 'recycling',
    };

  if (isAttached.value && !detail.value.instance_id) {
    return { content: '云侧已挂载，主机关联待同步，请稍后刷新', disabled: false };
  }
  return null;
});
const disabledOption = computed(() => loading.value || !detail.value.id || Boolean(bkTooltipsOptions.value));

// const disableOperation = computed(() => {
//   return !location.href.includes('business') && detail.value.bk_biz_id !== -1;
// });
// const disableToolTips = computed(() => {
//   return {
//     content: '已回收的资源，不支持操作',
//     disabled: !disableOperation.value && detail.recycle_status !== 'recycling',
//   };
// });
</script>

<template>
  <Teleport defer to="#breadcrumbExtra">
    <bk-button
      v-if="!detail.instance_id"
      v-bk-tooltips="bkTooltipsOptions || { disabled: true }"
      theme="primary"
      :disabled="disabledOption"
      @click="handleMountedDrive"
    >
      {{ t('挂载') }}
    </bk-button>
    <bk-button
      v-else
      theme="primary"
      v-bk-tooltips="
        bkTooltipsOptions ||
        (detail.is_system_disk
          ? {
              content: '该硬盘是系统盘，不允许卸载',
              disabled: !detail.is_system_disk,
            }
          : { disabled: true })
      "
      :disabled="disabledOption || detail.is_system_disk"
      @click="handleUninstallDrive(detail)"
    >
      {{ t('卸载') }}
    </bk-button>
    <bk-button
      v-bk-tooltips="
        bkTooltipsOptions || {
          content: '该硬盘已绑定主机，不可单独回收',
          disabled: !detail.instance_id,
        }
      "
      theme="primary"
      :disabled="!!detail.instance_id || disabledOption"
      @click="handleShowDelete"
    >
      {{ t('回收') }}
    </bk-button>
  </Teleport>

  <div class="detail-content-wrap">
    <detail-tab :tabs="hostTabs">
      <template #default>
        <bk-loading :loading="loading">
          <detail-info :fields="settingFields" :detail="detail" global-copyable />
        </bk-loading>
      </template>
    </detail-tab>
  </div>

  <mounted-drive v-if="detail.id" v-model:is-show="isShowMountedDrive" :detail="detail" @success-attach="getDetail" />

  <uninstall-drive v-model:is-show="isShowUninstallDrive" @success="getDetail" />
</template>

<style lang="scss" scoped>
.w100 {
  width: 100px;
}

.w60 {
  width: 60px;
}

.f-right {
  float: right;
}
</style>
