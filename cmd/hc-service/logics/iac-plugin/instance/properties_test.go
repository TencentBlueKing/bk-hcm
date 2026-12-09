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

package instance

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"

	"hcm/pkg/criteria/errf"

	tfjson "github.com/hashicorp/terraform-json"
)

func TestMergeAndValidateProviderConfig(t *testing.T) {
	block := buildTestProviderBlock()
	newBaseProps := func() map[string]any {
		return map[string]any{
			"secret_id":  "AKID-001",
			"secret_key": "SK-001-SECRET",
			"region":     "ap-guangzhou",
			"assume_role": []any{
				map[string]any{"role_arn": "arn:old-1", "session_name": "s1"},
				map[string]any{"role_arn": "arn:old-2", "external_id": "ext-old-2"},
			},
		}
	}

	cases := []struct {
		name           string
		block          *tfjson.SchemaBlock
		baseProps      map[string]any
		providerConfig map[string]any
		want           map[string]any
		wantErrSubstr  string
		forbidInErr    []string
	}{
		{
			name:           "nil provider_config returns baseProps without schema re-check",
			block:          nil,
			baseProps:      newBaseProps(),
			providerConfig: nil,
			want:           newBaseProps(),
		},
		{
			name:           "empty provider_config returns baseProps without schema re-check",
			block:          nil,
			baseProps:      newBaseProps(),
			providerConfig: map[string]any{},
			want:           newBaseProps(),
		},
		{
			name:           "all nil provider_config preserves baseProps",
			block:          block,
			baseProps:      newBaseProps(),
			providerConfig: map[string]any{"region": nil, "secret_id": nil},
			want:           newBaseProps(),
		},
		{
			name:      "override normal and sensitive fields, replace nested slice, skip nil key",
			block:     block,
			baseProps: newBaseProps(),
			providerConfig: map[string]any{
				"secret_id":   nil,
				"secret_key":  "SK-002-OVERRIDE",
				"region":      nil,
				"assume_role": []any{map[string]any{"role_arn": "arn:new-1"}},
			},
			want: map[string]any{
				"secret_id":   "AKID-001",
				"secret_key":  "SK-002-OVERRIDE",
				"region":      "ap-guangzhou",
				"assume_role": []any{map[string]any{"role_arn": "arn:new-1"}},
			},
		},
		{
			name:      "nil baseProps with valid provider_config and nil optional key",
			block:     block,
			baseProps: nil,
			providerConfig: map[string]any{
				"secret_id":  "AKID-NEW",
				"secret_key": "SK-NEW",
				"region":     nil,
			},
			want: map[string]any{
				"secret_id":  "AKID-NEW",
				"secret_key": "SK-NEW",
			},
		},
		{
			name:           "reject unknown field without leaking sensitive value",
			block:          block,
			baseProps:      newBaseProps(),
			providerConfig: map[string]any{"secret_key": "SK-SENSITIVE-VAL", "unknown_opt": "bad"},
			wantErrSubstr:  `unknown property "unknown_opt"`,
			forbidInErr:    []string{"SK-SENSITIVE-VAL", "SK-001-SECRET"},
		},
		{
			name:           "reject type mismatch",
			block:          block,
			baseProps:      newBaseProps(),
			providerConfig: map[string]any{"region": 12345},
			wantErrSubstr:  `property "region" expects string value`,
		},
		{
			name:           "reject computed read-only property",
			block:          block,
			baseProps:      newBaseProps(),
			providerConfig: map[string]any{"account_id": "10001"},
			wantErrSubstr:  `property "account_id" is computed read-only`,
		},
		{
			name:           "reject nested block missing required sub-field without leaking secret",
			block:          block,
			baseProps:      newBaseProps(),
			providerConfig: map[string]any{"assume_role": []any{map[string]any{"external_id": "EXT-SECRET-999"}}},
			wantErrSubstr:  `required property "assume_role[0].role_arn" is missing`,
			forbidInErr:    []string{"EXT-SECRET-999", "SK-001-SECRET"},
		},
		{
			name:           "reject nil schema block when provider_config is non-empty",
			block:          nil,
			baseProps:      newBaseProps(),
			providerConfig: map[string]any{"region": "ap-shanghai"},
			wantErrSubstr:  "provider schema block is nil",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var baseSnapshot map[string]any
			if tc.baseProps != nil {
				raw, _ := json.Marshal(tc.baseProps)
				_ = json.Unmarshal(raw, &baseSnapshot)
			}

			got, err := MergeAndValidateProviderConfig(tc.block, tc.baseProps, tc.providerConfig)
			if tc.wantErrSubstr != "" {
				if err == nil {
					t.Fatalf("expected error containing %q, got nil", tc.wantErrSubstr)
				}
				if errf.Error(err).Code != errf.InvalidParameter {
					t.Fatalf("expected InvalidParameter code, got %d (%v)", errf.Error(err).Code, err)
				}
				if !strings.Contains(err.Error(), tc.wantErrSubstr) {
					t.Fatalf("expected error containing %q, got: %v", tc.wantErrSubstr, err)
				}
				for _, secret := range tc.forbidInErr {
					if strings.Contains(err.Error(), secret) {
						t.Fatalf("error message leaked sensitive value %q: %v", secret, err)
					}
				}
				return
			}

			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if !reflect.DeepEqual(got, tc.want) {
				t.Fatalf("merged properties mismatch:\n got: %#v\nwant: %#v", got, tc.want)
			}
			// Verify baseProps was not mutated.
			if tc.baseProps != nil {
				var baseAfter map[string]any
				raw, _ := json.Marshal(tc.baseProps)
				_ = json.Unmarshal(raw, &baseAfter)
				if !reflect.DeepEqual(baseAfter, baseSnapshot) {
					t.Fatalf("baseProps was mutated:\nbefore: %#v\n after: %#v", baseSnapshot, baseAfter)
				}
			}
		})
	}
}
