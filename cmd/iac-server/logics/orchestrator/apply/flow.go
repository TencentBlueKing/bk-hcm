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

package apply

import (
	"encoding/json"
	"fmt"

	"hcm/cmd/iac-server/logics/orchestrator/common"
	coreiac "hcm/pkg/api/core/iac"
	iacapi "hcm/pkg/api/data-service/iac"
	"hcm/pkg/client"
	"hcm/pkg/criteria/enumor"
	tabletypes "hcm/pkg/dal/table/types"
	"hcm/pkg/kit"
	"hcm/pkg/logs"
)

// ApplyDispatcher submits the apply flow and writes the apply stage back to iac_run.
type ApplyDispatcher struct {
	common.FlowSubmitter
}

// NewApplyDispatcher builds a dispatcher from the iac-server API client set.
func NewApplyDispatcher(apiClient *client.ClientSet) *ApplyDispatcher {
	return &ApplyDispatcher{FlowSubmitter: common.NewFlowSubmitter(apiClient)}
}

// applySubmitSpec binds the apply stage's enums, phase transitions, and iac_run columns
// into the shared FlowSubmitter pipeline.
var applySubmitSpec = common.FlowSubmitSpec{
	Stage:         "apply",
	TaskOp:        enumor.TaskIacApply,
	FlowName:      enumor.FlowIacApply,
	ActionName:    enumor.ActionIacApplyNode,
	BuildingPhase: enumor.RunPhaseApplyBuilding,
	RunningPhase:  enumor.RunPhaseApplyRunning,
	GetFlowID: func(run *coreiac.Run) string {
		return run.ApplyFlowID
	},
	GetTaskManagementID: func(run *coreiac.Run) string {
		return run.ApplyTaskManagementID
	},
	IsEmptyCompleted: func(run *coreiac.Run) bool {
		// An empty apply graph completes directly in RunPhaseSucceeded without an apply flow.
		return run.Phase == enumor.RunPhaseSucceeded && run.ApplyFlowID == ""
	},
	BuildSaveGraphField: func(runID string, raw json.RawMessage) iacapi.IacRunUpdateField {
		return iacapi.IacRunUpdateField{
			ID:         runID,
			Phase:      enumor.RunPhaseApplyBuilding,
			ApplyGraph: tabletypes.JsonField(raw),
		}
	},
	BuildEmptyField: func(runID string) iacapi.IacRunUpdateField {
		// Single-write transition for an empty apply graph (all NoOp): no task_management or flow needed.
		return iacapi.IacRunUpdateField{
			ID:         runID,
			Phase:      enumor.RunPhaseSucceeded,
			ApplyGraph: "[]",
		}
	},
	BuildTaskIDField: func(runID, taskID string) iacapi.IacRunUpdateField {
		return iacapi.IacRunUpdateField{
			ID:                    runID,
			ApplyTaskManagementID: taskID,
		}
	},
	BuildRunningField: func(runID, flowID string) iacapi.IacRunUpdateField {
		// Clear apply_graph to "[]" once the full DAG is persisted on the created async_flow tasks.
		return iacapi.IacRunUpdateField{
			ID:          runID,
			Phase:       enumor.RunPhaseApplyRunning,
			ApplyFlowID: flowID,
			ApplyGraph:  "[]",
		}
	},
}

// SubmitApplyFlow persists the apply graph, and when the graph is non-empty creates the
// task management, task details and init-state flow, clears apply_graph once the flow is
// persisted, and finally moves that flow from init to pending.
// An empty graph marks the run succeeded in a single update and does not create a flow.
func (d *ApplyDispatcher) SubmitApplyFlow(kt *kit.Kit, runID string, bkBizID int64, nodes []ApplyNode) (
	*ApplyFlowSubmitResult, error) {

	if d == nil {
		err := fmt.Errorf("apply dispatcher is nil")
		logs.Errorf("submit apply flow failed, run_id: %s, err: %v, rid: %s", runID, err, kt.Rid)
		return nil, err
	}
	if err := validateApplyNodes(nodes); err != nil {
		logs.Errorf("submit apply flow invalid nodes, run_id: %s, err: %v, rid: %s", runID, err, kt.Rid)
		return nil, err
	}
	if nodes == nil {
		nodes = []ApplyNode{}
	}

	raw, err := json.Marshal(nodes)
	if err != nil {
		encodeErr := fmt.Errorf("encode apply graph failed: run_id=%s", runID)
		logs.Errorf("submit apply flow marshal graph failed, run_id: %s, err: %v, rid: %s",
			runID, err, kt.Rid)
		return nil, encodeErr
	}

	nodeSpecs := make([]common.FlowNodeSpec, 0, len(nodes))
	for _, node := range nodes {
		n := node
		nodeSpecs = append(nodeSpecs, common.FlowNodeSpec{
			ID:       n.ID,
			DependOn: n.DependOn,
			DetailParam: &ApplyTaskDetailParam{
				BlockID:    n.BlockID,
				Kind:       n.Kind,
				Op:         n.Op,
				DeposedKey: n.DeposedKey,
			},
			TaskParam: func(detailID string) any {
				return &ApplyNodeTaskParam{
					BlockID:      n.BlockID,
					Kind:         n.Kind,
					Op:           n.Op,
					DeposedKey:   n.DeposedKey,
					DependOn:     n.DependOn,
					Block:        n.Block,
					Prior:        n.Prior,
					TaskDetailID: detailID,
				}
			},
		})
	}

	res, err := d.Submit(kt, runID, bkBizID, raw, nodeSpecs, applySubmitSpec)
	if err != nil {
		logs.Errorf("submit apply flow failed, run_id: %s, bk_biz_id: %d, err: %v, rid: %s",
			runID, bkBizID, err, kt.Rid)
		return nil, err
	}
	return &ApplyFlowSubmitResult{
		TaskManagementID: res.TaskManagementID,
		FlowID:           res.FlowID,
	}, nil
}

// validateApplyNodes checks required node fields and ID uniqueness before any DB/RPC write.
func validateApplyNodes(nodes []ApplyNode) error {
	seen := make(map[string]struct{}, len(nodes))
	for i, node := range nodes {
		if node.ID == "" {
			return fmt.Errorf("apply node[%d] requires id", i)
		}
		if _, dup := seen[node.ID]; dup {
			return fmt.Errorf("duplicate apply node id: %s", node.ID)
		}
		seen[node.ID] = struct{}{}
		if node.BlockID == "" {
			return fmt.Errorf("apply node[%s] requires block_id", node.ID)
		}
		if err := node.Kind.Validate(); err != nil {
			return fmt.Errorf("apply node[%s] invalid kind: %w", node.ID, err)
		}
		if err := node.Op.Validate(); err != nil {
			return fmt.Errorf("apply node[%s] invalid op: %w", node.ID, err)
		}
	}
	return nil
}
