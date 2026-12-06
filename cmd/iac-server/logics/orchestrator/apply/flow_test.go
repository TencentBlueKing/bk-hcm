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
	"testing"

	"hcm/cmd/iac-server/logics/orchestrator/common/flowtest"
	coreasync "hcm/pkg/api/core/async"
	coretask "hcm/pkg/api/core/task"
	iacapi "hcm/pkg/api/data-service/iac"
	taskapi "hcm/pkg/api/data-service/task"
	apits "hcm/pkg/api/task-server"
	"hcm/pkg/async/action"
	"hcm/pkg/async/producer"
	"hcm/pkg/client"
	"hcm/pkg/criteria/constant"
	"hcm/pkg/criteria/enumor"
	"hcm/pkg/iacparser"
	"hcm/pkg/kit"

	"github.com/stretchr/testify/require"
)

func TestApplyEnumsValidate(t *testing.T) {
	require.NoError(t, enumor.FlowIacApply.Validate())
	require.NoError(t, enumor.ActionIacApplyNode.Validate())
	require.Equal(t, enumor.TaskOperation("iac_apply"), enumor.TaskIacApply)
}

func TestNewApplyDispatcher(t *testing.T) {
	dispatcher := NewApplyDispatcher(&client.ClientSet{})
	require.NotNil(t, dispatcher)
	require.True(t, dispatcher.HasClients())

	nilDispatcher := NewApplyDispatcher(nil)
	require.NotNil(t, nilDispatcher)
	require.False(t, nilDispatcher.HasClients())
	_, err := nilDispatcher.SubmitApplyFlow(kit.New(), "run-1", 213, nil)
	require.Error(t, err)
}

func TestSubmitApplyFlowValidation(t *testing.T) {
	srv := flowtest.NewServer(t, "")
	d := NewApplyDispatcher(srv.ClientSet())

	var nilD *ApplyDispatcher
	_, err := nilD.SubmitApplyFlow(kit.New(), "run-1", 213, nil)
	require.Error(t, err)

	_, err = d.SubmitApplyFlow(kit.New(), "", 213, nil)
	require.Error(t, err)
	_, err = d.SubmitApplyFlow(kit.New(), "run-1", 0, nil)
	require.Error(t, err)

	_, err = d.SubmitApplyFlow(kit.New(), "run-1", 213, []ApplyNode{{
		ID: "", BlockID: "web", Kind: enumor.BlockKindResource, Op: enumor.ApplyOpApply,
	}})
	require.Error(t, err)

	_, err = d.SubmitApplyFlow(kit.New(), "run-1", 213, []ApplyNode{
		{ID: "1", BlockID: "sg", Kind: enumor.BlockKindResource, Op: enumor.ApplyOpApply},
		{ID: "1", BlockID: "web", Kind: enumor.BlockKindResource, Op: enumor.ApplyOpApply},
	})
	require.Error(t, err)

	_, err = d.SubmitApplyFlow(kit.New(), "run-1", 213, []ApplyNode{{
		ID: "1", BlockID: "", Kind: enumor.BlockKindResource, Op: enumor.ApplyOpApply,
	}})
	require.Error(t, err)

	_, err = d.SubmitApplyFlow(kit.New(), "run-1", 213, []ApplyNode{{
		ID: "1", BlockID: "web", Kind: enumor.BlockKind("bad"), Op: enumor.ApplyOpApply,
	}})
	require.Error(t, err)

	_, err = d.SubmitApplyFlow(kit.New(), "run-1", 213, []ApplyNode{{
		ID: "1", BlockID: "web", Kind: enumor.BlockKindResource, Op: enumor.ApplyOp("bad"),
	}})
	require.Error(t, err)

	// Invalid requests must fail before hitting any downstream endpoint.
	require.Empty(t, srv.Names())
}

