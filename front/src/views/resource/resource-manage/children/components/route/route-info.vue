<script lang="ts" setup>
import type { RouteTable, VendorResource } from '@/typings/resource-detail';
import { extensionPath } from '@/views/resource/resource-manage/common/info/extension-path';
import { ref, watch } from 'vue';
import DetailInfo from '../../../common/info/detail-info';
import { useResourceStore } from '@/store/resource';
import { useRoute } from 'vue-router';
import { useRegionsStore } from '@/store/useRegionsStore';
import { timeFormatter } from '@/common/util';
import { FieldList } from '../../../common/info-list/types';
import routerAction from '@/router/utils/action';
import { Senarios, useWhereAmI } from '@/hooks/useWhereAmI';
import { MENU_BUSINESS_VPC_DETAILS, MENU_RESOURCE_ACCOUNT_DETAIL, MENU_RESOURCE_DETAIL } from '@/constants/menu-symbol';

const props = defineProps<{ detail: RouteTable }>();

const azureField = extensionPath<VendorResource<RouteTable, 'azure'>>();

const resourceStore = useResourceStore();
const route = useRoute();
const { whereAmI } = useWhereAmI();

const { getRegionName } = useRegionsStore();

// 基本信息字段配置
const fileds = ref<FieldList>([
  {
    name: '路由表名称',
    prop: 'name',
  },
  {
    name: '路由表ID',
    prop: 'id',
  },
  {
    name: '云资源ID',
    prop: 'cloud_id',
  },
  {
    name: '账号',
    prop: 'account_id',
    txtBtn(accountId: string) {
      routerAction.redirect({ name: MENU_RESOURCE_ACCOUNT_DETAIL, params: { accountId } }, { history: true });
    },
  },
]);
// 路由列表字段配置
const columns = ref<any[]>([]);
// 路由列表数据
const datas = ref([]);
// 加载状态
const isLoading = ref(false);
// 分页状态
const pagination = ref({
  current: 1,
  limit: 10,
  count: 0,
});

const handleGetData = () => {
  if (props.detail.id) {
    isLoading.value = true;
    const filter = {
      op: 'and',
      rules: [
        {
          field: 'route_table_id',
          op: 'eq',
          value: props.detail.id,
        },
      ],
    };
    Promise.all([
      resourceStore.getRouteList(props.detail.vendor, props.detail.id, {
        filter,
        page: {
          count: false,
          start: (pagination.value.current - 1) * pagination.value.limit,
          limit: pagination.value.limit,
        },
      }),
      resourceStore.getRouteList(props.detail.vendor, props.detail.id, {
        filter,
        page: {
          count: true,
        },
      }),
    ])
      .then(([listResult, countResult]) => {
        datas.value = listResult?.data?.details || [];
        pagination.value.count = countResult?.data?.count || 0;
      })
      .finally(() => {
        isLoading.value = false;
      });
  }
};

const vpcField = {
  name: '所属网络',
  prop: 'vpc_id',
  txtBtn(id: string) {
    const routeInfo: any = {};
    if (whereAmI.value === Senarios.business) {
      Object.assign(routeInfo, {
        name: MENU_BUSINESS_VPC_DETAILS,
        params: { bizId: route.params.bizId, id },
        query: { vendor: props.detail.vendor },
      });
    } else {
      Object.assign(routeInfo, {
        name: MENU_RESOURCE_DETAIL,
        params: { resourceType: 'vpc', id },
        query: { accountId: route.query.accountId, vendor: props.detail.vendor },
      });
    }
    routerAction.redirect(routeInfo, { history: true });
  },
};

