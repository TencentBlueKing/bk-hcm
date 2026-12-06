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

package plan

import (
	"bytes"
	"encoding/json"
	"fmt"

	"hcm/cmd/iac-server/logics/orchestrator/common"
	coreiac "hcm/pkg/api/core/iac"
	iacapi "hcm/pkg/api/data-service/iac"
	"hcm/pkg/client"
	"hcm/pkg/criteria/enumor"
	tabletypes "hcm/pkg/dal/table/types"
	"hcm/pkg/iac/iacstate"
	"hcm/pkg/kit"
	"hcm/pkg/logs"
)

// PlanDispatcher submits the plan flow and writes the synthesized plan back to iac_run.
type PlanDispatcher struct {
	common.FlowSubmitter
}

// NewPlanDispatcher builds a dispatcher from the iac-server API client set.
func NewPlanDispatcher(apiClient *client.ClientSet) *PlanDispatcher {
	return &PlanDispatcher{FlowSubmitter: common.NewFlowSubmitter(apiClient)}
}

// planSubmitSpec binds the plan stage's enums, phase transitions, and iac_run columns
// into the shared FlowSubmitter pipeline.
var planSubmitSpec = common.FlowSubmitSpec{
	Stage:         "plan",
	TaskOp:        enumor.TaskIacPlan,
	FlowName:      enumor.FlowIacPlan,
	ActionName:    enumor.ActionIacPlanNode,
	BuildingPhase: enumor.RunPhasePlanBuilding,
	RunningPhase:  enumor.RunPhasePlanRunning,
	GetFlowID: func(run *coreiac.Run) string {
		return run.PlanFlowID
	},
	GetTaskManagementID: func(run *coreiac.Run) string {
		return run.PlanTaskManagementID
	},
	IsEmptyCompleted: func(run *coreiac.Run) bool {
		// An empty plan graph stays in plan_building with PlanGraph == "[]" until CompletePlan runs.
		return run.Phase == enumor.RunPhasePlanBuilding &&
			run.PlanFlowID == "" &&
			bytes.Equal(bytes.TrimSpace(run.PlanGraph), []byte("[]"))
	},
	BuildSaveGraphField: func(runID string, raw json.RawMessage) iacapi.IacRunUpdateField {
		return iacapi.IacRunUpdateField{
			ID:        runID,
			Phase:     enumor.RunPhasePlanBuilding,
			PlanGraph: tabletypes.JsonField(raw),
		}
	},
	BuildEmptyField: func(runID string) iacapi.IacRunUpdateField {
		return iacapi.IacRunUpdateField{
			ID:        runID,
			Phase:     enumor.RunPhasePlanBuilding,
			PlanGraph: "[]",
		}
	},
	BuildTaskIDField: func(runID, taskID string) iacapi.IacRunUpdateField {
		return iacapi.IacRunUpdateField{
			ID:                   runID,
			PlanTaskManagementID: taskID,
		}
	},
	BuildRunningField: func(runID, flowID string) iacapi.IacRunUpdateField {
		// Clear plan_graph to "[]" once the full DAG is persisted on the created async_flow tasks.
		return iacapi.IacRunUpdateField{
			ID:         runID,
			Phase:      enumor.RunPhasePlanRunning,
			PlanFlowID: flowID,
			PlanGraph:  "[]",
		}
	},
}