func TestSubmitApplyFlowSuccess(t *testing.T) {
	srv := flowtest.NewServer(t, "")
	srv.Run.Phase = enumor.RunPhaseApplyBuilding
	nodes := testApplyNodes()
	got, err := NewApplyDispatcher(srv.ClientSet()).SubmitApplyFlow(kit.New(), "run-1", 213, nodes)
	require.NoError(t, err)
	require.Equal(t, &ApplyFlowSubmitResult{TaskManagementID: "tm-1", FlowID: "flow-1"}, got)
	require.Equal(t, []string{
		"run.list", "run.apply_graph", "mgmt.create", "detail.create", "run.apply_task_id", "flow.create",
		"mgmt.update", "detail.update", "run.apply_running", "flow.pending",
	}, srv.Names())
	for _, call := range srv.Calls {
		require.NoError(t, flowtest.ValidateCall(call))
	}

	graphReq := srv.Calls[1].Req.(*iacapi.IacRunBatchUpdateReq)
	raw, err := json.Marshal(nodes)
	require.NoError(t, err)
	require.Equal(t, enumor.RunPhaseApplyBuilding, graphReq.Items[0].Phase)
	require.JSONEq(t, string(raw), string(graphReq.Items[0].ApplyGraph))

	mgmt := srv.Calls[2].Req.(*taskapi.CreateManagementReq).Items[0]
	require.Equal(t, int64(213), mgmt.BkBizID)
	require.NotNil(t, mgmt.Vendors)
	require.Empty(t, mgmt.Vendors)
	require.NotNil(t, mgmt.AccountIDs)
	require.Empty(t, mgmt.AccountIDs)
	require.Equal(t, enumor.TaskManagementResIac, mgmt.Resource)
	require.Equal(t, enumor.TaskManagementRunning, mgmt.State)
	require.Equal(t, []enumor.TaskOperation{enumor.TaskIacApply}, mgmt.Operations)

	detail := srv.Calls[3].Req.(*taskapi.CreateDetailReq)
	require.Len(t, detail.Items, 2)
	var detailParam ApplyTaskDetailParam
	require.NoError(t, flowtest.Remarshal(detail.Items[1].Param, &detailParam))
	require.NoError(t, detailParam.Validate())
	require.Equal(t, ApplyTaskDetailParam{
		BlockID: "web", Kind: enumor.BlockKindResource, Op: enumor.ApplyOpDestroy, DeposedKey: "d_run-1",
	}, detailParam)
	require.Equal(t, enumor.TaskDetailInit, detail.Items[0].State)
	require.Equal(t, enumor.TaskIacApply, detail.Items[0].Operation)

	taskReq := srv.Calls[4].Req.(*iacapi.IacRunBatchUpdateReq)
	require.Equal(t, "tm-1", taskReq.Items[0].ApplyTaskManagementID)
	require.Empty(t, taskReq.Items[0].Phase)

	flowReq := srv.Calls[5].Req.(*apits.AddCustomFlowReq)
	require.True(t, flowReq.IsInitState)
	require.Equal(t, enumor.FlowIacApply, flowReq.Name)
	require.Len(t, flowReq.Tasks, 2)
	require.Equal(t, action.ActIDType("1"), flowReq.Tasks[0].ActionID)
	require.Equal(t, enumor.ActionIacApplyNode, flowReq.Tasks[0].ActionName)
	require.Empty(t, flowReq.Tasks[0].DependOn)
	require.Equal(t, []action.ActIDType{"1"}, flowReq.Tasks[1].DependOn)

	var params ApplyNodeTaskParam
	require.NoError(t, flowtest.Remarshal(flowReq.Tasks[1].Params, &params))
	require.NoError(t, params.Validate())
	require.Equal(t, "td-2", params.TaskDetailID)
	require.Equal(t, "web", params.BlockID)
	require.Equal(t, enumor.ApplyOpDestroy, params.Op)
	require.Equal(t, "d_run-1", params.DeposedKey)
	require.Equal(t, []string{"1"}, params.DependOn)
	require.Equal(t, nodes[1].Block, params.Block)
	rawParams := string(flowtest.MustJSON(t, flowReq.Tasks[1].Params))
	require.NotContains(t, rawParams, `"id"`)

	running := srv.Calls[8].Req.(*iacapi.IacRunBatchUpdateReq)
	require.Equal(t, enumor.RunPhaseApplyRunning, running.Items[0].Phase)
	require.Equal(t, "flow-1", running.Items[0].ApplyFlowID)
	require.JSONEq(t, `[]`, string(running.Items[0].ApplyGraph))

	pending := srv.Calls[9].Req.(*producer.UpdateCustomFlowStateOption)
	require.Equal(t, "flow-1", pending.FlowInfos[0].ID)
	require.Equal(t, enumor.FlowInit, pending.FlowInfos[0].Source)
	require.Equal(t, enumor.FlowPending, pending.FlowInfos[0].Target)
}

