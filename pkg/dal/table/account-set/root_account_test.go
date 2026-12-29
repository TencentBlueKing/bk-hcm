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
	"hcm/pkg/dal/table/types"

	"github.com/stretchr/testify/assert"
)

func TestRootAccountTableInsertValidateCurrency(t *testing.T) {
	base := func(currency enumor.CurrencyCode) RootAccountTable {
		return RootAccountTable{
			Name:     "root-account",
			Vendor:   string(enumor.Aws),
			CloudID:  "123456789012",
			Email:    "test@example.com",
			Managers: types.StringArray{"admin"},
			Site:     string(enumor.RootAccountChinaSite),
			Currency: currency,
		}
	}

	assert.NoError(t, base(enumor.CurrencyCNY).InsertValidate())
	assert.NoError(t, base(enumor.CurrencyUSD).InsertValidate())
	assert.Error(t, base("").InsertValidate())
	assert.Error(t, base(enumor.CurrencyCode("JPY")).InsertValidate())
	assert.Error(t, base(enumor.CurrencyRMBAlias).InsertValidate())
}
