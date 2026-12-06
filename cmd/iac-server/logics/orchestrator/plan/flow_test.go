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
	"encoding/json"
	"fmt"
	"testing"

	"hcm/cmd/iac-server/logics/orchestrator/common"
	"hcm/cmd/iac-server/logics/orchestrator/common/flowtest"
	coreiac "hcm/pkg/api/core/iac"
	iacapi "hcm/pkg/api/data-service/iac"
	taskapi "hcm/pkg/api/data-service/task"
	apits "hcm/pkg/api/task-server"
	"hcm/pkg/async/action"
	"hcm/pkg/async/producer"
	"hcm/pkg/client"
	"hcm/pkg/criteria/constant"
	"hcm/pkg/criteria/enumor"
	"hcm/pkg/iac/iacstate"
	"hcm/pkg/iacparser"
	"hcm/pkg/kit"

	"github.com/stretchr/testify/require"
)

func TestPlanEnumsValidate(t *testing.T) {
	require.NoError(t, enumor.FlowIacPlan.Validate())
	require.NoError(t, enumor.ActionIacPlanNode.Validate())
	require.NoError(t, enumor.TaskManagementResIac.Validate())
	require.Equal(t, enumor.TaskOperation("iac_plan"), enumor.TaskIacPlan)
}

func TestNewPlanDispatcher(t *testing.T) {
	dispatcher := NewPlanDispatcher(&client.ClientSet{})
	require.NotNil(t, dispatcher)
	require.True(t, dispatcher.HasClients())

	nilDispatcher := NewPlanDispatcher(nil)
	require.NotNil(t, nilDispatcher)
	require.False(t, nilDispatcher.HasClients())
	_, err := nilDispatcher.SubmitPlanFlow(kit.New(), "run-1", 213, nil)
	require.Error(t, err)
}