func TestSubmitApplyFlowEmptyGraph(t *testing.T) {
	srv := flowtest.NewServer(t, "")
	srv.Run.Phase = enumor.RunPhaseApplyBuilding
	d := NewApplyDispatcher(srv.ClientSet())
	got, err := d.SubmitApplyFlow(kit.New(), "run-1", 213, nil)
	require.NoError(t, err)
	require.Equal(t, &ApplyFlowSubmitResult{}, got)
	// Single update directly to succeeded with empty apply_graph.
	require.Equal(t, []string{"run.list", "run.apply_succeeded"}, srv.Names())

	succeeded := srv.Calls[1].Req.(*iacapi.IacRunBatchUpdateReq)
	require.Equal(t, enumor.RunPhaseSucceeded, succeeded.Items[0].Phase)
	require.JSONEq(t, `[]`, string(succeeded.Items[0].ApplyGraph))
	require.NoError(t, succeeded.Validate())

	// Second empty submit is idempotent without writing again.
	srv.ResetCalls()
	got2, err := d.SubmitApplyFlow(kit.New(), "run-1", 213, nil)
	require.NoError(t, err)
	require.Equal(t, &ApplyFlowSubmitResult{}, got2)
	require.Equal(t, []string{"run.list"}, srv.Names())
}

func TestSubmitApplyFlowFailureCleanup(t *testing.T) {
	tests := []struct {
		name      string
		fail      string
		want      []string
		runFailed bool
	}{
		{
			name:      "create task management failure leaves run retryable",
			fail:      "mgmt.create",
			want:      []string{"run.list", "run.apply_graph", "mgmt.create"},
			runFailed: false,
		},
		{
			name: "create flow failure cancels management without flow cancel",
			fail: "flow.create",
			want: []string{
				"run.list", "run.apply_graph", "mgmt.create", "detail.create", "run.apply_task_id",
				"flow.create", "mgmt.cancel", "run.failed",
			},
			runFailed: true,
		},
		{
			name: "detail update failure cancels init flow and management",
			fail: "detail.update",
			want: []string{
				"run.list", "run.apply_graph", "mgmt.create", "detail.create", "run.apply_task_id", "flow.create",
				"mgmt.update", "detail.update", "flow.cancel", "mgmt.cancel", "run.failed",
			},
			runFailed: true,
		},
		{
			name: "pending flow real failure cancels init flow and management",
			fail: "flow.pending",
			want: []string{
				"run.list", "run.apply_graph", "mgmt.create", "detail.create", "run.apply_task_id", "flow.create",
				"mgmt.update", "detail.update", "run.apply_running", "flow.pending",
				"flow.cancel", "mgmt.cancel", "run.failed",
			},
			runFailed: true,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			srv := flowtest.NewServer(t, tt.fail)
			srv.Run.Phase = enumor.RunPhaseApplyBuilding
			got, err := NewApplyDispatcher(srv.ClientSet()).SubmitApplyFlow(kit.New(), "run-1", 213, testApplyNodes())
			require.Nil(t, got)
			require.ErrorContains(t, err, tt.fail)
			require.Equal(t, tt.want, srv.Names())
			if tt.runFailed {
				failed := srv.Calls[len(srv.Calls)-1].Req.(*iacapi.IacRunBatchUpdateReq)
				require.Equal(t, enumor.RunPhaseFailed, failed.Items[0].Phase)
				require.NotNil(t, failed.Items[0].Reason)
				require.Contains(t, *failed.Items[0].Reason, tt.fail)
			} else {
				require.Equal(t, enumor.RunPhaseApplyBuilding, srv.Run.Phase)
			}
		})
	}
}