watch(
  () => props.detail,
  () => {
    switch (props.detail.vendor) {
      case 'tcloud':
        fileds.value.push(
          ...[
            vpcField,
            {
              name: '地域',
              prop: 'region',
              render: () => getRegionName(props.detail.vendor, props.detail.region),
            },
            {
              name: '路由表类型',
              value: '默认路由表',
            },
            {
              name: '备注',
              prop: 'memo',
            },
            {
              name: '创建时间',
              prop: 'created_at',
              render: () => timeFormatter(props.detail.created_at),
            },
          ],
        );
        columns.value.push(
          ...[
            {
              label: '目的地址',
              field: 'destination_cidr_block',
            },
            {
              label: '下一跳类型',
              field: 'gateway_type',
            },
            {
              label: '下一跳地址',
              field: 'cloud_gateway_id',
            },
            {
              label: '状态',
              field: 'enabled',
              render({ cell }: { cell: string }) {
                return cell ? '启用' : '禁用';
              },
            },
            {
              label: '备注',
              field: 'memo',
              render({ cell }: { cell: string }) {
                return cell || '--';
              },
            },
          ],
        );
        break;
      case 'azure':
        fileds.value.push(
          ...[
            {
              name: '资源组',
              prop: azureField('extension.resource_group_name'),
            },
            {
              name: '地域ID',
              prop: 'region',
              render: () => getRegionName(props.detail.vendor, props.detail.region),
            },
            {
              name: '备注',
              prop: 'memo',
            },
            {
              name: '创建时间',
              prop: 'created_at',
              render: () => timeFormatter(props.detail.created_at),
            },
          ],
        );
        columns.value.push(
          ...[
            {
              label: '名称',
              field: 'name',
            },
            {
              label: '目的地址',
              field: 'address_prefix',
            },
            {
              label: '下一跳类型',
              field: 'next_hop_type',
            },
            {
              label: '下一跳地址',
              field: 'next_hop_ip_address',
            },
          ],
        );
        break;
      case 'aws':
        fileds.value.push(
          ...[
            vpcField,
            {
              name: '地域ID',
              prop: 'region',
              render: () => getRegionName(props.detail.vendor, props.detail.region),
            },
            {
              name: '路由表类型',
              value: '主路由表',
            },
            {
              name: '备注',
              prop: 'memo',
            },
            {
              name: '创建时间',
              prop: 'created_at',
              render: () => timeFormatter(props.detail.created_at),
            },
          ],
        );
        columns.value.push(
          ...[
            {
              label: '目的地址',
              field: 'destination_cidr_block',
            },
            {
              label: '下一跳地址',
              field: 'cloud_carrier_gateway_id',
            },
            {
              label: '状态',
              field: 'state',
              render({ cell }: { cell: string }) {
                return cell === 'active' ? '可用' : '路由的目标不可用';
              },
            },
            {
              label: '已传播',
              field: 'propagated',
              render({ cell }: { cell: string }) {
                return cell ? '是' : '否';
              },
            },
            {
              label: '备注',
              field: 'memo',
            },
          ],
        );
        break;
      case 'gcp':
        fileds.value.push(
          ...[
            vpcField,
            {
              name: '创建时间',
              prop: 'created_at',
              render: () => timeFormatter(props.detail.created_at),
            },
          ],
        );
        columns.value.push(
          ...[
            {
              label: '名称',
              field: 'name',
            },
            {
              label: '目的地址',
              field: 'dest_range',
            },
            {
              label: '下一跳地址',
              field: 'next_hop_gateway',
            },
            {
              label: '优先级',
              field: 'priority',
            },
            {
              label: '实例标记',
              field: 'tags',
            },
            {
              label: '备注',
              field: 'memo',
            },
          ],
        );
        break;
      case 'huawei':
        fileds.value.push(
          ...[
            vpcField,
            {
              name: '地域ID',
              prop: 'region',
              render: () => getRegionName(props.detail.vendor, props.detail.region),
            },
            {
              name: '路由表类型',
              value: '默认路由表',
            },
            {
              name: '备注',
              prop: 'memo',
            },
            {
              name: '创建时间',
              prop: 'created_at',
              render: () => timeFormatter(props.detail.created_at),
            },
          ],
        );
        columns.value.push(
          ...[
            {
              label: '目的地址',
              field: 'destination',
            },
            {
              label: '下一跳类型',
              field: '',
            },
            {
              label: '下一跳地址',
              field: 'nexthop',
            },
            {
              label: '类型',
              field: 'type',
            },
            {
              label: '备注',
              field: 'memo',
            },
          ],
        );
        break;
    }
    // bk-table 对 columns prop 的 watch 仅监听引用变化，原地 push 不触发更新，需整体重新赋值
    columns.value = [...columns.value];
    handleGetData();
  },
  {
    // deep: true,
    immediate: true,
  },
);

// 页码变化发生的事件
const handlePageChange = (current: number) => {
  pagination.value.current = current;
  handleGetData();
};

// 条数变化发生的事件
const handlePageSizeChange = (limit: number) => {
  pagination.value.limit = limit;
  handleGetData();
};
</script>

<template>
  <bk-loading :loading="isLoading">
    <detail-info :fields="fileds" :detail="detail" global-copyable></detail-info>
    <bk-table
      class="mt20"
      row-hover="auto"
      remote-pagination
      :pagination="pagination"
      :columns="columns"
      :data="datas"
      show-overflow-tooltip
      @page-limit-change="handlePageSizeChange"
      @page-value-change="handlePageChange"
    />
  </bk-loading>
</template>
