/*
 * TencentBlueKing is pleased to support the open source community by making
 * 蓝鲸智云 - 混合云管理平台 (BlueKing - Hybrid Cloud Management System) available.
 * Copyright (C) 2022 THL A29 Limited,
 * a Tencent company. All rights reserved.
 * Licensed under the MIT License (the "License");
 * you may not use this file except in compliance with the License.
 * You may obtain a copy of the License at http://opensource.org/licenses/MIT
 * Unless required by applicable law or agreed to in writing,
 * software distributed under the License is distributed on
 * an "AS IS" BASIS, WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND,
 * either express or implied. See the License for the
 * specific language governing permissions and limitations under the License.
 *
 * We undertake not to change the open source license (MIT license) applicable
 *
 * to the current version of the project delivered to anyone in the future.
 */

package dailysummary

import (
	"testing"

	"hcm/pkg/criteria/enumor"

	"github.com/stretchr/testify/assert"
)

func TestCheckBillItemCurrency(t *testing.T) {
	// 币种一致通过
	assert.NoError(t, checkBillItemCurrency("root-1", enumor.CurrencyCNY, enumor.CurrencyCNY, 5))
	assert.NoError(t, checkBillItemCurrency("root-1", enumor.CurrencyUSD, enumor.CurrencyUSD, 5))

	// 明细币种为空时通过（以一级账号币种为准）
	assert.NoError(t, checkBillItemCurrency("root-1", enumor.CurrencyCNY, "", 5))

	// RMB = CNY 别名等价，不误报
	assert.NoError(t, checkBillItemCurrency("root-1", enumor.CurrencyCNY, enumor.CurrencyRMBAlias, 5))
	assert.NoError(t, checkBillItemCurrency("root-1", enumor.CurrencyRMBAlias, enumor.CurrencyCNY, 5))

	// 币种不一致报错并含期望与实际币种
	err := checkBillItemCurrency("root-1", enumor.CurrencyUSD, enumor.CurrencyCNY, 5)
	assert.Error(t, err)
	assert.Contains(t, err.Error(), "USD")
	assert.Contains(t, err.Error(), "CNY")
}