func TestSubmitApplyFlowPendingFalseFailureSkipsCancelAndIdempotentRetry(t *testing.T) {
	srv := flowtest.NewServer(t, "")
	srv.Run.Phase = enumor.RunPhaseApplyBuilding
	srv.PendingTimeoutFalseFail = true
	d := NewApplyDispatcher(srv.ClientSet())
	nodes := testApplyNodes()

	// Step 9 succeeds on server (flow -> pending) then times out on client.
	// CAS init -> cancel fails, so neither task_management nor iac_run is canceled/failed.
	got, err := d.SubmitApplyFlow(kit.New(), "run-1", 213, nodes)
	require.Nil(t, got)
	require.ErrorContains(t, err, "flow.pending")
	require.Equal(t, []string{
		"run.list", "run.apply_graph", "mgmt.create", "detail.create", "run.apply_task_id", "flow.create",
		"mgmt.update", "detail.update", "run.apply_running", "flow.pending", "flow.cancel",
	}, srv.Names())
	require.Equal(t, enumor.RunPhaseApplyRunning, srv.Run.Phase)
	require.Equal(t, "flow-1", srv.Run.ApplyFlowID)
	require.Equal(t, enumor.TaskManagementRunning, srv.Mgmts["tm-1"].State)
	require.Equal(t, enumor.FlowPending, srv.Flows["flow-1"].State)

	// Upper-layer retry reconciles the already-pending flow idempotently via CAS RecordNotUpdate.
	srv.ResetCalls()
	got2, err := d.SubmitApplyFlow(kit.New(), "run-1", 213, nodes)
	require.NoError(t, err)
	require.Equal(t, &ApplyFlowSubmitResult{TaskManagementID: "tm-1", FlowID: "flow-1"}, got2)
	require.Equal(t, []string{"run.list", "flow.pending"}, srv.Names())
}

