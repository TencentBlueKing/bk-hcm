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
	"context"
	"encoding/json"
	"fmt"
	"testing"

	"hcm/cmd/iac-server/logics/orchestrator/apply"
	"hcm/cmd/iac-server/logics/orchestrator/common"
	"hcm/cmd/iac-server/logics/orchestrator/common/flowtest"
	"hcm/cmd/iac-server/logics/orchestrator/plan"
	coreiac "hcm/pkg/api/core/iac"
	"hcm/pkg/cc"
	"hcm/pkg/criteria/constant"
	"hcm/pkg/criteria/enumor"
	tabletypes "hcm/pkg/dal/table/types"
	"hcm/pkg/iac/iacstate"
	"hcm/pkg/iacparser"
	"hcm/pkg/kit"
	"hcm/pkg/tools/converter"

	"github.com/stretchr/testify/require"
)

var testIacSetting = &cc.IacServerSetting{}

func initTestIacSetting(tenantEnable bool, maxConcurrency int) {
	if maxConcurrency <= 0 {
		maxConcurrency = 64
	}
	cc.InitService(cc.IacServerName)
	testIacSetting.Tenant = cc.TenantConfig{Enabled: tenantEnable}
	testIacSetting.Orchestrator = cc.IacOrchestratorConfig{
		WatchIntervalSec: 2,
		MaxConcurrency:   maxConcurrency,
	}
	cc.InitRuntime(testIacSetting)
}

func newTestKit(tenantID string) *kit.Kit {
	if tenantID == "" {
		tenantID = constant.DefaultTenantID
	}
	return &kit.Kit{
		Ctx:      context.Background(),
		Rid:      "test-rid",
		User:     "tester",
		AppCode:  "iac-test",
		TenantID: tenantID,
	}
}

func makeResourceBlock(blockID, typeName string, lifecycle *iacparser.Lifecycle,
	dependsOn []string, cfg map[string]any) *iacparser.Block {

	if cfg == nil {
		cfg = map[string]any{"name": blockID}
	}
	return &iacparser.Block{
		BlockID:          blockID,
		Kind:             enumor.BlockKindResource,
		Plugin:           "tencentcloud",
		PluginInstanceID: "pi-1",
		TypeName:         typeName,
		DependsOn:        dependsOn,
		Config:           cfg,
		Lifecycle:        lifecycle,
	}
}

func makeStateRow(t *testing.T, id, repoID, blockID string,
	current *iacstate.StateObject, deposed map[string]*iacstate.StateObject) coreiac.IacState {

	t.Helper()
	row := coreiac.IacState{
		ID:           id,
		RepositoryID: repoID,
		BlockID:      blockID,
		Kind:         enumor.IacStateKindResource,
	}
	if current != nil {
		raw := tabletypes.JsonField(flowtest.MustJSON(t, current))
		row.Current = &raw
	}
	if len(deposed) > 0 {
		row.Deposed = tabletypes.JsonField(flowtest.MustJSON(t, deposed))
	}
	return row
}

func makeStateObj(typeName string, state map[string]any, dependsOn []string) *iacstate.StateObject {
	if state == nil {
		state = map[string]any{"id": "res-existing"}
	}
	return &iacstate.StateObject{
		Plugin:           "tencentcloud",
		PluginInstanceID: "pi-1",
		Type:             typeName,
		State:            state,
		DependsOn:        dependsOn,
	}
}

