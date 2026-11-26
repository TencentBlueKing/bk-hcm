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

package actioniac

import (
	"fmt"

	cvt "hcm/pkg/tools/converter"
	toolsjson "hcm/pkg/tools/json"
)

// deepEqualJSON 按规范化 JSON 字符串（按键排序）比对两个值，避免 int/float64 反序列化类型差异导致误判。
func deepEqualJSON(a, b any) bool {
	na := cvt.NormalizeNil(a)
	nb := cvt.NormalizeNil(b)
	if na == nil || nb == nil {
		return na == nil && nb == nil
	}
	sa, errA := toolsjson.MarshalToString(na)
	sb, errB := toolsjson.MarshalToString(nb)
	if errA != nil || errB != nil {
		return fmt.Sprintf("%v", na) == fmt.Sprintf("%v", nb)
	}
	return sa == sb
}
