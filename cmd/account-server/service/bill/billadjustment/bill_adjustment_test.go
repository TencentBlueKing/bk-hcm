/*
 * TencentBlueKing is pleased to support the open source community by making
 * 蓝鲸智云 - 混合云管理平台 (BlueKing - Hybrid Cloud Management System) available.
 * Copyright (C) 2024 THL A29 Limited,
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

package billadjustment

import (
	"testing"

	"hcm/pkg/api/account-server/bill"
	accountset "hcm/pkg/api/core/account-set"
	"hcm/pkg/criteria/enumor"
	"hcm/pkg/kit"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// TestConvBillAdjustmentCreateCurrency 覆盖调账创建以一级账号币种为基准的币种校验。
func TestConvBillAdjustmentCreateCurrency(t *testing.T) {
	rootAccount := &accountset.BaseRootAccount{
		ID:       "root-1",
		Currency: enumor.CurrencyCNY,
	}
	svc := &billAdjustmentSvc{}

	// 币种与一级账号不一致（含期望与实际币种）时报错
	badReq := &bill.BatchBillAdjustmentItemCreateReq{
		Vendor: enumor.Aws,
		Items: []bill.BillAdjustmentItemCreateReq{
			{MainAccountID: "main-1", Currency: enumor.CurrencyUSD},
		},
	}
	_, err := svc.convBillAdjustmentCreate(&kit.Kit{}, rootAccount, badReq)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "CNY")
	assert.Contains(t, err.Error(), "USD")

	// 一级账号 ID 不匹配时报错
	badRootReq := &bill.BatchBillAdjustmentItemCreateReq{
		Vendor: enumor.Aws,
		Items: []bill.BillAdjustmentItemCreateReq{
			{RootAccountID: "root-other", MainAccountID: "main-1", Currency: enumor.CurrencyCNY},
		},
	}
	_, err = svc.convBillAdjustmentCreate(&kit.Kit{}, rootAccount, badRootReq)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "root account id does not match")

	// RMB = CNY 别名等价，不因别名差异误报币种不匹配
	assert.True(t, rootAccount.Currency.Equal(enumor.CurrencyRMBAlias))
}
