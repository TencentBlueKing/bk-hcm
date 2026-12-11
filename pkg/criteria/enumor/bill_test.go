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

package enumor

import "testing"

// TestCurrencyCode_Equal 验证人民币别名 RMB 与 ISO 代码 CNY 视为同一币种。
func TestCurrencyCode_Equal(t *testing.T) {
	tests := []struct {
		name  string
		a     CurrencyCode
		b     CurrencyCode
		equal bool
	}{
		{"CNY 与 CNY", CurrencyCNY, CurrencyCNY, true},
		{"RMB 别名与 CNY", CurrencyRMBAlias, CurrencyCNY, true},
		{"CNY 与 RMB 别名", CurrencyCNY, CurrencyRMBAlias, true},
		{"RMB 常量与 RMB 别名", CurrencyRMB, CurrencyRMBAlias, true},
		{"USD 与 USD", CurrencyUSD, CurrencyUSD, true},
		{"USD 与 CNY", CurrencyUSD, CurrencyCNY, false},
		{"USD 与 RMB 别名", CurrencyUSD, CurrencyRMBAlias, false},
		{"空币种与 RMB 别名", "", CurrencyRMBAlias, false},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := tt.a.Equal(tt.b); got != tt.equal {
				t.Errorf("(%q).Equal(%q) = %v, want %v", tt.a, tt.b, got, tt.equal)
			}
		})
	}
}

// TestCurrencyCode_Canonical 验证币种归一化的结果。
func TestCurrencyCode_Canonical(t *testing.T) {
	tests := []struct {
		name string
		code CurrencyCode
		want CurrencyCode
	}{
		{"人民币别名归一为 CNY", CurrencyRMBAlias, CurrencyCNY},
		{"CNY 保持不变", CurrencyCNY, CurrencyCNY},
		{"USD 保持不变", CurrencyUSD, CurrencyUSD},
		{"空币种保持不变", "", ""},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := tt.code.canonical(); got != tt.want {
				t.Errorf("(%q).canonical() = %q, want %q", tt.code, got, tt.want)
			}
		})
	}
}
