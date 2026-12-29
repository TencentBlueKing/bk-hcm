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

package accountset

import (
	"testing"

	"hcm/pkg/criteria/enumor"

	"github.com/stretchr/testify/assert"
)

func TestRootAccountAddReqValidateCurrency(t *testing.T) {
	base := func(currency enumor.CurrencyCode, site enumor.RootAccountSiteType) *RootAccountAddReq {
		return &RootAccountAddReq{
			RootAccountCommonAddReq: RootAccountCommonAddReq{
				Name:        "root-account",
				Vendor:      enumor.Aws,
				Email:       "test@example.com",
				Managers:    []string{"admin"},
				BakManagers: []string{"bak"},
				Site:        site,
				Currency:    currency,
			},
			Extension: map[string]string{"cloud_account_id": "123456789012"},
		}
	}

	// 中国站选 USD、国际站选 CNY 均通过，币种与站点解耦
	assert.NoError(t, base(enumor.CurrencyUSD, enumor.RootAccountChinaSite).Validate())
	assert.NoError(t, base(enumor.CurrencyCNY, enumor.RootAccountInternationalSite).Validate())
	assert.NoError(t, base(enumor.CurrencyCNY, enumor.RootAccountChinaSite).Validate())
	assert.NoError(t, base(enumor.CurrencyUSD, enumor.RootAccountInternationalSite).Validate())

	// 必填与非法枚举拒绝
	assert.Error(t, base("", enumor.RootAccountChinaSite).Validate())
	assert.Error(t, base(enumor.CurrencyCode("JPY"), enumor.RootAccountChinaSite).Validate())
	assert.Error(t, base(enumor.CurrencyRMBAlias, enumor.RootAccountChinaSite).Validate())
}

func TestRootAccountUpdateReqValidateCurrency(t *testing.T) {
	// 不传币种允许（其他字段更新）
	assert.NoError(t, (&RootAccountUpdateReq{Name: "new-name"}).Validate())

	// 合法币种允许修改
	assert.NoError(t, (&RootAccountUpdateReq{Currency: enumor.CurrencyCNY}).Validate())
	assert.NoError(t, (&RootAccountUpdateReq{Currency: enumor.CurrencyUSD}).Validate())

	// 非法枚举与 RMB 别名拒绝
	assert.Error(t, (&RootAccountUpdateReq{Currency: enumor.CurrencyCode("JPY")}).Validate())
	assert.Error(t, (&RootAccountUpdateReq{Currency: enumor.CurrencyRMBAlias}).Validate())
}
