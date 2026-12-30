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

// Package plan implements IaC plan DAG building, plan action synthesis, and plan flow submission.
package plan

import (
	coreiac "hcm/pkg/api/core/iac"
	"hcm/pkg/criteria/enumor"
	"hcm/pkg/criteria/validator"
	"hcm/pkg/iac/iacstate"
	"hcm/pkg/iacparser"
)

// PlanNode is one node in the plan graph.
// ID is the decimal sequence stored as async_flow_task.action_id, so it is not copied into the task param.
// DependOn lists predecessor node IDs, which are those action IDs.
type PlanNode struct {
	ID           string                `json:"id"`
	BlockID      string                `json:"block_id"`
	Kind         enumor.BlockKind      `json:"kind"`
	Block        *iacparser.Block      `json:"block,omitempty"`
	Prior        *iacstate.StateObject `json:"prior,omitempty"`
	DependOn     []string              `json:"depend_on,omitempty"`
	EffectiveCBD bool                  `json:"effective_cbd,omitempty"`
}

// PlanTaskDetailParam is the task_detail param of one plan node.
// The run is reached through task_management_id, and the node id is task_action_ids.
type PlanTaskDetailParam struct {
	BlockID string           `json:"block_id" validate:"required"`
	Kind    enumor.BlockKind `json:"kind" validate:"required"`
}

// Validate PlanTaskDetailParam.
func (p *PlanTaskDetailParam) Validate() error {
	if err := validator.Validate.Struct(p); err != nil {
		return err
	}
	return p.Kind.Validate()
}

// PlanNodeTaskParam is the custom-flow task param of one plan node.
// The node id is CustomFlowTask.ActionID and is not repeated here.
type PlanNodeTaskParam struct {
	BlockID      string                `json:"block_id" validate:"required"`
	Kind         enumor.BlockKind      `json:"kind" validate:"required"`
	DependOn     []string              `json:"depend_on,omitempty"`
	Block        *iacparser.Block      `json:"block,omitempty"`
	Prior        *iacstate.StateObject `json:"prior,omitempty"`
	EffectiveCBD bool                  `json:"effective_cbd,omitempty"`
	TaskDetailID string                `json:"task_detail_id" validate:"required"`
}

// Validate PlanNodeTaskParam.
func (p *PlanNodeTaskParam) Validate() error {
	if err := validator.Validate.Struct(p); err != nil {
		return err
	}
	return p.Kind.Validate()
}

// PlanTaskResult combines the async_flow_task execution state with its decoded PlanNodeTaskResult payload.
type PlanTaskResult struct {
	Status enumor.TaskState `json:"status"`
	coreiac.PlanNodeTaskResult
}

// PlanRecord is one synthesized action, either for a plan node or a leftover deposed object.
type PlanRecord struct {
	BlockID      string             `json:"block_id"`
	Kind         enumor.BlockKind   `json:"kind"`
	Action       enumor.ApplyAction `json:"action"`
	DeposedKey   string             `json:"deposed_key,omitempty"`
	ReplacePaths []string           `json:"replace_paths,omitempty"`
	TriggeredBy  []string           `json:"triggered_by,omitempty"`
}

// PlanFlowSubmitResult is what SubmitPlanFlow returns after the plan flow is pending.
// Both IDs are empty when the graph has no nodes.
type PlanFlowSubmitResult struct {
	TaskManagementID string `json:"task_management_id,omitempty"`
	FlowID           string `json:"flow_id,omitempty"`
}
