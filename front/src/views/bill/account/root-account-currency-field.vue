<script setup lang="ts">
import type { IFormItemRule } from 'bkui-vue/lib/form';
import { CURRENCY_MAP, ROOT_ACCOUNT_CURRENCIES, type RootAccountCurrency } from '@/constants/bill';

const currency = defineModel<RootAccountCurrency>();
const options = ROOT_ACCOUNT_CURRENCIES.map((id) => ({ id, name: CURRENCY_MAP[id] }));
const rules: IFormItemRule[] = [
  { required: true, message: '币种为必填项', trigger: 'change' },
  {
    validator: (value: RootAccountCurrency) => ROOT_ACCOUNT_CURRENCIES.includes(value),
    message: '币种取值非法',
    trigger: 'blur',
  },
];
</script>

<template>
  <bk-form-item label="币种" property="currency" required :rules="rules">
    <bk-select
      v-model="currency"
      :list="options"
      id-key="id"
      display-key="name"
      placeholder="请选择币种"
      :clearable="false"
    />
  </bk-form-item>
</template>