func TestSubmitApplyFlowIdempotentRetryFromCheckpoints(t *testing.T) {
	t.Run("retry after createTaskManagement failure succeeds cleanly", func(t *testing.T) {
		srv := flowtest.NewServer(t, "mgmt.create")
		srv.Run.Phase = enumor.RunPhaseApplyBuilding
		d := NewApplyDispatcher(srv.ClientSet())
		nodes := testApplyNodes()

		_, err := d.SubmitApplyFlow(kit.New(), "run-1", 213, nodes)
		require.ErrorContains(t, err, "mgmt.create")
		require.Equal(t, enumor.RunPhaseApplyBuilding, srv.Run.Phase)

		srv.FailAt = ""
		srv.ResetCalls()
		got, err := d.SubmitApplyFlow(kit.New(), "run-1", 213, nodes)
		require.NoError(t, err)
		require.Equal(t, &ApplyFlowSubmitResult{TaskManagementID: "tm-1", FlowID: "flow-1"}, got)
	})

	t.Run("retry after pending failure where flow stayed init pushes pending", func(t *testing.T) {
		srv := flowtest.NewServer(t, "flow.pending")
		srv.Run.Phase = enumor.RunPhaseApplyBuilding
		srv.FailCancelFlow = true
		d := NewApplyDispatcher(srv.ClientSet())
		nodes := testApplyNodes()

		_, err := d.SubmitApplyFlow(kit.New(), "run-1", 213, nodes)
		require.ErrorContains(t, err, "flow.pending")
		require.Equal(t, enumor.RunPhaseApplyRunning, srv.Run.Phase)
		require.Equal(t, enumor.FlowInit, srv.Flows["flow-1"].State)

		srv.FailAt = ""
		srv.FailCancelFlow = false
		srv.ResetCalls()
		got, err := d.SubmitApplyFlow(kit.New(), "run-1", 213, nodes)
		require.NoError(t, err)
		require.Equal(t, &ApplyFlowSubmitResult{TaskManagementID: "tm-1", FlowID: "flow-1"}, got)
		require.Equal(t, []string{"run.list", "flow.pending"}, srv.Names())
		require.Equal(t, enumor.FlowPending, srv.Flows["flow-1"].State)
	})

	t.Run("retry cleans up leftover task_management and init flow from interrupted run", func(t *testing.T) {
		srv := flowtest.NewServer(t, "")
		srv.Run.Phase = enumor.RunPhaseApplyBuilding
		srv.Run.ApplyTaskManagementID = "tm-old"
		srv.Mgmts["tm-old"] = &coretask.Management{
			ID:      "tm-old",
			State:   enumor.TaskManagementRunning,
			FlowIDs: []string{"flow-old"},
		}
		srv.Flows["flow-old"] = &coreasync.AsyncFlow{
			ID:    "flow-old",
			Name:  enumor.FlowIacApply,
			State: enumor.FlowInit,
		}

		got, err := NewApplyDispatcher(srv.ClientSet()).SubmitApplyFlow(kit.New(), "run-1", 213, testApplyNodes())
		require.NoError(t, err)
		require.Equal(t, &ApplyFlowSubmitResult{TaskManagementID: "tm-1", FlowID: "flow-1"}, got)
		require.Equal(t, enumor.FlowCancel, srv.Flows["flow-old"].State)
		require.Equal(t, enumor.TaskManagementCancel, srv.Mgmts["tm-old"].State)
		require.Equal(t, enumor.FlowPending, srv.Flows["flow-1"].State)
	})

	t.Run("retry returns error when pendingFlow hits non-CAS error", func(t *testing.T) {
		srv := flowtest.NewServer(t, "flow.pending")
		srv.Run.Phase = enumor.RunPhaseApplyRunning
		srv.Run.ApplyTaskManagementID = "tm-1"
		srv.Run.ApplyFlowID = "flow-1"
		srv.Flows["flow-1"] = &coreasync.AsyncFlow{
			ID:    "flow-1",
			Name:  enumor.FlowIacApply,
			State: enumor.FlowInit,
		}

		got, err := NewApplyDispatcher(srv.ClientSet()).SubmitApplyFlow(kit.New(), "run-1", 213, testApplyNodes())
		require.Nil(t, got)
		require.ErrorContains(t, err, "flow.pending")
		require.Equal(t, []string{"run.list", "flow.pending"}, srv.Names())
	})

	t.Run("rejects terminal failed run", func(t *testing.T) {
		srv := flowtest.NewServer(t, "")
		srv.Run.Phase = enumor.RunPhaseFailed

		_, err := NewApplyDispatcher(srv.ClientSet()).SubmitApplyFlow(kit.New(), "run-1", 213, testApplyNodes())
		require.ErrorContains(t, err, "terminal phase")
		require.Equal(t, []string{"run.list"}, srv.Names())
	})
}

func TestSubmitApplyFlowBatchesDetails(t *testing.T) {
	srv := flowtest.NewServer(t, "")
	srv.Run.Phase = enumor.RunPhaseApplyBuilding
	total := constant.BatchOperationMaxLimit + 1
	nodes := make([]ApplyNode, 0, total)
	for i := 0; i < total; i++ {
		blockID := fmt.Sprintf("n%d", i)
		nodes = append(nodes, ApplyNode{
			ID: fmt.Sprintf("%d", i+1), BlockID: blockID, Kind: enumor.BlockKindResource, Op: enumor.ApplyOpApply,
			Block: &iacparser.Block{BlockID: blockID, Kind: enumor.BlockKindResource},
		})
	}
	_, err := NewApplyDispatcher(srv.ClientSet()).SubmitApplyFlow(kit.New(), "run-1", 213, nodes)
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

func testApplyNodes() []ApplyNode {
	return []ApplyNode{
		{
			ID: "1", BlockID: "sg", Kind: enumor.BlockKindResource, Op: enumor.ApplyOpApply,
			Block: &iacparser.Block{BlockID: "sg", Kind: enumor.BlockKindResource},
		},
		{
			ID: "2", BlockID: "web", Kind: enumor.BlockKindResource, Op: enumor.ApplyOpDestroy,
			DeposedKey: "d_run-1", DependOn: []string{"1"},
			Block: &iacparser.Block{BlockID: "web", Kind: enumor.BlockKindResource},
		},
	}
}