// TestOrchestrator_PlanOnlySuccessNoApply verifies plan_only writes plan_results,
// marks run and plan task_management succeeded, and never triggers an Apply flow.
func TestOrchestrator_PlanOnlySuccessNoApply(t *testing.T) {
	initTestIacSetting(false, 8)
	stub := flowtest.NewMultiServer(t)
	stub.AddState(makeStateRow(t, "st-1", "repo-1", "tencentcloud_vpc.main",
		makeStateObj("tencentcloud_vpc", map[string]any{"cidr": "10.0.0.0/16"}, nil), nil))

	orch, err := New(stub.ClientSet())
	require.NoError(t, err)
	kt := newTestKit("")

	resp, err := orch.Execute(kt, &ExecuteReq{
		BkBizID:      100,
		RepositoryID: "repo-1",
		SpecID:       "spec-1",
		SpecVersion:  "v1",
		Mode:         enumor.RunModePlanOnly,
		Blocks: []*iacparser.Block{
			makeResourceBlock("tencentcloud_vpc.main", "tencentcloud_vpc", nil, nil, map[string]any{"cidr": "10.1.0.0/16"}),
			makeResourceBlock("tencentcloud_subnet.sub", "tencentcloud_subnet", nil, []string{"tencentcloud_vpc.main"}, nil),
		},
	})
	require.NoError(t, err)
	require.Equal(t, enumor.RunPhasePlanRunning, resp.Phase)

	stub.CompletePlanFlow(t, resp.PlanFlowID, map[string]coreiac.PlanNodeTaskResult{
		"1": {HasDiff: converter.ValToPtr(true), PlannedState: map[string]any{"cidr": "10.1.0.0/16"}},
		"2": {HasDiff: converter.ValToPtr(true), PlannedState: map[string]any{"name": "tencentcloud_subnet.sub"}},
	})
	require.NoError(t, orch.ProcessActiveRuns(kt))

	run, ok := stub.GetRun(resp.RunID)
	require.True(t, ok)
	require.Equal(t, enumor.RunPhaseSucceeded, run.Phase)
	require.Empty(t, run.ApplyFlowID)
	require.Empty(t, stub.FlowsByName(enumor.FlowIacApply))

	var records []plan.PlanRecord
	require.NoError(t, json.Unmarshal(run.PlanResults, &records))
	require.Len(t, records, 2)

	mgmt, _ := stub.GetManagement(resp.PlanTaskManagementID)
	require.Equal(t, enumor.TaskManagementSuccess, mgmt.State)
}

// TestOrchestrator_PlanAndApplyPlanFailedBlocksApply verifies a failed Plan flow
// marks run and plan task_management failed with sanitized reason and blocks Apply.
func TestOrchestrator_PlanAndApplyPlanFailedBlocksApply(t *testing.T) {
	initTestIacSetting(false, 8)
	stub := flowtest.NewMultiServer(t)

	orch, err := New(stub.ClientSet())
	require.NoError(t, err)
	kt := newTestKit("")

	resp, err := orch.Execute(kt, &ExecuteReq{
		BkBizID:      100,
		RepositoryID: "repo-1",
		SpecID:       "spec-1",
		SpecVersion:  "v1",
		Mode:         enumor.RunModePlanAndApply,
		Blocks: []*iacparser.Block{
			makeResourceBlock("tencentcloud_vpc.main", "tencentcloud_vpc", nil, nil, nil),
		},
	})
	require.NoError(t, err)

	stub.SetFlowState(resp.PlanFlowID, enumor.FlowFailed, "raw error secret=topsecret")
	stub.ResetCalls()
	require.NoError(t, orch.ProcessActiveRuns(kt))

	run, _ := stub.GetRun(resp.RunID)
	require.Equal(t, enumor.RunPhaseFailed, run.Phase)
	require.Contains(t, run.Reason, "stage=plan")
	require.NotContains(t, run.Reason, "topsecret")
	require.Empty(t, run.ApplyFlowID)
	require.Empty(t, stub.FlowsByName(enumor.FlowIacApply))
	require.Equal(t, 0, stub.CountCalls("task.list"))

	mgmt, _ := stub.GetManagement(resp.PlanTaskManagementID)
	require.Equal(t, enumor.TaskManagementFailed, mgmt.State)
}

// TestOrchestrator_AllNoOpSkipsApplyFlow verifies all-NoOp with no Deposed skips Apply flow creation.
func TestOrchestrator_AllNoOpSkipsApplyFlow(t *testing.T) {
	initTestIacSetting(false, 8)
	stub := flowtest.NewMultiServer(t)
	stub.AddState(makeStateRow(t, "st-1", "repo-1", "tencentcloud_vpc.main",
		makeStateObj("tencentcloud_vpc", map[string]any{"cidr": "10.0.0.0/16"}, nil), nil))

	orch, err := New(stub.ClientSet())
	require.NoError(t, err)
	kt := newTestKit("")

	resp, err := orch.Execute(kt, &ExecuteReq{
		BkBizID:      100,
		RepositoryID: "repo-1",
		SpecID:       "spec-1",
		SpecVersion:  "v1",
		Mode:         enumor.RunModePlanAndApply,
		Blocks: []*iacparser.Block{
			makeResourceBlock("tencentcloud_vpc.main", "tencentcloud_vpc", nil, nil, map[string]any{"cidr": "10.0.0.0/16"}),
		},
	})
	require.NoError(t, err)

	stub.CompletePlanFlow(t, resp.PlanFlowID, map[string]coreiac.PlanNodeTaskResult{
		"1": {HasDiff: converter.ValToPtr(false), PlannedState: map[string]any{"cidr": "10.0.0.0/16"}},
	})
	require.NoError(t, orch.ProcessActiveRuns(kt))

	run, _ := stub.GetRun(resp.RunID)
	require.Equal(t, enumor.RunPhaseSucceeded, run.Phase)
	require.Equal(t, "[]", string(run.ApplyGraph))
	require.Empty(t, run.ApplyFlowID)
	require.Empty(t, stub.FlowsByName(enumor.FlowIacApply))

	mgmt, _ := stub.GetManagement(resp.PlanTaskManagementID)
	require.Equal(t, enumor.TaskManagementSuccess, mgmt.State)
}

