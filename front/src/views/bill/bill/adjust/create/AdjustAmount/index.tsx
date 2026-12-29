import { PropType, computed, defineComponent } from 'vue';
import './index.scss';
import { CURRENCY_SYMBOL_MAP } from '@/constants/bill';
import { formatBillCost } from '@/utils';

export default defineComponent({
  props: {
    adjustData: Object as PropType<{
      increaseSum: number;
      decreaseSum: number;
    }>,
    currency: String,
  },
  setup(props) {
    const moneySign = computed(() => CURRENCY_SYMBOL_MAP[props.currency] ?? '');
    return () => (
      <div class={'amount-wrapper'}>
        <span class={'item'}>
          增加：
          <span class={'money'}>{`${moneySign.value} ${formatBillCost(`${props.adjustData.increaseSum}`)}`}</span>
        </span>
        <span class={'item'}>
          减少：
          <span class={'money'}>{`${moneySign.value} ${formatBillCost(`${props.adjustData.decreaseSum}`)}`}</span>
        </span>
      </div>
    );
  },
});
