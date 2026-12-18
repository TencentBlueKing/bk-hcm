import { defineComponent, nextTick, onMounted, onUnmounted, reactive, ref, watch } from 'vue';
// import components
import { Form, Message, Tag } from 'bkui-vue';
import CommonSideslider from '@/components/common-sideslider';
import RsConfigTable from '../../components/RsConfigTable';
import { scrollToFirstFormError } from '../../components/RsConfigTable/rs-utils';
// import stores
import { useBusinessStore } from '@/store';
// import utils
import bus from '@/common/bus';
import './index.scss';

export default defineComponent({
  name: 'BatchAddRsSideslider',
  setup() {
    // use stores
    const businessStore = useBusinessStore();

    const isShow = ref(false);
    const isSubmitDisabled = ref(false);
    const formRef = ref();
    const account_id = ref(''); // 当前选中目标组同属的账号id
    const vpc_id = ref(''); // 当前选中目标组同属的vpc_id
    const selectedTargetGroups = ref([]); // 当前选中目标组的信息
    const lbDetail = ref<any>(null); // 当前选中目标组关联的负载均衡信息

    const getDefaultFormData = () => ({
      rs_list: [] as any[],
    });
    const clearFormData = () => {
      Object.assign(formData, getDefaultFormData());
    };
    const formData = reactive(getDefaultFormData());

    const validatePortFields = (fields?: string[], scrollOnError?: boolean) => {
      nextTick(() => {
        formRef.value?.validate(fields).catch(() => {
          if (scrollOnError) {
            nextTick(() => scrollToFirstFormError(formRef.value));
          }
        });
      });
    };

    const handleShow = ({
      accountId,
      vpcId,
      selectedRsList,
    }: {
      accountId: string;
      vpcId: string;
      selectedRsList: any[];
    }) => {
      isShow.value = true;
      // 更新account_id
      account_id.value = accountId;
      // 更新vpc_id
      vpc_id.value = vpcId;
      // 允许同一主机作为不同端口多次添加，不做主机级去重
      formData.rs_list = [...formData.rs_list, ...selectedRsList];
    };

    // 处理参数
    const resolveFormData = () => {
      const isCorsV2 = Boolean(lbDetail.value?.extension?.snat_pro);
      return {
        account_id: account_id.value,
        target_groups: selectedTargetGroups.value.map((item) => ({
          target_group_id: item.id,
          targets: formData.rs_list.map(({ cloud_id, port, weight, private_ipv4_addresses }) => ({
            inst_type: isCorsV2 ? 'ENI' : 'CVM',
            ip: private_ipv4_addresses?.[0],
            cloud_inst_id: isCorsV2 ? undefined : cloud_id,
            port: Number(port),
            weight,
          })),
        })),
      };
    };
    // submit-handler
    const handleSubmit = async () => {
      try {
        await formRef.value?.validate();
      } catch {
        nextTick(() => scrollToFirstFormError(formRef.value));
        return;
      }
      try {
        isSubmitDisabled.value = true;
        await businessStore.batchAddTargets(resolveFormData());
        Message({ theme: 'success', message: `批量添加rs成功` });
        isShow.value = false;
      } finally {
        isSubmitDisabled.value = false;
      }
    };

    watch(isShow, (val) => {
      if (!val) clearFormData();
    });

    onMounted(() => {
      bus.$on('showBatchAddRsSideslider', handleShow);
      bus.$on('setTargetGroups', (list: any[], lbInfo?: any) => {
        selectedTargetGroups.value = list;
        lbDetail.value = lbInfo || null;
      });
    });

    onUnmounted(() => {
      bus.$off('showBatchAddRsSideslider');
      bus.$off('setTargetGroups');
    });

    return () => (
      <CommonSideslider
        title='批量添加 RS'
        width={960}
        renderType='if'
        v-model:isShow={isShow.value}
        onHandleSubmit={handleSubmit}
        isSubmitLoading={isSubmitDisabled.value}>
        <div class='rs-sideslider-content'>
          <div class='selected-target-groups'>
            <span class='label'>已选择目标组</span>
            <div class='tags'>
              {selectedTargetGroups.value.map(({ id, name }) => (
                <Tag key={id}>{name}</Tag>
              ))}
            </div>
          </div>
          <Form ref={formRef} formType='vertical' model={formData}>
            <RsConfigTable
              v-model:rsList={formData.rs_list}
              accountId={account_id.value}
              vpcId={vpc_id.value}
              lbDetail={lbDetail.value}
              noDisabled={true}
              maxHeight='calc(100vh - 280px)'
              validatePortFields={validatePortFields}
            />
          </Form>
        </div>
      </CommonSideslider>
    );
  },
});
