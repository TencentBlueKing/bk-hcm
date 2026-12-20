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

import "fmt"

// ApplyAction is the action synthesized for one instance.
// Plan is only the process that produces this action.
type ApplyAction string

const (
	// ApplyActionNoOp means this run changes nothing.
	ApplyActionNoOp ApplyAction = "NoOp"
	// ApplyActionCreate means the instance exists in config and not in state.
	ApplyActionCreate ApplyAction = "Create"
	// ApplyActionUpdate means attributes differ and replacement is not required.
	ApplyActionUpdate ApplyAction = "Update"
	// ApplyActionDelete means an orphan resource or a leftover deposed object is removed.
	ApplyActionDelete ApplyAction = "Delete"
	// ApplyActionForget means an orphan data instance is removed from state only.
	ApplyActionForget ApplyAction = "Forget"
	// ApplyActionRead means a data instance is read.
	ApplyActionRead ApplyAction = "Read"
	// ApplyActionImport means an existing resource is imported at the target address.
	ApplyActionImport ApplyAction = "Import"
	// ApplyActionCreateThenDelete means a create-before-destroy replacement.
	ApplyActionCreateThenDelete ApplyAction = "CreateThenDelete"
	// ApplyActionDeleteThenCreate means a destroy-before-create replacement.
	ApplyActionDeleteThenCreate ApplyAction = "DeleteThenCreate"
)

// Validate returns nil when the action is one of the nine values above.
func (a ApplyAction) Validate() error {
	switch a {
	case ApplyActionNoOp, ApplyActionCreate, ApplyActionUpdate, ApplyActionDelete, ApplyActionForget,
		ApplyActionRead, ApplyActionImport, ApplyActionCreateThenDelete, ApplyActionDeleteThenCreate:
		return nil
	default:
		return fmt.Errorf("unsupported action: %s", a)
	}
}

// ApplyOp is the operation of one apply-graph node.
type ApplyOp string

const (
	// ApplyOpApply creates, updates, reads, or imports.
	ApplyOpApply ApplyOp = "apply"
	// ApplyOpDestroy destroys current or a deposed object.
	ApplyOpDestroy ApplyOp = "destroy"
	// ApplyOpForget removes an orphan data instance from state.
	ApplyOpForget ApplyOp = "forget"
)

// Validate returns nil when the operation is apply, destroy, or forget.
func (o ApplyOp) Validate() error {
	switch o {
	case ApplyOpApply, ApplyOpDestroy, ApplyOpForget:
		return nil
	default:
		return fmt.Errorf("unsupported op: %s", o)
	}
}

// Order returns the deterministic sort rank of the operation: apply < destroy < forget.
func (o ApplyOp) Order() int {
	switch o {
	case ApplyOpApply:
		return 0
	case ApplyOpDestroy:
		return 1
	default:
		return 2
	}
}

// RunMode is how one orchestration run executes.
type RunMode string

const (
	// RunModePlanOnly builds and runs plan, then stops.
	RunModePlanOnly RunMode = "plan_only"
	// RunModePlanAndApply continues into apply after plan succeeds.
	RunModePlanAndApply RunMode = "plan_and_apply"
)

// Validate returns nil when the mode is plan_only or plan_and_apply.
func (m RunMode) Validate() error {
	switch m {
	case RunModePlanOnly, RunModePlanAndApply:
		return nil
	default:
		return fmt.Errorf("unsupported mode: %s", m)
	}
}

// RunPhase is the phase stored on iac_run.
type RunPhase string

const (
	// RunPhasePlanBuilding means the plan graph is being built.
	RunPhasePlanBuilding RunPhase = "plan_building"
	// RunPhasePlanRunning means the plan flow has been submitted.
	RunPhasePlanRunning RunPhase = "plan_running"
	// RunPhaseApplyBuilding means the apply graph is being built.
	RunPhaseApplyBuilding RunPhase = "apply_building"
	// RunPhaseApplyRunning means the apply flow has been submitted.
	RunPhaseApplyRunning RunPhase = "apply_running"
	// RunPhaseSucceeded is the successful terminal phase.
	RunPhaseSucceeded RunPhase = "succeeded"
	// RunPhaseFailed is the failed terminal phase.
	RunPhaseFailed RunPhase = "failed"
)

// Validate returns nil when the phase is one of the six values above.
func (p RunPhase) Validate() error {
	switch p {
	case RunPhasePlanBuilding, RunPhasePlanRunning, RunPhaseApplyBuilding, RunPhaseApplyRunning,
		RunPhaseSucceeded, RunPhaseFailed:
		return nil
	default:
		return fmt.Errorf("unsupported phase: %s", p)
	}
}

// IsTerminal reports whether the phase is succeeded or failed.
func (p RunPhase) IsTerminal() bool {
	return p == RunPhaseSucceeded || p == RunPhaseFailed
}

// NonTerminalRunPhases returns all iac_run phases that have not reached a terminal state.
func NonTerminalRunPhases() []RunPhase {
	return []RunPhase{
		RunPhasePlanBuilding,
		RunPhasePlanRunning,
		RunPhaseApplyBuilding,
		RunPhaseApplyRunning,
	}
}
