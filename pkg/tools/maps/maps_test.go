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

package maps

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestDeepCopyMapIsolation(t *testing.T) {
	src := map[string]any{
		"scalar":  "v1",
		"nested":  map[string]any{"k": "old", "inner": []any{map[string]any{"id": 1}}},
		"str_map": map[string]string{"env": "prod"},
		"any_arr": []any{"a", []string{"s1", "s2"}},
		"map_arr": []map[string]any{{"name": "disk-0"}},
		"str_arr": []string{"x", "y"},
	}

	copied := DeepCopyMap(src)
	require.Equal(t, src, copied)

	// 修改拷贝后各层级的值，验证不影响原始 map
	copied["scalar"] = "v2"
	copied["nested"].(map[string]any)["k"] = "new"
	copied["nested"].(map[string]any)["inner"].([]any)[0].(map[string]any)["id"] = 99
	copied["str_map"].(map[string]string)["env"] = "dev"
	copied["any_arr"].([]any)[0] = "z"
	copied["any_arr"].([]any)[1].([]string)[0] = "changed"
	copied["map_arr"].([]map[string]any)[0]["name"] = "disk-99"
	copied["str_arr"].([]string)[0] = "mutated"

	assert.Equal(t, "v1", src["scalar"])
	assert.Equal(t, "old", src["nested"].(map[string]any)["k"])
	assert.Equal(t, 1, src["nested"].(map[string]any)["inner"].([]any)[0].(map[string]any)["id"])
	assert.Equal(t, "prod", src["str_map"].(map[string]string)["env"])
	assert.Equal(t, "a", src["any_arr"].([]any)[0])
	assert.Equal(t, "s1", src["any_arr"].([]any)[1].([]string)[0])
	assert.Equal(t, "disk-0", src["map_arr"].([]map[string]any)[0]["name"])
	assert.Equal(t, "x", src["str_arr"].([]string)[0])
}

func TestDeepCopyMapNilAndEmptySemantics(t *testing.T) {
	assert.Nil(t, DeepCopyMap(nil))
	assert.Nil(t, DeepCopyAny(nil))

	src := map[string]any{
		"nil_val":     nil,
		"nil_map":     map[string]any(nil),
		"nil_str_map": map[string]string(nil),
		"nil_any":     []any(nil),
		"nil_map_arr": []map[string]any(nil),
		"nil_str_arr": []string(nil),
		"empty_any":   []any{},
		"empty_map":   map[string]any{},
	}

	copied := DeepCopyMap(src)
	assert.Nil(t, copied["nil_val"])
	assert.Nil(t, copied["nil_map"])
	assert.Nil(t, copied["nil_str_map"])
	assert.Nil(t, copied["nil_any"])
	assert.Nil(t, copied["nil_map_arr"])
	assert.Nil(t, copied["nil_str_arr"])

	emptyAny, ok := copied["empty_any"].([]any)
	require.True(t, ok)
	assert.NotNil(t, emptyAny)
	assert.Empty(t, emptyAny)

	emptyMap, ok := copied["empty_map"].(map[string]any)
	require.True(t, ok)
	assert.NotNil(t, emptyMap)
	assert.Empty(t, emptyMap)
}
