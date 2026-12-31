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
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestDeepEqual(t *testing.T) {
	var nilMap map[string]any
	var nilSlice []any
	var nilPtr *string

	assert.True(t, DeepEqual(nil, nil))
	assert.True(t, DeepEqual(nil, nilMap))
	assert.True(t, DeepEqual(nil, nilSlice))
	assert.True(t, DeepEqual(nilMap, nilPtr))
	assert.False(t, DeepEqual(nil, map[string]any{}))
	assert.False(t, DeepEqual(nil, []any{}))

	assert.True(t, DeepEqual(int64(80), float64(80)))
	assert.True(t, DeepEqual(
		map[string]any{"b": 1, "a": []any{int64(2), "x"}},
		map[string]any{"a": []any{float64(2), "x"}, "b": float64(1)},
	))
	assert.False(t, DeepEqual(map[string]any{"a": 1}, map[string]any{"a": 2}))
}