// TestOrchestrator_PreventDestroySyncsPlanTaskManagementFailed verifies ErrPreventDestroy marks
// both iac_run and plan_task_mgmt_id failed and blocks Apply.
func TestOrchestrator_PreventDestroySyncsPlanTaskManagementFailed(t *testing.T) {
	initTestIacSetting(false, 8)
	stub := flowtest.NewMultiServer(t)
	stub.AddState(makeStateRow(t, "st-1", "repo-1", "tencentcloud_vpc.protected",
		makeStateObj("tencentcloud_vpc", map[string]any{"cidr": "10.0.0.0/16"}, nil), nil))

	orch, err := New(stub.ClientSet())
	require.NoError(t, err)
	kt := newTestKit("")

	resp, err := orch.Execute(kt, &ExecuteReq{
		BkBizID:      100,
		RepositoryID: "repo-1",
		SpecID:       "spec-1",
		SpecVersion:  "v1",
		Mode:         enumor.RunModePlanAndApply,
		Blocks: []*iacparser.Block{
			makeResourceBlock("tencentcloud_vpc.protected", "tencentcloud_vpc",
				&iacparser.Lifecycle{PreventDestroy: true}, nil, map[string]any{"cidr": "10.2.0.0/16"}),
		},
	})
	require.NoError(t, err)

	stub.CompletePlanFlow(t, resp.PlanFlowID, map[string]coreiac.PlanNodeTaskResult{
		"1": {
			HasDiff:      converter.ValToPtr(true),
			ReplacePaths: []string{"cidr"},
			PlannedState: map[string]any{"cidr": "10.2.0.0/16"},
		},
	})
	require.NoError(t, orch.ProcessActiveRuns(kt))

	run, _ := stub.GetRun(resp.RunID)
	require.Equal(t, enumor.RunPhaseFailed, run.Phase)
	require.Contains(t, run.Reason, "prevent destroy")
	require.Empty(t, stub.FlowsByName(enumor.FlowIacApply))

	mgmt, _ := stub.GetManagement(resp.PlanTaskManagementID)
	require.Equal(t, enumor.TaskManagementFailed, mgmt.State)
}

