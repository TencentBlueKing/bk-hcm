import { VendorEnum } from '@/common/constant';
import { useSingleList } from '@/hooks/useSingleList';
import type { IRootAccountDetail } from '@/store/useBillStore';
import { QueryRuleOPEnum } from '@/typings';
import { Select } from 'bkui-vue';
import { PropType, computed, defineComponent, ref, watch } from 'vue';

export default defineComponent({
  props: {
    modelValue: String as PropType<string>,
    vendor: [String, Array] as PropType<VendorEnum | VendorEnum[]>,
    multiple: {
      type: Boolean,
      default: true,
    },
    autoSelect: Boolean,
    disabled: Boolean,
    withValidate: { type: Boolean, default: true },
  },
  emits: ['update:modelValue', 'accountChange'],
  setup(props, { emit }) {
    const selectedValue = ref(props.modelValue);
    const isMulVendor = computed(() => Array.isArray(props.vendor));

    const { dataList, isDataLoad, handleScrollEnd, handleRefresh } = useSingleList<IRootAccountDetail>({
      url: '/api/v1/account/root_accounts/list',
      rules: () => {
        if (!props.vendor.length) return [];
        return [
          { field: 'vendor', op: isMulVendor.value ? QueryRuleOPEnum.IN : QueryRuleOPEnum.EQ, value: props.vendor },
        ];
      },
      immediate: true,
    });

    watch(
      () => props.modelValue,
      (val) => (selectedValue.value = val),
      { deep: true },
    );

    watch(
      selectedValue,
      (val) => {
        emit('update:modelValue', val);
        if (!props.multiple) {
          emit(
            'accountChange',
            dataList.value.find((account) => account.id === val),
          );
        }
      },
      { deep: true },
    );

    watch(
      () => props.vendor,
      () => {
        handleRefresh();
      },
      { deep: true },
    );

    return () => (
      <Select
        disabled={props.disabled}
        withValidate={props.withValidate}
        v-model={selectedValue.value}
        multiple={props.multiple}
        multipleMode={props.multiple ? 'tag' : ''}
        collapseTags
        clearable
        filterable
        onScroll-end={handleScrollEnd}
        loading={isDataLoad.value}
        scrollLoading={isDataLoad.value}>
        {dataList.value.map(({ id, name }) => (
          <Select.Option key={id} id={id} name={name} />
        ))}
      </Select>
    );
  },
});