func TestSubmitPlanFlowSuccess(t *testing.T) {
	srv := flowtest.NewServer(t, "")
	dispatcher := NewPlanDispatcher(srv.ClientSet())
	run := testRun(enumor.RunModePlanOnly)
	nodes := testPlanNodes()

	got, err := dispatcher.SubmitPlanFlow(kit.New(), run.ID, run.BkBizID, nodes)
	require.NoError(t, err)
	require.Equal(t, &PlanFlowSubmitResult{TaskManagementID: "tm-1", FlowID: "flow-1"}, got)
	require.Equal(t, []string{
		"run.list", "run.plan_graph", "mgmt.create", "detail.create", "run.task_id", "flow.create",
		"mgmt.update", "detail.update", "run.plan_running", "flow.pending",
	}, srv.Names())

	for _, call := range srv.Calls {
		require.NoError(t, flowtest.ValidateCall(call))
	}

	graphReq := srv.Calls[1].Req.(*iacapi.IacRunBatchUpdateReq)
	raw, err := json.Marshal(nodes)
	require.NoError(t, err)
	require.Equal(t, enumor.RunPhasePlanBuilding, graphReq.Items[0].Phase)
	require.JSONEq(t, string(raw), string(graphReq.Items[0].PlanGraph))

	mgmt := srv.Calls[2].Req.(*taskapi.CreateManagementReq).Items[0]
	require.Equal(t, run.BkBizID, mgmt.BkBizID)
	require.Equal(t, enumor.TaskManagementSourceAPI, mgmt.Source)
	require.NotNil(t, mgmt.Vendors)
	require.Empty(t, mgmt.Vendors)
	require.NotNil(t, mgmt.AccountIDs)
	require.Empty(t, mgmt.AccountIDs)
	require.Equal(t, enumor.TaskManagementResIac, mgmt.Resource)
	require.Equal(t, enumor.TaskManagementRunning, mgmt.State)
	require.Equal(t, []enumor.TaskOperation{enumor.TaskIacPlan}, mgmt.Operations)

	detail := srv.Calls[3].Req.(*taskapi.CreateDetailReq)
	require.Len(t, detail.Items, 2)
	var detailParam PlanTaskDetailParam
	require.NoError(t, flowtest.Remarshal(detail.Items[0].Param, &detailParam))
	require.NoError(t, detailParam.Validate())
	require.Equal(t, PlanTaskDetailParam{BlockID: "sg", Kind: enumor.BlockKindResource}, detailParam)
	require.Equal(t, enumor.TaskDetailInit, detail.Items[0].State)
	require.Equal(t, enumor.TaskIacPlan, detail.Items[0].Operation)

	taskReq := srv.Calls[4].Req.(*iacapi.IacRunBatchUpdateReq)
	require.Equal(t, "tm-1", taskReq.Items[0].PlanTaskManagementID)
	require.Empty(t, taskReq.Items[0].Phase)

	flowReq := srv.Calls[5].Req.(*apits.AddCustomFlowReq)
	require.True(t, flowReq.IsInitState)
	require.Equal(t, enumor.FlowIacPlan, flowReq.Name)
	require.Len(t, flowReq.Tasks, 2)
	require.Equal(t, action.ActIDType("1"), flowReq.Tasks[0].ActionID)
	require.Equal(t, enumor.ActionIacPlanNode, flowReq.Tasks[0].ActionName)
	require.Empty(t, flowReq.Tasks[0].DependOn)
	require.Equal(t, []action.ActIDType{"1"}, flowReq.Tasks[1].DependOn)

	var params PlanNodeTaskParam
	require.NoError(t, flowtest.Remarshal(flowReq.Tasks[1].Params, &params))
	require.NoError(t, params.Validate())
	require.Equal(t, "td-2", params.TaskDetailID)
	require.Equal(t, "web", params.BlockID)
	require.Equal(t, enumor.BlockKindResource, params.Kind)
	require.Equal(t, []string{"1"}, params.DependOn)
	require.Equal(t, nodes[1].Block, params.Block)

	var first PlanNodeTaskParam
	require.NoError(t, flowtest.Remarshal(flowReq.Tasks[0].Params, &first))
	require.Empty(t, first.DependOn)
	rawParams := string(flowtest.MustJSON(t, flowReq.Tasks[1].Params))
	require.NotContains(t, rawParams, `"id"`)
	require.NotContains(t, rawParams, "bk_biz_id")
	require.NotContains(t, rawParams, "run_id")

	mgmtUpdate := srv.Calls[6].Req.(*taskapi.UpdateManagementReq)
	require.Equal(t, []string{"flow-1"}, mgmtUpdate.Items[0].FlowIDs)
	detailUpdate := srv.Calls[7].Req.(*taskapi.UpdateDetailReq)
	require.Equal(t, "td-1", detailUpdate.Items[0].ID)
	require.Equal(t, "flow-1", detailUpdate.Items[0].FlowID)
	require.Equal(t, []string{"1"}, detailUpdate.Items[0].TaskActionIDs)
	require.Equal(t, []string{"2"}, detailUpdate.Items[1].TaskActionIDs)

	running := srv.Calls[8].Req.(*iacapi.IacRunBatchUpdateReq)
	require.Equal(t, enumor.RunPhasePlanRunning, running.Items[0].Phase)
	require.Equal(t, "flow-1", running.Items[0].PlanFlowID)
	require.JSONEq(t, `[]`, string(running.Items[0].PlanGraph))

	pending := srv.Calls[9].Req.(*producer.UpdateCustomFlowStateOption)
	require.Equal(t, "flow-1", pending.FlowInfos[0].ID)
	require.Equal(t, enumor.FlowInit, pending.FlowInfos[0].Source)
	require.Equal(t, enumor.FlowPending, pending.FlowInfos[0].Target)

	// Idempotent second call returns existing task & flow IDs without creating duplicates.
	srv.ResetCalls()
	got2, err := dispatcher.SubmitPlanFlow(kit.New(), run.ID, run.BkBizID, nodes)
	require.NoError(t, err)
	require.Equal(t, got, got2)
	require.Equal(t, []string{"run.list", "flow.pending"}, srv.Names())
}