// TestOrchestrator_EmptyPlanGraph covers empty Plan graphs without and with historical Deposed objects.
func TestOrchestrator_EmptyPlanGraph(t *testing.T) {
	t.Run("without deposed succeeds directly", func(t *testing.T) {
		initTestIacSetting(false, 8)
		stub := flowtest.NewMultiServer(t)
		orch, err := New(stub.ClientSet())
		require.NoError(t, err)
		kt := newTestKit("")

		resp, err := orch.Execute(kt, &ExecuteReq{
			BkBizID:      100,
			RepositoryID: "repo-empty",
			SpecID:       "spec-1",
			SpecVersion:  "v1",
			Mode:         enumor.RunModePlanAndApply,
		})
		require.NoError(t, err)
		require.Equal(t, enumor.RunPhasePlanBuilding, resp.Phase)

		require.NoError(t, orch.ProcessActiveRuns(kt))
		run, _ := stub.GetRun(resp.RunID)
		require.Equal(t, enumor.RunPhaseSucceeded, run.Phase)
		require.Empty(t, stub.FlowsByName(enumor.FlowIacPlan))
		require.Empty(t, stub.FlowsByName(enumor.FlowIacApply))
	})

	t.Run("with historical deposed triggers destroy apply flow", func(t *testing.T) {
		initTestIacSetting(false, 8)
		stub := flowtest.NewMultiServer(t)
		stub.AddState(makeStateRow(t, "st-dep", "repo-dep", "tencentcloud_cvm.old", nil,
			map[string]*iacstate.StateObject{
				"d_prev": makeStateObj("tencentcloud_cvm", map[string]any{"id": "ins-old"}, nil),
			}))

		orch, err := New(stub.ClientSet())
		require.NoError(t, err)
		kt := newTestKit("")

		resp, err := orch.Execute(kt, &ExecuteReq{
			BkBizID:      100,
			RepositoryID: "repo-dep",
			SpecID:       "spec-1",
			SpecVersion:  "v1",
			Mode:         enumor.RunModePlanAndApply,
		})
		require.NoError(t, err)
		require.Equal(t, enumor.RunPhasePlanBuilding, resp.Phase)

		require.NoError(t, orch.ProcessActiveRuns(kt))
		run, _ := stub.GetRun(resp.RunID)
		require.Equal(t, enumor.RunPhaseApplyRunning, run.Phase)
		require.Empty(t, stub.FlowsByName(enumor.FlowIacPlan))

		tasks := stub.GetFlowTasks(run.ApplyFlowID)
		require.Len(t, tasks, 1)
		var param apply.ApplyNodeTaskParam
		require.NoError(t, json.Unmarshal([]byte(tasks[0].Params), &param))
		require.Equal(t, enumor.ApplyOpDestroy, param.Op)
		require.Equal(t, "d_prev", param.DeposedKey)

		stub.SetFlowState(run.ApplyFlowID, enumor.FlowSuccess, "")
		require.NoError(t, orch.ProcessActiveRuns(kt))
		run, _ = stub.GetRun(resp.RunID)
		require.Equal(t, enumor.RunPhaseSucceeded, run.Phase)
	})
}

// TestOrchestrator_PlanAndApply_ApplyTerminalStates verifies Apply success and failure (preserving iac_state).
func TestOrchestrator_PlanAndApply_ApplyTerminalStates(t *testing.T) {
	t.Run("apply succeeds end-to-end", func(t *testing.T) {
		initTestIacSetting(false, 8)
		stub := flowtest.NewMultiServer(t)
		orch, err := New(stub.ClientSet())
		require.NoError(t, err)
		kt := newTestKit("")

		resp, err := orch.Execute(kt, &ExecuteReq{
			BkBizID:      100,
			RepositoryID: "repo-1",
			SpecID:       "spec-1",
			SpecVersion:  "v1",
			Mode:         enumor.RunModePlanAndApply,
			Blocks: []*iacparser.Block{
				makeResourceBlock("tencentcloud_vpc.main", "tencentcloud_vpc", nil, nil, nil),
			},
		})
		require.NoError(t, err)

		stub.CompletePlanFlow(t, resp.PlanFlowID, map[string]coreiac.PlanNodeTaskResult{
			"1": {HasDiff: converter.ValToPtr(true), PlannedState: map[string]any{"name": "tencentcloud_vpc.main"}},
		})
		require.NoError(t, orch.ProcessActiveRuns(kt))

		run, _ := stub.GetRun(resp.RunID)
		require.Equal(t, enumor.RunPhaseApplyRunning, run.Phase)

		stub.SetFlowState(run.ApplyFlowID, enumor.FlowSuccess, "")
		require.NoError(t, orch.ProcessActiveRuns(kt))

		run, _ = stub.GetRun(resp.RunID)
		require.Equal(t, enumor.RunPhaseSucceeded, run.Phase)
		planMgmt, _ := stub.GetManagement(run.PlanTaskManagementID)
		applyMgmt, _ := stub.GetManagement(run.ApplyTaskManagementID)
		require.Equal(t, enumor.TaskManagementSuccess, planMgmt.State)
		require.Equal(t, enumor.TaskManagementSuccess, applyMgmt.State)
	})

	t.Run("apply failure marks failed without touching iac_state", func(t *testing.T) {
		initTestIacSetting(false, 8)
		stub := flowtest.NewMultiServer(t)
		origState := makeStateRow(t, "st-1", "repo-1", "tencentcloud_vpc.main",
			makeStateObj("tencentcloud_vpc", map[string]any{"cidr": "10.0.0.0/16"}, nil), nil)
		stub.AddState(origState)

		orch, err := New(stub.ClientSet())
		require.NoError(t, err)
		kt := newTestKit("")

		resp, err := orch.Execute(kt, &ExecuteReq{
			BkBizID:      100,
			RepositoryID: "repo-1",
			SpecID:       "spec-1",
			SpecVersion:  "v1",
			Mode:         enumor.RunModePlanAndApply,
			Blocks: []*iacparser.Block{
				makeResourceBlock("tencentcloud_vpc.main", "tencentcloud_vpc", nil, nil, map[string]any{"cidr": "10.9.0.0/16"}),
			},
		})
		require.NoError(t, err)

		stub.CompletePlanFlow(t, resp.PlanFlowID, map[string]coreiac.PlanNodeTaskResult{
			"1": {HasDiff: converter.ValToPtr(true), PlannedState: map[string]any{"cidr": "10.9.0.0/16"}},
		})
		require.NoError(t, orch.ProcessActiveRuns(kt))

		run, _ := stub.GetRun(resp.RunID)
		stub.SetFlowState(run.ApplyFlowID, enumor.FlowFailed, "provider failed secret=xyz")
		require.NoError(t, orch.ProcessActiveRuns(kt))

		run, _ = stub.GetRun(resp.RunID)
		require.Equal(t, enumor.RunPhaseFailed, run.Phase)
		require.Contains(t, run.Reason, "stage=apply")
		require.NotContains(t, run.Reason, "xyz")
		applyMgmt, _ := stub.GetManagement(run.ApplyTaskManagementID)
		require.Equal(t, enumor.TaskManagementFailed, applyMgmt.State)
		require.Equal(t, []coreiac.IacState{origState}, stub.ListStates())
	})
}

