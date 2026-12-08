import { computed, defineComponent, ref, watch, PropType, onMounted } from 'vue';
// import components
import { SearchSelect, Table, Input, Button, Form } from 'bkui-vue';
import Empty from '@/components/empty';
import BatchUpdatePopConfirm from '@/components/batch-update-popconfirm';
// import hooks
import useColumns from '@/views/resource/resource-manage/hooks/use-columns';
// import stores
import { useLoadBalancerStore } from '@/store';
import { useRegionsStore } from '@/store/useRegionsStore';
// import utils
import bus from '@/common/bus';
import { getLocalFilterConditions } from '@/utils';
import './index.scss';
import { TargetGroupOperationScene } from '@/constants';
import useTimeoutPoll from '@/hooks/use-timeout-poll';
import { ValidateValuesFunc } from 'bkui-vue/lib/search-select/utils';
import { getRsRowKey, getSameHostPortFields, hasDuplicateHostPort } from './rs-utils';

const { FormItem } = Form;

export default defineComponent({
  name: 'RsConfigTable',
  props: {
    id: String,
    rsList: Array<any>,
    deletedRsList: Array<any>,
    accountId: String,
    vpcId: String,
    port: Number,
    noSearch: Boolean,
    noDisabled: Boolean, // 禁用所有disabled
    onlyShow: Boolean, // 只用于显示(基本信息页面使用)
    lbDetail: Object,
    loading: Boolean,
    getTargetGroupDetail: {
      type: Function as PropType<(...args: any) => any>,
    },
    validatePortFields: {
      type: Function as PropType<(fields?: string[], scrollOnError?: boolean) => void>,
    },
    maxHeight: {
      type: [Number, String] as PropType<number | string>,
      default: 420,
    },
  },
  emits: ['update:rsList', 'update:deletedRsList'],
  setup(props, { emit }) {
    // use stores
    const loadBalancerStore = useLoadBalancerStore();
    const regionsStore = useRegionsStore();
    const vpc_id = ref('');
    const tableRef = ref<any>(null);
    const scrolledNewRowKeys = new Set<string>();

    // rs配置表单项
    const { columns, settings } = useColumns('rsConfig');

    const isInitialState = computed(() => loadBalancerStore.updateCount !== 2);
    const isAdd = computed(() => loadBalancerStore.currentScene === TargetGroupOperationScene.ADD);
    const isAddRs = computed(() => loadBalancerStore.currentScene === TargetGroupOperationScene.ADD_RS);
    const isPortSingleUpdate = computed(
      () => loadBalancerStore.currentScene === TargetGroupOperationScene.SINGLE_UPDATE_PORT,
    );
    const isPortBatchUpdate = computed(
      () => loadBalancerStore.currentScene === TargetGroupOperationScene.BATCH_UPDATE_PORT,
    );
    const isWeightSingleUpdate = computed(
      () => loadBalancerStore.currentScene === TargetGroupOperationScene.SINGLE_UPDATE_WEIGHT,
    );
    const isWeightBatchUpdate = computed(
      () => loadBalancerStore.currentScene === TargetGroupOperationScene.BATCH_UPDATE_WEIGHT,
    );

    // 锁定场景下仅对当前可修改的行提示端口重复，避免在不可编辑的已有行上报错
    const shouldValidateDuplicatePort = (rowData: any) => {
      if (isAddRs.value) {
        return Boolean(rowData?.isNew);
      }
      if (isPortSingleUpdate.value) {
        return loadBalancerStore.targetGroupOperateLockState.singleUpdateRsId === getRsRowKey(rowData);
      }
      return true;
    };

    // 修改单条row的port/weight
    const handleUpdate = (v: number | string, key: TargetGroupOperationScene, rowData: any) => {
      const keyPath = TargetGroupOperationScene.SINGLE_UPDATE_PORT === key ? 'port' : 'weight';
      const rowKey = getRsRowKey(rowData);

      // 更新操作场景
      if (loadBalancerStore.updateCount === 1 && !loadBalancerStore.currentScene) {
        loadBalancerStore.setUpdateCount(2);
        loadBalancerStore.setCurrentScene(key);
        // 修改单个rs，记录rs的id，此时仍然支持批量修改操作（一旦执行批量修改操作，则场景切换为批量操作场景）
        loadBalancerStore.setTargetGroupOperateLockState({ singleUpdateRsId: rowKey });
      }

      const nextValue = v === '' || v === null || v === undefined ? '' : Number(v);
      const newRsList = props.rsList.map((item) => {
        if (getRsRowKey(item) === rowKey) {
          return { ...item, [keyPath]: nextValue };
        }
        return item;
      });

      emit('update:rsList', newRsList);

      if (keyPath === 'port') {
        const sameHostFields = getSameHostPortFields(newRsList, rowData);
        if (sameHostFields.length) {
          props.validatePortFields?.(sameHostFields);
        }
      }
    };

    // 修改所有row的port/weight
    const handleBatchUpdate = (v: number, key: TargetGroupOperationScene) => {
      const keyPath = TargetGroupOperationScene.BATCH_UPDATE_PORT === key ? 'port' : 'weight';
      const singleOperateScene = [
        TargetGroupOperationScene.SINGLE_UPDATE_PORT,
        TargetGroupOperationScene.SINGLE_UPDATE_WEIGHT,
      ];

      // 更新操作场景
      if (
        (loadBalancerStore.updateCount === 1 && !loadBalancerStore.currentScene) ||
        singleOperateScene.includes(loadBalancerStore.currentScene)
      ) {
        loadBalancerStore.setUpdateCount(2);
        loadBalancerStore.setCurrentScene(key);
        loadBalancerStore.setTargetGroupOperateLockState({ singleUpdateRsId: '' });
      }

      const newRsList = props.rsList.map((item) => {
        // 新增rs只支持批量修改新增的rs
        const shouldUpdate = loadBalancerStore.currentScene === TargetGroupOperationScene.ADD_RS ? item.isNew : true;
        if (shouldUpdate) {
          return { ...item, [keyPath]: Number(v) };
        }
        return item;
      });

      emit('update:rsList', newRsList);

      if (keyPath === 'port') {
        const allPortFields = newRsList.map((_, idx) => `rs_list.${idx}.port`);
        if (allPortFields.length) {
          props.validatePortFields?.(allPortFields);
        }
      }
    };

    // delete-handler
    const handleDeleteRs = (data: any) => {
      const { isNew } = data;
      const targetRowKey = getRsRowKey(data);
      // 如果待移除的rs不是新增的, 而是目标组已经绑定的, 则记录操作场景, 并记录待删除的rs
      if (!isNew) {
        loadBalancerStore.setCurrentScene(TargetGroupOperationScene.BATCH_DELETE_RS);
        loadBalancerStore.setUpdateCount(2);
        emit('update:deletedRsList', [...props.deletedRsList, data]);
      }
      const nextRsList = props.rsList.filter((item) => getRsRowKey(item) !== targetRowKey);
      emit('update:rsList', nextRsList);

      const remainingSameHostFields = getSameHostPortFields(nextRsList, data);
      if (remainingSameHostFields.length) {
        props.validatePortFields?.(remainingSameHostFields);
      }
    };
    const handleValidate: ValidateValuesFunc = async (item, values) => {
      if (!item) return '请选择条件';
      if (item.id === 'port') {
        const port = parseInt(values[0].id, 10);
        return port >= 1 && port <= 65535 ? true : '端口范围为1-65535';
      }
      return true;
    };

    const rsTableColumns = [
      ...columns,
      {
        label: () => {
          if (props.onlyShow) return '端口';
          return (
            <>
              <span
                class='edit-port'
                v-bk-tooltips={{
                  content: `1.单个端口，直接输入RS端口即可 \n 2.端口段，输入RS的开始端口，结束端口无需输入`,
                }}>
                端口
              </span>
              <BatchUpdatePopConfirm
                disabledTip='目标组基本信息修改，添加，RS权重批量修改，RS端口批量修改，RS批量移除等操作暂不支持同时执行'
                title='端口'
                min={1}
                max={65535}
                onUpdateValue={(v) => handleBatchUpdate(v, TargetGroupOperationScene.BATCH_UPDATE_PORT)}
                // 可操作场景：新增目标组、编辑初始态、批量修改端口、修改单个端口、新增RS(仅新增项)
                disabled={
                  !(
                    props.noDisabled ||
                    isAdd.value ||
                    isInitialState.value ||
                    isPortBatchUpdate.value ||
                    isPortSingleUpdate.value ||
                    isAddRs.value
                  )
                }
              />
            </>
          );
        },
        field: 'port',
        isDefaultShow: true,
        minWidth: 120,
        fixed: 'right',
        render: ({ cell, data, index }: { cell: number; data: any; index: number }) => {
          const port = loadBalancerStore.listenerDetailWithTargetGroup?.end_port
            ? `${cell}-${
                cell +
                loadBalancerStore.listenerDetailWithTargetGroup?.end_port -
                loadBalancerStore.listenerDetailWithTargetGroup?.port
              }`
            : cell;

          if (props.onlyShow) return port;
          const rowKey = getRsRowKey(data);
          const realIndex = props.rsList.findIndex((item) => getRsRowKey(item) === rowKey);
          const propertyIndex = realIndex === -1 ? index : realIndex;
          return (
            <FormItem
              key={rowKey}
              property={`rs_list.${propertyIndex}.port`}
              errorDisplayType='tooltips'
              required
              onVnodeMounted={(vnode: any) => {
                if (data?.isNew && !scrolledNewRowKeys.has(rowKey)) {
                  scrolledNewRowKeys.add(rowKey);
                  const rowEl = (vnode?.el as HTMLElement | undefined)?.closest<HTMLElement>('tr');
                  rowEl?.scrollIntoView({ behavior: 'smooth', block: 'nearest', inline: 'nearest' });
                }
                if (shouldValidateDuplicatePort(data) && hasDuplicateHostPort(props.rsList, data)) {
                  props.validatePortFields?.(getSameHostPortFields(props.rsList, data), true);
                }
              }}
              onVnodeUpdated={(vnode: any, prevVnode: any) => {
                if (vnode.props?.property !== prevVnode.props?.property && vnode.component?.proxy?.isError) {
                  props.validatePortFields?.([`rs_list.${propertyIndex}.port`]);
                }
              }}
              rules={[
                {
                  validator: (v: number | string) => {
                    const num = Number(v);
                    return v !== '' && Number.isInteger(num) && num >= 1 && num <= 65535;
                  },
                  message: '端口范围为1-65535',
                  trigger: 'change',
                },
                {
                  validator: (v: number | string) =>
                    !shouldValidateDuplicatePort(data) || !hasDuplicateHostPort(props.rsList, data, v),
                  message: '同一主机端口不可重复',
                  trigger: 'change',
                },
              ]}>
              <Input
                type='number'
                modelValue={cell}
                onChange={(v: number | string) => handleUpdate(v, TargetGroupOperationScene.SINGLE_UPDATE_PORT, data)}
                // 可操作场景：新增目标组、编辑初始态、修改单个端口（一次只能修改一个RS）、新增RS(仅新增项)
                disabled={
                  !(
                    props.noDisabled ||
                    isAdd.value ||
                    isInitialState.value ||
                    (isPortSingleUpdate.value &&
                      loadBalancerStore.targetGroupOperateLockState.singleUpdateRsId === rowKey) ||
                    (isAddRs.value && data.isNew)
                  )
                }
              />
            </FormItem>
          );
        },
      },
      {
        label: () => {
          if (props.onlyShow) return '权重';
          return (
            <>
              <span>权重</span>
              <BatchUpdatePopConfirm
                title='权重'
                disabledTip='目标组基本信息修改，添加，RS权重批量修改，RS端口批量修改，RS批量移除等操作暂不支持同时执行'
                min={0}
                max={100}
                onUpdateValue={(v) => handleBatchUpdate(v, TargetGroupOperationScene.BATCH_UPDATE_WEIGHT)}
                // 可操作场景：新增目标组、编辑初始态、批量修改权重、修改单个权重、新增RS(仅新增项)
                disabled={
                  !(
                    props.noDisabled ||
                    isAddRs.value ||
                    isInitialState.value ||
                    isWeightBatchUpdate.value ||
                    isWeightSingleUpdate.value ||
                    isAddRs.value
                  )
                }
              />
            </>
          );
        },
        field: 'weight',
        isDefaultShow: true,
        minWidth: 120,
        fixed: 'right',
        render: ({ cell, data, index }: { cell: number; data: any; index: number }) => {
          if (props.onlyShow) return cell;
          const rowKey = getRsRowKey(data);
          const realIndex = props.rsList.findIndex((item) => getRsRowKey(item) === rowKey);
          const propertyIndex = realIndex === -1 ? index : realIndex;
          return (
            <FormItem
              property={`rs_list.${propertyIndex}.weight`}
              errorDisplayType='tooltips'
              required
              rules={[
                {
                  validator: (v: number | string) => {
                    const num = Number(v);
                    return v !== '' && Number.isInteger(num) && num >= 0 && num <= 100;
                  },
                  message: '权重范围为0-100',
                  trigger: 'change',
                },
              ]}>
              <Input
                modelValue={cell}
                onChange={(v: number | string) => handleUpdate(v, TargetGroupOperationScene.SINGLE_UPDATE_WEIGHT, data)}
                // 可用：新增目标组、编辑初始态、修改单个权重（一次只能修改一个RS）、新增RS(仅新增项)
                disabled={
                  !(
                    props.noDisabled ||
                    isAdd.value ||
                    isInitialState.value ||
                    (isWeightSingleUpdate.value &&
                      loadBalancerStore.targetGroupOperateLockState.singleUpdateRsId === rowKey) ||
                    (isAddRs.value && data.isNew)
                  )
                }
                type='number'
                class='no-number-control'
              />
            </FormItem>
          );
        },
      },
    ];
    // 如果组件仅用于显示, 则不需要操作列
    if (!props.onlyShow)
      rsTableColumns.push({
        label: '',
        width: 80,
        fixed: 'right',
        render: ({ data }: any) => (
          <Button text onClick={() => handleDeleteRs(data)}>
            <i class='hcm-icon bkhcm-icon-minus-circle-shape'></i>
          </Button>
        ),
      });
    // 补充 port 和 weight 的 settings 配置
    settings.value.checked.push('port', 'weight');
    settings.value.fields.push({ label: '端口', field: 'port' }, { label: '权重', field: 'weight' });

    // click-handler - 添加rs
    const handleAddRs = () => {
      // eslint-disable-next-line no-nested-ternary
      const vpcIds = Array.isArray(vpc_id.value) ? vpc_id.value : vpc_id.value ? [vpc_id.value] : [];

      bus.$emit('showAddRsDialog', {
        accountId: props.accountId,
        vpcIds,
        port: props.port,
        rsList: props.rsList,
        isCorsV2: props.lbDetail?.extension?.snat_pro,
      });
    };

    watch(
      () => props.vpcId,
      (val) => {
        vpc_id.value = val;
      },
      {
        immediate: true,
        deep: true,
      },
    );

    onMounted(() => {
      if (props.onlyShow && props.getTargetGroupDetail) {
        refresh.resume();
      }
    });

    const refresh = useTimeoutPoll(
      () => {
        if (!props.id) return;
        props.getTargetGroupDetail?.(props.id);
      },
      30000,
      { max: 60 },
    );

    const searchData = computed(() => {
      const tmpArr = [
        { id: 'private_ip_address', name: '内网IP' },
        { id: 'public_ip_address', name: '公网IP' },
        { id: 'inst_name', name: '名称' },
        {
          id: 'inst_type',
          name: '资源类型',
          children: ['ENI', 'CVM'].map((type) => ({ id: type, name: type })),
        },
        { id: 'cloud_vpc_ids', name: '所属VPC' },
        { id: 'port', name: '端口' },
        { id: 'weight', name: '权重' },
      ];
      if (!props.onlyShow)
        tmpArr.splice(
          0,
          2,
          { id: 'private_ipv4_addresses', name: '内网IP' },
          { id: 'public_ipv4_addresses', name: '公网IP' },
        );
      return tmpArr;
    });
    const searchValue = ref();

    const resetTableScrollTop = () => {
      const rootEl = tableRef.value?.getRoot?.() as HTMLElement | null;
      rootEl?.querySelector<HTMLElement>('.bk-table-body')?.scrollTo(0, 0);
    };
    watch([searchValue, () => props.id], resetTableScrollTop, { deep: true });

    // 监听 searchValue 的变化，根据过滤条件过滤得到 实际用于渲染的数据
    const renderTableData = computed(() => {
      const filterConditions = getLocalFilterConditions(searchValue.value, (rule) => {
        switch (rule.id) {
          case 'region':
            return regionsStore.getRegionNameEN(rule.values[0].id);
          default:
            return rule.values[0].id;
        }
      });

      return props.rsList?.filter((item) =>
        Object.keys(filterConditions).every((key) => {
          switch (key) {
            case 'private_ip_address':
            case 'private_ipv4_addresses':
            case 'public_ip_address':
            case 'public_ipv4_addresses':
            case 'cloud_vpc_ids':
              return filterConditions[key].includes(item[key][0]);
            case 'port':
            case 'weight':
              return filterConditions[key].includes(`${item[key]}`);
            default:
              return filterConditions[key].includes(item[key]);
          }
        }),
      );
    });

    return () => (
      <div class='rs-config-table'>
        <div class={`rs-config-operation-wrap${props.onlyShow ? ' jc-right' : ''}`}>
          {props.onlyShow ? null : (
            <Button
              class='left-wrap'
              text
              theme='primary'
              onClick={handleAddRs}
              v-bk-tooltips={{
                content: '目标组基本信息，RS变更，RS权重修改，RS端口修改不支持同时变更',
                disabled: isInitialState.value || isAddRs.value,
              }}
              disabled={!isInitialState.value && !isAddRs.value}>
              <i class='hcm-icon bkhcm-icon-plus-circle-shape'></i>
              <span>添加 RS</span>
            </Button>
          )}
          {props.noSearch ? null : (
            <div class='search-wrap'>
              <SearchSelect
                class='table-search-select'
                v-model={searchValue.value}
                data={searchData.value}
                validateValues={handleValidate}
              />
            </div>
          )}
        </div>
        <Table
          ref={tableRef}
          v-bkloading={{ loading: props.loading }}
          data={renderTableData.value}
          // bkui-vue Table.getRowId 会用 rowKey 返回值作为属性名去取 row[key]，传属性值会退化为随机 UUID 导致行反复卸载重建
          rowKey={(item: any) => (item?._rowKey ? '_rowKey' : 'id')}
          // 使用原生滚动，避免 bk-scrollbar(overflow:hidden) 导致 ResizeObserver 强行 scrollTo(0,0) 回顶及阻断 scrollIntoView
          scrollbar={false}
          columns={rsTableColumns}
          settings={settings.value}
          showOverflowTooltip
          minHeight={200}
          maxHeight={props.maxHeight}>
          {{
            empty: () => {
              if (props.loading) return null;
              return <Empty text='暂未添加实例' />;
            },
          }}
        </Table>
      </div>
    );
  },
});