func TestSubmitPlanFlowEmptyGraph(t *testing.T) {
	srv := flowtest.NewServer(t, "")
	dispatcher := NewPlanDispatcher(srv.ClientSet())
	run := testRun(enumor.RunModePlanOnly)
	got, err := dispatcher.SubmitPlanFlow(kit.New(), run.ID, run.BkBizID, nil)
	require.NoError(t, err)
	require.Equal(t, &PlanFlowSubmitResult{}, got)
	require.Equal(t, []string{"run.list", "run.plan_graph"}, srv.Names())
	req := srv.Calls[1].Req.(*iacapi.IacRunBatchUpdateReq)
	require.JSONEq(t, `[]`, string(req.Items[0].PlanGraph))
	require.NoError(t, req.Validate())

	// Second empty submit is idempotent without writing again.
	srv.ResetCalls()
	got2, err := dispatcher.SubmitPlanFlow(kit.New(), run.ID, run.BkBizID, nil)
	require.NoError(t, err)
	require.Equal(t, &PlanFlowSubmitResult{}, got2)
	require.Equal(t, []string{"run.list"}, srv.Names())
}

func TestSubmitPlanFlowFailureCleanup(t *testing.T) {
	tests := []struct {
		name      string
		fail      string
		want      []string
		runFailed bool
	}{
		{
			name:      "create task management failure leaves run retryable",
			fail:      "mgmt.create",
			want:      []string{"run.list", "run.plan_graph", "mgmt.create"},
			runFailed: false,
		},
		{
			name:      "create flow failure cancels management",
			fail:      "flow.create",
			want:      []string{"run.list", "run.plan_graph", "mgmt.create", "detail.create", "run.task_id", "flow.create", "mgmt.cancel", "run.failed"},
			runFailed: true,
		},
		{
			name: "detail update failure cancels init flow and management",
			fail: "detail.update",
			want: []string{
				"run.list", "run.plan_graph", "mgmt.create", "detail.create", "run.task_id", "flow.create",
				"mgmt.update", "detail.update", "flow.cancel", "mgmt.cancel", "run.failed",
			},
			runFailed: true,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			srv := flowtest.NewServer(t, tt.fail)
			run := testRun(enumor.RunModePlanOnly)
			got, err := NewPlanDispatcher(srv.ClientSet()).SubmitPlanFlow(kit.New(), run.ID, run.BkBizID, testPlanNodes())
			require.Nil(t, got)
			require.ErrorContains(t, err, tt.fail)
			require.Equal(t, tt.want, srv.Names())
			require.NotContains(t, srv.Names(), "run.plan_running")
			require.NotContains(t, srv.Names(), "flow.pending")
			if tt.runFailed {
				failed := srv.Calls[len(srv.Calls)-1].Req.(*iacapi.IacRunBatchUpdateReq)
				require.Equal(t, enumor.RunPhaseFailed, failed.Items[0].Phase)
				require.NotNil(t, failed.Items[0].Reason)
				require.Contains(t, *failed.Items[0].Reason, tt.fail)
			} else {
				require.Equal(t, enumor.RunPhasePlanBuilding, srv.Run.Phase)
			}
		})
	}
}

func TestSubmitPlanFlowBatchesDetails(t *testing.T) {
	srv := flowtest.NewServer(t, "")
	total := constant.BatchOperationMaxLimit + 1
	nodes := make([]PlanNode, 0, total)
	for i := 0; i < total; i++ {
		blockID := fmt.Sprintf("n%d", i)
		nodes = append(nodes, PlanNode{
			ID: fmt.Sprintf("%d", i+1), BlockID: blockID, Kind: enumor.BlockKindResource,
			Block: &iacparser.Block{BlockID: blockID, Kind: enumor.BlockKindResource},
		})
	}
	run := testRun(enumor.RunModePlanOnly)
	_, err := NewPlanDispatcher(srv.ClientSet()).SubmitPlanFlow(kit.New(), run.ID, run.BkBizID, nodes)
	require.NoError(t, err)

	var creates, updates int
	for _, call := range srv.Calls {
		switch call.Name {
		case "detail.create":
			creates++
			req := call.Req.(*taskapi.CreateDetailReq)
			require.NoError(t, req.Validate())
			if creates == 1 {
				require.Len(t, req.Items, constant.BatchOperationMaxLimit)
			} else {
				require.Len(t, req.Items, 1)
			}
		case "detail.update":
			updates++
			req := call.Req.(*taskapi.UpdateDetailReq)
			require.NoError(t, req.Validate())
			if updates == 1 {
				require.Len(t, req.Items, constant.BatchOperationMaxLimit)
			} else {
				require.Len(t, req.Items, 1)
			}
		}
	}
	require.Equal(t, 2, creates)
	require.Equal(t, 2, updates)
}