// TestOrchestrator_ExecuteBuildPlanGraphFailedRecordsFailedRun verifies synchronous graph failure
// returns the domain error and persists a failed iac_run record.
func TestOrchestrator_ExecuteBuildPlanGraphFailedRecordsFailedRun(t *testing.T) {
	initTestIacSetting(false, 8)
	stub := flowtest.NewMultiServer(t)
	orch, err := New(stub.ClientSet())
	require.NoError(t, err)

	resp, err := orch.Execute(newTestKit(""), &ExecuteReq{
		BkBizID:      100,
		RepositoryID: "repo-1",
		SpecID:       "spec-1",
		SpecVersion:  "v1",
		Mode:         enumor.RunModePlanAndApply,
		Blocks: []*iacparser.Block{
			makeResourceBlock("tencentcloud_subnet.sub", "tencentcloud_subnet", nil,
				[]string{"tencentcloud_vpc.missing"}, nil),
		},
	})
	require.ErrorIs(t, err, common.ErrMissingDependency)
	require.Nil(t, resp)

	run, ok := stub.GetRun("run-1")
	require.True(t, ok)
	require.Equal(t, enumor.RunPhaseFailed, run.Phase)
	require.Contains(t, run.Reason, "tencentcloud_vpc.missing")
	require.Empty(t, stub.FlowsByName(enumor.FlowIacPlan))
}

