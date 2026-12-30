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

package orchestrator

import (
	"testing"

	"hcm/cmd/iac-server/logics/orchestrator/apply"
	"hcm/cmd/iac-server/logics/orchestrator/common/flowtest"
	"hcm/cmd/iac-server/logics/orchestrator/plan"
	coreasync "hcm/pkg/api/core/async"
	coreiac "hcm/pkg/api/core/iac"
	coretask "hcm/pkg/api/core/task"
	"hcm/pkg/criteria/enumor"
	tabletypes "hcm/pkg/dal/table/types"
	"hcm/pkg/iacparser"
	"hcm/pkg/tools/converter"

	"github.com/stretchr/testify/require"
)

// TestRecovery_SixStageCheckpoints covers all six §11.4 column-predicate recovery branches.
func TestRecovery_SixStageCheckpoints(t *testing.T) {
	t.Run("plan_building with NULL plan_graph fails orphan directly", func(t *testing.T) {
		initTestIacSetting(false, 8)
		stub := flowtest.NewMultiServer(t)
		stub.AddRun(coreiac.Run{
			ID: "run-orphan", BkBizID: 100, RepoID: "repo-1", SpecID: "spec-1", SpecVersion: "v1",
			Mode: enumor.RunModePlanAndApply, Phase: enumor.RunPhasePlanBuilding,
		})

		orch, err := New(stub.ClientSet())
		require.NoError(t, err)
		require.NoError(t, orch.ProcessActiveRuns(newTestKit("")))

		run, _ := stub.GetRun("run-orphan")
		require.Equal(t, enumor.RunPhaseFailed, run.Phase)
		require.Contains(t, run.Reason, "interrupted before plan_graph persisted")
		require.Equal(t, 0, stub.CountCalls("flow.create"))
	})

	t.Run("plan_building with persisted plan_graph submits directly and cancels stale task_mgmt", func(t *testing.T) {
		initTestIacSetting(false, 8)
		stub := flowtest.NewMultiServer(t)
		stub.AddManagement(coretask.Management{ID: "tm-stale", State: enumor.TaskManagementRunning})
		nodes := []plan.PlanNode{{
			ID: "1", BlockID: "tencentcloud_vpc.main", Kind: enumor.BlockKindResource,
			Block: makeResourceBlock("tencentcloud_vpc.main", "tencentcloud_vpc", nil, nil, nil),
		}}
		stub.AddRun(coreiac.Run{
			ID: "run-pb", BkBizID: 100, RepoID: "repo-1", SpecID: "spec-1", SpecVersion: "v1",
			Mode: enumor.RunModePlanOnly, Phase: enumor.RunPhasePlanBuilding,
			PlanTaskManagementID: "tm-stale", PlanGraph: flowtest.MustJSON(t, nodes),
		})

		orch, err := New(stub.ClientSet())
		require.NoError(t, err)
		require.NoError(t, orch.ProcessActiveRuns(newTestKit("")))

		run, _ := stub.GetRun("run-pb")
		require.Equal(t, enumor.RunPhasePlanRunning, run.Phase)
		require.NotEmpty(t, run.PlanFlowID)
		require.Equal(t, 0, stub.CountCalls("state.list"))
		staleMgmt, _ := stub.GetManagement("tm-stale")
		require.Equal(t, enumor.TaskManagementCancel, staleMgmt.State)
	})

	t.Run("plan_running pushes FlowInit->FlowPending and waits without duplicate submit", func(t *testing.T) {
		initTestIacSetting(false, 8)
		stub := flowtest.NewMultiServer(t)
		stub.AddFlow(coreasync.AsyncFlow{ID: "flow-plan-1", Name: enumor.FlowIacPlan, State: enumor.FlowInit}, nil)
		stub.AddRun(coreiac.Run{
			ID: "run-pr", BkBizID: 100, RepoID: "repo-1", SpecID: "spec-1", SpecVersion: "v1",
			Mode: enumor.RunModePlanAndApply, Phase: enumor.RunPhasePlanRunning,
			PlanGraph: []byte("[]"), PlanFlowID: "flow-plan-1",
		})

		orch, err := New(stub.ClientSet())
		require.NoError(t, err)
		kt := newTestKit("")

		require.NoError(t, orch.ProcessActiveRuns(kt))
		fl, _ := stub.GetFlow("flow-plan-1")
		require.Equal(t, enumor.FlowPending, fl.State)

		stub.SetFlowState("flow-plan-1", enumor.FlowRunning, "")
		require.NoError(t, orch.ProcessActiveRuns(kt))
		run, _ := stub.GetRun("run-pr")
		require.Equal(t, enumor.RunPhasePlanRunning, run.Phase)
		require.Equal(t, 0, stub.CountCalls("flow.create"))
	})

	t.Run("apply_building with NULL apply_graph restores PlanNodes and builds Apply DAG", func(t *testing.T) {
		initTestIacSetting(false, 8)
		stub := flowtest.NewMultiServer(t)
		blk := makeResourceBlock("tencentcloud_vpc.main", "tencentcloud_vpc", nil, nil, nil)
		param := plan.PlanNodeTaskParam{
			BlockID: blk.BlockID, Kind: enumor.BlockKindResource, Block: blk, TaskDetailID: "td-1",
		}
		stub.AddFlow(coreasync.AsyncFlow{ID: "flow-plan-done", Name: enumor.FlowIacPlan, State: enumor.FlowSuccess},
			[]coreasync.AsyncFlowTask{{
				ID: "task-1", FlowID: "flow-plan-done", ActionID: "1", ActionName: enumor.ActionIacPlanNode,
				Params: tabletypes.JsonField(flowtest.MustJSON(t, param)), State: enumor.TaskSuccess,
			}})
		records := []plan.PlanRecord{{BlockID: blk.BlockID, Kind: enumor.BlockKindResource, Action: enumor.ApplyActionCreate}}
		stub.AddRun(coreiac.Run{
			ID: "run-ab-null", BkBizID: 100, RepoID: "repo-1", SpecID: "spec-1", SpecVersion: "v1",
			Mode: enumor.RunModePlanAndApply, Phase: enumor.RunPhaseApplyBuilding,
			PlanFlowID: "flow-plan-done", PlanGraph: []byte("[]"), PlanResults: flowtest.MustJSON(t, records),
		})

		orch, err := New(stub.ClientSet())
		require.NoError(t, err)
		require.NoError(t, orch.ProcessActiveRuns(newTestKit("")))

		run, _ := stub.GetRun("run-ab-null")
		require.Equal(t, enumor.RunPhaseApplyRunning, run.Phase)
		require.NotEmpty(t, run.ApplyFlowID)
		require.Equal(t, 1, stub.CountCalls("task.list"))
		require.Equal(t, 1, stub.CountCalls("state.list"))
	})

	t.Run("apply_building with persisted apply_graph submits without rebuilding", func(t *testing.T) {
		initTestIacSetting(false, 8)
		stub := flowtest.NewMultiServer(t)
		stub.AddManagement(coretask.Management{ID: "tm-apply-stale", State: enumor.TaskManagementRunning})
		applyNodes := []apply.ApplyNode{{
			ID: "1", BlockID: "tencentcloud_vpc.main", Kind: enumor.BlockKindResource,
			Op: enumor.ApplyOpApply, Block: makeResourceBlock("tencentcloud_vpc.main", "tencentcloud_vpc", nil, nil, nil),
		}}
		stub.AddRun(coreiac.Run{
			ID: "run-ab-graph", BkBizID: 100, RepoID: "repo-1", SpecID: "spec-1", SpecVersion: "v1",
			Mode: enumor.RunModePlanAndApply, Phase: enumor.RunPhaseApplyBuilding,
			PlanFlowID: "flow-plan-done", PlanGraph: []byte("[]"), PlanResults: []byte("[]"),
			ApplyTaskManagementID: "tm-apply-stale", ApplyGraph: flowtest.MustJSON(t, applyNodes),
		})

		orch, err := New(stub.ClientSet())
		require.NoError(t, err)
		require.NoError(t, orch.ProcessActiveRuns(newTestKit("")))

		run, _ := stub.GetRun("run-ab-graph")
		require.Equal(t, enumor.RunPhaseApplyRunning, run.Phase)
		require.NotEmpty(t, run.ApplyFlowID)
		require.Equal(t, 0, stub.CountCalls("task.list"))
		require.Equal(t, 0, stub.CountCalls("state.list"))
		staleMgmt, _ := stub.GetManagement("tm-apply-stale")
		require.Equal(t, enumor.TaskManagementCancel, staleMgmt.State)
	})

	t.Run("apply_running pushes FlowInit->FlowPending and converges with zero duplicate submit", func(t *testing.T) {
		initTestIacSetting(false, 8)
		stub := flowtest.NewMultiServer(t)
		stub.AddManagement(coretask.Management{ID: "tm-apply-1", State: enumor.TaskManagementRunning})
		stub.AddFlow(coreasync.AsyncFlow{ID: "flow-apply-1", Name: enumor.FlowIacApply, State: enumor.FlowInit}, nil)
		stub.AddRun(coreiac.Run{
			ID: "run-ar", BkBizID: 100, RepoID: "repo-1", SpecID: "spec-1", SpecVersion: "v1",
			Mode: enumor.RunModePlanAndApply, Phase: enumor.RunPhaseApplyRunning,
			ApplyGraph: []byte("[]"), ApplyTaskManagementID: "tm-apply-1", ApplyFlowID: "flow-apply-1",
		})

		orch, err := New(stub.ClientSet())
		require.NoError(t, err)
		kt := newTestKit("")

		require.NoError(t, orch.ProcessActiveRuns(kt))
		fl, _ := stub.GetFlow("flow-apply-1")
		require.Equal(t, enumor.FlowPending, fl.State)

		stub.SetFlowState("flow-apply-1", enumor.FlowRunning, "")
		require.NoError(t, orch.ProcessActiveRuns(kt))
		run, _ := stub.GetRun("run-ar")
		require.Equal(t, enumor.RunPhaseApplyRunning, run.Phase)

		stub.SetFlowState("flow-apply-1", enumor.FlowSuccess, "")
		require.NoError(t, orch.ProcessActiveRuns(kt))
		run, _ = stub.GetRun("run-ar")
		require.Equal(t, enumor.RunPhaseSucceeded, run.Phase)
		mgmt, _ := stub.GetManagement("tm-apply-1")
		require.Equal(t, enumor.TaskManagementSuccess, mgmt.State)
		require.Equal(t, 0, stub.CountCalls("flow.create"))
	})
}