func TestCompletePlan(t *testing.T) {
	node := PlanNode{
		ID: "1", BlockID: "web", Kind: enumor.BlockKindResource,
		Block: &iacparser.Block{
			BlockID: "web", Kind: enumor.BlockKindResource,
			Config: map[string]any{"password": secretValue},
		},
	}
	results := map[string]PlanTaskResult{"1": {Status: enumor.TaskSuccess}}

	tests := []struct {
		name  string
		mode  enumor.RunMode
		node  PlanNode
		phase enumor.RunPhase
	}{
		{name: "plan only", mode: enumor.RunModePlanOnly, node: node, phase: enumor.RunPhaseSucceeded},
		{name: "plan and apply", mode: enumor.RunModePlanAndApply, node: node, phase: enumor.RunPhaseApplyBuilding},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			srv := flowtest.NewServer(t, "")
			err := NewPlanDispatcher(srv.ClientSet()).CompletePlan(kit.New(), testRun(tt.mode), []PlanNode{tt.node}, results, nil)
			require.NoError(t, err)
			require.Equal(t, []string{"run.complete"}, srv.Names())
			req := srv.Calls[0].Req.(*iacapi.IacRunBatchUpdateReq)
			require.NoError(t, req.Validate())
			require.Equal(t, tt.phase, req.Items[0].Phase)
			var records []PlanRecord
			require.NoError(t, json.Unmarshal([]byte(req.Items[0].PlanResults), &records))
			require.Equal(t, enumor.ApplyActionCreate, records[0].Action)
			require.NotContains(t, string(req.Items[0].PlanResults), secretValue)
		})
	}

	t.Run("prevent destroy marks the run failed", func(t *testing.T) {
		srv := flowtest.NewServer(t, "")
		blocked := node
		blocked.Prior = &iacstate.StateObject{State: map[string]any{"engine": "5.7"}}
		blocked.Block = &iacparser.Block{
			BlockID: "web", Kind: enumor.BlockKindResource,
			Lifecycle: &iacparser.Lifecycle{PreventDestroy: true},
			Config:    map[string]any{"password": secretValue},
		}
		err := NewPlanDispatcher(srv.ClientSet()).CompletePlan(kit.New(), testRun(enumor.RunModePlanOnly), []PlanNode{blocked},
			map[string]PlanTaskResult{
				"1": {Status: enumor.TaskSuccess, PlanNodeTaskResult: coreiac.PlanNodeTaskResult{ReplacePaths: []string{"engine"}}},
			}, nil)
		require.ErrorIs(t, err, common.ErrPreventDestroy)
		require.Equal(t, []string{"run.failed"}, srv.Names())
		req := srv.Calls[0].Req.(*iacapi.IacRunBatchUpdateReq)
		require.Equal(t, enumor.RunPhaseFailed, req.Items[0].Phase)
		require.Contains(t, *req.Items[0].Reason, "web")
		require.Contains(t, *req.Items[0].Reason, string(enumor.ApplyActionDeleteThenCreate))
		require.NotContains(t, *req.Items[0].Reason, secretValue)
	})
}

func testRun(mode enumor.RunMode) *coreiac.Run {
	return &coreiac.Run{ID: "run-1", BkBizID: 213, RepoID: "repo-1", Mode: mode}
}

func testPlanNodes() []PlanNode {
	return []PlanNode{
		{
			ID: "1", BlockID: "sg", Kind: enumor.BlockKindResource,
			Block: &iacparser.Block{BlockID: "sg", Kind: enumor.BlockKindResource},
		},
		{
			ID: "2", BlockID: "web", Kind: enumor.BlockKindResource, DependOn: []string{"1"},
			Block: &iacparser.Block{BlockID: "web", Kind: enumor.BlockKindResource, DependsOn: []string{"sg"}},
		},
	}
}