// TestOrchestrate500Instances verifies >500-node mixed topology (creates, updates, CBD replaces,
// rebinding, orphan destroys) and multi-page ListTask pagination beyond DefaultMaxPageLimit (500).
func TestOrchestrate500Instances(t *testing.T) {
	initTestIacSetting(false, 64)
	stub := flowtest.NewMultiServer(t)

	const (
		createCount = 150
		updateCount = 150
		cbdCount    = 100
		rebindCount = 100
		orphanCount = 10 // 510 Plan nodes -> exercises multi-page ListTask pagination (>500)
	)

	blocks := make([]*iacparser.Block, 0, createCount+updateCount+cbdCount+rebindCount)
	for i := 0; i < createCount; i++ {
		id := fmt.Sprintf("tencentcloud_cvm.new_%03d", i)
		var deps []string
		if i%5 != 0 {
			deps = []string{fmt.Sprintf("tencentcloud_cvm.new_%03d", i-1)}
		}
		blocks = append(blocks, makeResourceBlock(id, "tencentcloud_cvm", nil, deps, nil))
	}
	for i := 0; i < updateCount; i++ {
		id := fmt.Sprintf("tencentcloud_vpc.upd_%03d", i)
		stub.AddState(makeStateRow(t, fmt.Sprintf("st-upd-%03d", i), "repo-500", id,
			makeStateObj("tencentcloud_vpc", map[string]any{"cidr": "10.0.0.0/16"}, nil), nil))
		blocks = append(blocks, makeResourceBlock(id, "tencentcloud_vpc", nil, nil, map[string]any{"cidr": "10.1.0.0/16"}))
	}
	cbdBlockIDs := make(map[string]struct{}, cbdCount)
	for i := 0; i < cbdCount; i++ {
		id := fmt.Sprintf("tencentcloud_subnet.cbd_%03d", i)
		cbdBlockIDs[id] = struct{}{}
		stub.AddState(makeStateRow(t, fmt.Sprintf("st-cbd-%03d", i), "repo-500", id,
			makeStateObj("tencentcloud_subnet", map[string]any{"zone": "ap-guangzhou-1"}, nil), nil))
		blocks = append(blocks, makeResourceBlock(id, "tencentcloud_subnet",
			&iacparser.Lifecycle{CreateBeforeDestroy: true}, nil, map[string]any{"zone": "ap-guangzhou-2"}))
	}
	for i := 0; i < rebindCount; i++ {
		id := fmt.Sprintf("tencentcloud_sg.rebind_%03d", i)
		stub.AddState(makeStateRow(t, fmt.Sprintf("st-reb-%03d", i), "repo-500", id,
			makeStateObj("tencentcloud_sg", map[string]any{"rule": "old"},
				[]string{fmt.Sprintf("tencentcloud_vpc.upd_%03d", i)}), nil))
		blocks = append(blocks, makeResourceBlock(id, "tencentcloud_sg", nil,
			[]string{fmt.Sprintf("tencentcloud_cvm.new_%03d", i)}, map[string]any{"rule": "new"}))
	}
	for i := 0; i < orphanCount; i++ {
		id := fmt.Sprintf("tencentcloud_cvm.orphan_%03d", i)
		stub.AddState(makeStateRow(t, fmt.Sprintf("st-orp-%03d", i), "repo-500", id,
			makeStateObj("tencentcloud_cvm", map[string]any{"id": fmt.Sprintf("ins-orp-%d", i)}, nil), nil))
	}

	orch, err := New(stub.ClientSet())
	require.NoError(t, err)
	kt := newTestKit("")

	resp, err := orch.Execute(kt, &ExecuteReq{
		BkBizID:      100,
		RepositoryID: "repo-500",
		SpecID:       "spec-500",
		SpecVersion:  "v1",
		Mode:         enumor.RunModePlanAndApply,
		Blocks:       blocks,
	})
	require.NoError(t, err)

	planTasks := stub.GetFlowTasks(resp.PlanFlowID)
	require.Len(t, planTasks, createCount+updateCount+cbdCount+rebindCount+orphanCount)

	planResults := make(map[string]coreiac.PlanNodeTaskResult, len(planTasks))
	for _, task := range planTasks {
		var p plan.PlanNodeTaskParam
		require.NoError(t, json.Unmarshal([]byte(task.Params), &p))
		res := coreiac.PlanNodeTaskResult{
			HasDiff:      converter.ValToPtr(true),
			PlannedState: map[string]any{"block_id": p.BlockID},
		}
		if _, isCBD := cbdBlockIDs[p.BlockID]; isCBD {
			res.ReplacePaths = []string{"zone"}
		}
		planResults[task.ActionID] = res
	}
	stub.CompletePlanFlow(t, resp.PlanFlowID, planResults)

	require.NoError(t, orch.ProcessActiveRuns(kt))
	require.GreaterOrEqual(t, stub.CountCalls("task.list"), 2)

	run, _ := stub.GetRun(resp.RunID)
	require.Equal(t, enumor.RunPhaseApplyRunning, run.Phase)
	require.Len(t, stub.GetFlowTasks(run.ApplyFlowID), createCount+updateCount+cbdCount*2+rebindCount+orphanCount)

	stub.SetFlowState(run.ApplyFlowID, enumor.FlowSuccess, "")
	require.NoError(t, orch.ProcessActiveRuns(kt))
	run, _ = stub.GetRun(resp.RunID)
	require.Equal(t, enumor.RunPhaseSucceeded, run.Phase)
}
