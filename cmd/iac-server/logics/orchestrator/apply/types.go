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

// Package apply implements IaC apply DAG building and apply flow submission.
package apply

import (
	"hcm/cmd/iac-server/logics/orchestrator/plan"
	"hcm/pkg/criteria/enumor"
	"hcm/pkg/criteria/validator"
	"hcm/pkg/iac/iacstate"
	"hcm/pkg/iacparser"
)

// ApplyBuildInput is the read-only input of BuildApplyGraph.
type ApplyBuildInput struct {
	// RunID is the current iac_run.id used to derive the shared DeposedKey ("d_" + RunID) for CreateThenDelete pairs.
	RunID string
	// PlanNodes provides new dependencies (Block.DependsOn) and old dependencies (Prior.DependsOn).
	PlanNodes []plan.PlanNode
	// PlanRecords is the synthesized action list, including Delete records for leftover historical Deposed objects.
	PlanRecords []plan.PlanRecord
	// States is the repository state snapshot (from iacstate.StateManager.GetRepositoryStates)
	// used to load Prior and DependsOn for historical Deposed objects and guard against DeposedKey collisions.
	States []*iacstate.StateRecord
}

// ApplyNode is one executable node in the apply DAG.
type ApplyNode struct {
	ID         string                `json:"id"`                    // Monotonic short decimal ID ("1", "2", ...), used as async_flow_task.action_id.
	BlockID    string                `json:"block_id"`              // HCL instance address.
	Kind       enumor.BlockKind      `json:"kind"`                  // resource / data / import.
	Op         enumor.ApplyOp        `json:"op"`                    // apply / destroy / forget.
	DependOn   []string              `json:"depend_on,omitempty"`   // Direct predecessor node IDs, mapped to FlowTask.DependOn.
	DeposedKey string                `json:"deposed_key,omitempty"` // Empty targets Current; non-empty targets Deposed[DeposedKey].
	Block      *iacparser.Block      `json:"block,omitempty"`       // Target config block; nil for orphans and historical Deposed destroys.
	Prior      *iacstate.StateObject `json:"prior,omitempty"`       // Pre-change object snapshot; historical Deposed reads States[BlockID].Deposed[DeposedKey].
}

// ApplyTaskDetailParam is the task_detail param of one apply node.
// The node ID is stored in task_action_ids and is not repeated here.
type ApplyTaskDetailParam struct {
	BlockID    string           `json:"block_id" validate:"required"`
	Kind       enumor.BlockKind `json:"kind" validate:"required"`
	Op         enumor.ApplyOp   `json:"op" validate:"required"`
	DeposedKey string           `json:"deposed_key,omitempty"`
}

// Validate ApplyTaskDetailParam.
func (p *ApplyTaskDetailParam) Validate() error {
	if err := validator.Validate.Struct(p); err != nil {
		return err
	}
	if err := p.Kind.Validate(); err != nil {
		return err
	}
	return p.Op.Validate()
}

// ApplyNodeTaskParam is the custom-flow task param of one apply node.
// The node ID is passed as CustomFlowTask.ActionID and is not repeated here.
type ApplyNodeTaskParam struct {
	BlockID      string                `json:"block_id" validate:"required"`
	Kind         enumor.BlockKind      `json:"kind" validate:"required"`
	Op           enumor.ApplyOp        `json:"op" validate:"required"`
	DeposedKey   string                `json:"deposed_key,omitempty"`
	DependOn     []string              `json:"depend_on,omitempty"`
	Block        *iacparser.Block      `json:"block,omitempty"`
	Prior        *iacstate.StateObject `json:"prior,omitempty"`
	TaskDetailID string                `json:"task_detail_id" validate:"required"`
}

// Validate ApplyNodeTaskParam.
func (p *ApplyNodeTaskParam) Validate() error {
	if err := validator.Validate.Struct(p); err != nil {
		return err
	}
	if err := p.Kind.Validate(); err != nil {
		return err
	}
	return p.Op.Validate()
}

// ApplyFlowSubmitResult is returned by SubmitApplyFlow after the apply flow moves to pending.
// Both IDs are empty when the apply graph has no nodes.
type ApplyFlowSubmitResult struct {
	TaskManagementID string `json:"task_management_id,omitempty"`
	FlowID           string `json:"flow_id,omitempty"`
}