// TestRecovery_TransientFailuresKeepCheckpoint verifies transient RPC errors preserve
// the persisted checkpoint and converge cleanly on the next tick.
func TestRecovery_TransientFailuresKeepCheckpoint(t *testing.T) {
	initTestIacSetting(false, 8)
	stub := flowtest.NewMultiServer(t)
	orch, err := New(stub.ClientSet())
	require.NoError(t, err)
	kt := newTestKit("")

	resp, err := orch.Execute(kt, &ExecuteReq{
		BkBizID: 100, RepositoryID: "repo-1", SpecID: "spec-1", SpecVersion: "v1",
		Mode:   enumor.RunModePlanOnly,
		Blocks: []*iacparser.Block{makeResourceBlock("tencentcloud_vpc.main", "tencentcloud_vpc", nil, nil, nil)},
	})
	require.NoError(t, err)
	stub.CompletePlanFlow(t, resp.PlanFlowID, map[string]coreiac.PlanNodeTaskResult{
		"1": {HasDiff: converter.ValToPtr(true), PlannedState: map[string]any{"name": "vpc"}},
	})

	for _, failCall := range []string{"flow.get", "task.list", "state.list"} {
		stub.InjectTransientFailure(failCall, 1)
		require.NoError(t, orch.ProcessActiveRuns(kt))
		run, _ := stub.GetRun(resp.RunID)
		require.Equal(t, enumor.RunPhasePlanRunning, run.Phase)
	}

	require.NoError(t, orch.ProcessActiveRuns(kt))
	run, _ := stub.GetRun(resp.RunID)
	require.Equal(t, enumor.RunPhaseSucceeded, run.Phase)
}

// TestWatch_IteratesEnabledTenants verifies ProcessActiveRuns queries enabled tenants and
// propagates each tenant ID on outgoing iac_runs/list calls when multi-tenancy is enabled.
func TestWatch_IteratesEnabledTenants(t *testing.T) {
	initTestIacSetting(true, 8)
	stub := flowtest.NewMultiServer(t)
	stub.AddTenant("T1", enumor.TenantEnable)
	stub.AddTenant("T2", enumor.TenantEnable)
	stub.AddTenant("T3", enumor.TenantDisable)

	orch, err := New(stub.ClientSet())
	require.NoError(t, err)
	require.NoError(t, orch.ProcessActiveRuns(newTestKit("system")))

	require.Equal(t, 1, stub.CountCalls("tenant.list"))
	require.Equal(t, []string{"T1", "T2"}, stub.CallTenants("run.list"))
}