// SubmitPlanFlow persists the plan graph and, when the graph is non-empty, creates the
// task management, task details and init-state flow, clears plan_graph once the flow is
// persisted, and finally moves that flow from init to pending.
// Only runID and bkBizID are read from the run: the former identifies iac_run, the latter
// is written onto task_management and task_detail.
func (d *PlanDispatcher) SubmitPlanFlow(kt *kit.Kit, runID string, bkBizID int64, nodes []PlanNode) (
	*PlanFlowSubmitResult, error) {

	if d == nil {
		err := fmt.Errorf("plan dispatcher is nil")
		logs.Errorf("submit plan flow failed, run_id: %s, err: %v, rid: %s", runID, err, kt.Rid)
		return nil, err
	}
	if err := validatePlanNodes(nodes); err != nil {
		logs.Errorf("submit plan flow invalid nodes, run_id: %s, err: %v, rid: %s", runID, err, kt.Rid)
		return nil, err
	}
	if nodes == nil {
		nodes = []PlanNode{}
	}

	raw, err := json.Marshal(nodes)
	if err != nil {
		encodeErr := fmt.Errorf("encode plan graph failed: run_id=%s", runID)
		logs.Errorf("submit plan flow marshal graph failed, run_id: %s, err: %v, rid: %s",
			runID, err, kt.Rid)
		return nil, encodeErr
	}

	nodeSpecs := make([]common.FlowNodeSpec, 0, len(nodes))
	for _, node := range nodes {
		n := node
		nodeSpecs = append(nodeSpecs, common.FlowNodeSpec{
			ID:       n.ID,
			DependOn: n.DependOn,
			DetailParam: &PlanTaskDetailParam{
				BlockID: n.BlockID,
				Kind:    n.Kind,
			},
			TaskParam: func(detailID string) any {
				return &PlanNodeTaskParam{
					BlockID:      n.BlockID,
					Kind:         n.Kind,
					DependOn:     n.DependOn,
					Block:        n.Block,
					Prior:        n.Prior,
					EffectiveCBD: n.EffectiveCBD,
					TaskDetailID: detailID,
				}
			},
		})
	}

	res, err := d.Submit(kt, runID, bkBizID, raw, nodeSpecs, planSubmitSpec)
	if err != nil {
		logs.Errorf("submit plan flow failed, run_id: %s, bk_biz_id: %d, err: %v, rid: %s",
			runID, bkBizID, err, kt.Rid)
		return nil, err
	}
	return &PlanFlowSubmitResult{
		TaskManagementID: res.TaskManagementID,
		FlowID:           res.FlowID,
	}, nil
}

// CompletePlan writes synthesized plan records and advances iac_run by run mode.
// A synthesis error, including ErrPreventDestroy, marks the run failed and is returned unchanged.
func (d *PlanDispatcher) CompletePlan(kt *kit.Kit, run *coreiac.Run, nodes []PlanNode,
	results map[string]PlanTaskResult, states []*iacstate.StateRecord) error {

	if d == nil || !d.HasClients() {
		err := fmt.Errorf("plan dispatcher client is not initialized")
		logs.Errorf("complete plan failed, err: %v, rid: %s", err, kt.Rid)
		return err
	}
	if run == nil {
		err := fmt.Errorf("complete plan requires run")
		logs.Errorf("complete plan failed, err: %v, rid: %s", err, kt.Rid)
		return err
	}
	records, err := SynthesizePlan(kt, nodes, results, states)
	if err != nil {
		logs.Errorf("complete plan synthesize failed, run_id: %s, err: %v, rid: %s", run.ID, err, kt.Rid)
		return d.MarkRunFailed(kt, run.ID, err)
	}
	raw, err := json.Marshal(records)
	if err != nil {
		encodeErr := fmt.Errorf("encode plan results failed: run_id=%s", run.ID)
		logs.Errorf("complete plan marshal results failed, run_id: %s, err: %v, rid: %s", run.ID, err, kt.Rid)
		return d.MarkRunFailed(kt, run.ID, encodeErr)
	}
	phase, err := phaseAfterPlan(run.Mode)
	if err != nil {
		logs.Errorf("complete plan resolve phase failed, run_id: %s, err: %v, rid: %s", run.ID, err, kt.Rid)
		return d.MarkRunFailed(kt, run.ID, err)
	}
	field := iacapi.IacRunUpdateField{
		ID:          run.ID,
		Phase:       phase,
		PlanResults: tabletypes.JsonField(raw),
	}
	if err := d.UpdateRun(kt, field); err != nil {
		logs.Errorf("complete plan update iac_run failed, run_id: %s, err: %v, rid: %s", run.ID, err, kt.Rid)
		return err
	}
	return nil
}

// validatePlanNodes checks required node fields and ID uniqueness before any DB/RPC write.
func validatePlanNodes(nodes []PlanNode) error {
	seen := make(map[string]struct{}, len(nodes))
	for i, node := range nodes {
		if node.ID == "" {
			return fmt.Errorf("plan node[%d] requires id", i)
		}
		if _, dup := seen[node.ID]; dup {
			return fmt.Errorf("duplicate plan node id: %s", node.ID)
		}
		seen[node.ID] = struct{}{}
		if node.BlockID == "" {
			return fmt.Errorf("plan node[%s] requires block_id", node.ID)
		}
		if err := node.Kind.Validate(); err != nil {
			return fmt.Errorf("plan node[%s] invalid kind: %w", node.ID, err)
		}
	}
	return nil
}

func phaseAfterPlan(mode enumor.RunMode) (enumor.RunPhase, error) {
	switch mode {
	case enumor.RunModePlanOnly:
		return enumor.RunPhaseSucceeded, nil
	case enumor.RunModePlanAndApply:
		return enumor.RunPhaseApplyBuilding, nil
	default:
		return "", fmt.Errorf("unsupported run mode: %s", mode)
	}
}
