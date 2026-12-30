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

package common

import (
	"errors"
	"fmt"
	"sort"
	"strings"

	"hcm/pkg/criteria/enumor"
)

// ErrMissingDependency means a depends_on block_id is not in this plan's config nodes.
var ErrMissingDependency = errors.New("missing dependency")

// ErrGraphCycle means the plan or apply dependency graph has a directed cycle.
var ErrGraphCycle = errors.New("graph cycle")

// ErrPreventDestroy means prevent_destroy blocked a destroy or replace action.
var ErrPreventDestroy = errors.New("prevent destroy")

// MissingDependencyError wraps ErrMissingDependency with the missing block_id only.
func MissingDependencyError(blockID string) error {
	return fmt.Errorf("%w: block_id=%s", ErrMissingDependency, blockID)
}

// GraphCycleError wraps ErrGraphCycle with the node/block IDs on the cycle.
func GraphCycleError(blockIDs []string) error {
	ids := append([]string(nil), blockIDs...)
	sort.Strings(ids)
	return fmt.Errorf("%w: block_id=%s", ErrGraphCycle, strings.Join(ids, ","))
}

// PreventDestroyError wraps ErrPreventDestroy with the block_id and action name only.
func PreventDestroyError(blockID string, action enumor.ApplyAction) error {
	return fmt.Errorf("%w: block_id=%s action=%s", ErrPreventDestroy, blockID, action)
}
