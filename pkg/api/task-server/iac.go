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

package taskserver

import (
	"strings"

	coreplugin "hcm/pkg/api/core/plugin"
	"hcm/pkg/criteria/enumor"
	"hcm/pkg/criteria/errf"
	"hcm/pkg/iac/iacstate"
	"hcm/pkg/iacparser"
)

// PlanNodeTaskParam IaC Plan 节点任务参数，持久化在 async_flow_task.params。
type PlanNodeTaskParam struct {
	BlockID      string                `json:"block_id"`
	Kind         enumor.BlockKind      `json:"kind"`
	DependOn     []string              `json:"depend_on,omitempty"`
	Block        *iacparser.Block      `json:"block,omitempty"`
	Prior        *iacstate.StateObject `json:"prior,omitempty"`
	TaskDetailID string                `json:"task_detail_id"`
}

// Validate 校验 PlanNodeTaskParam，非法参数返回 errf.InvalidParameter。
func (p *PlanNodeTaskParam) Validate() error {
	if p == nil {
		return errf.New(errf.InvalidParameter, "plan node task param is nil")
	}
	if strings.TrimSpace(p.BlockID) == "" {
		return errf.New(errf.InvalidParameter, "block_id is required")
	}
	if err := p.Kind.Validate(); err != nil {
		return errf.Newf(errf.InvalidParameter, "invalid kind: %v", err)
	}
	if strings.TrimSpace(p.TaskDetailID) == "" {
		return errf.New(errf.InvalidParameter, "task_detail_id is required")
	}
	return nil
}

// PlanTaskResult IaC Plan 节点执行结果，写入 async_flow_task.result。
type PlanTaskResult struct {
	BlockID      string                  `json:"block_id"`
	Status       enumor.PlanTaskStatus   `json:"status"`
	PlannedState map[string]any          `json:"planned_state,omitempty"`
	UnknownPaths []string                `json:"unknown_paths,omitempty"`
	HasDiff      *bool                   `json:"has_diff,omitempty"`
	ReplacePaths []string                `json:"replace_paths,omitempty"`
	TriggeredBy  []string                `json:"triggered_by,omitempty"`
	Diagnostics  []coreplugin.Diagnostic `json:"diagnostics,omitempty"`
}

// ApplyNodeTaskParam IaC Apply 节点任务参数，持久化在 async_flow_task.params。
type ApplyNodeTaskParam struct {
	BlockID      string                `json:"block_id"`
	Kind         enumor.BlockKind      `json:"kind"`
	Op           enumor.ApplyOpType    `json:"op"`
	DeposedKey   string                `json:"deposed_key,omitempty"`
	Block        *iacparser.Block      `json:"block,omitempty"`
	Prior        *iacstate.StateObject `json:"prior,omitempty"`
	RepositoryID string                `json:"repository_id"`
	TaskDetailID string                `json:"task_detail_id"`
}

// Validate 校验 ApplyNodeTaskParam，非法参数返回 errf.InvalidParameter。
func (p *ApplyNodeTaskParam) Validate() error {
	if p == nil {
		return errf.New(errf.InvalidParameter, "apply node task param is nil")
	}
	if strings.TrimSpace(p.BlockID) == "" {
		return errf.New(errf.InvalidParameter, "block_id is required")
	}
	if err := p.Kind.Validate(); err != nil {
		return errf.Newf(errf.InvalidParameter, "invalid kind: %v", err)
	}
	if err := p.Op.Validate(); err != nil {
		return errf.Newf(errf.InvalidParameter, "invalid op: %v", err)
	}
	if strings.TrimSpace(p.RepositoryID) == "" {
		return errf.New(errf.InvalidParameter, "repository_id is required")
	}
	if strings.TrimSpace(p.TaskDetailID) == "" {
		return errf.New(errf.InvalidParameter, "task_detail_id is required")
	}
	switch p.Op {
	case enumor.ApplyOpApply:
		if p.Block == nil {
			return errf.New(errf.InvalidParameter, "block is required when op is apply")
		}
		if p.DeposedKey != "" && p.Prior != nil {
			return errf.New(errf.InvalidParameter, "prior must be nil when op is apply with non-empty deposed_key")
		}
		return nil
	case enumor.ApplyOpDestroy:
		if p.Prior == nil {
			return errf.New(errf.InvalidParameter, "prior is required when op is destroy")
		}
		return nil
	case enumor.ApplyOpForget:
		return nil
	default:
		return errf.Newf(errf.InvalidParameter, "unsupported apply op: %s", p.Op)
	}
}

// ApplyTaskResult IaC Apply 节点异步挂起时的检查点，写入 async_flow_task.result，终态时会清空为 {}。
type ApplyTaskResult struct {
	ApplyID      string `json:"apply_id,omitempty"`
	PollErrCount int    `json:"poll_err_count,omitempty"`
}
