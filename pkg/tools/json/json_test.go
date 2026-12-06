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

package json

import (
	stdjson "encoding/json"
	"testing"
)

func TestIsNullOrEmpty(t *testing.T) {
	tests := []struct {
		name string
		raw  []byte
		want bool
	}{
		{name: "nil", raw: nil, want: true},
		{name: "empty", raw: []byte(""), want: true},
		{name: "whitespace", raw: []byte(" \t\n "), want: true},
		{name: "null", raw: []byte("null"), want: true},
		{name: "null with spaces", raw: []byte("  null \n"), want: true},
		{name: "empty array", raw: []byte("[]"), want: false},
		{name: "empty object", raw: []byte("{}"), want: false},
		{name: "non-empty raw message", raw: stdjson.RawMessage(`["a"]`), want: false},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := IsNullOrEmpty(tt.raw); got != tt.want {
				t.Fatalf("IsNullOrEmpty(%q) = %v, want %v", string(tt.raw), got, tt.want)
			}
		})
	}
}
