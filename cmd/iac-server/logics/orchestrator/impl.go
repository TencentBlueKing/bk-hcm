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
	"encoding/json"
	"fmt"
	"sync"

	"hcm/cmd/iac-server/logics/orchestrator/apply"
	"hcm/cmd/iac-server/logics/orchestrator/plan"
	coreiac "hcm/pkg/api/core/iac"
	iacapi "hcm/pkg/api/data-service/iac"
	"hcm/pkg/cc"
	"hcm/pkg/client"
	"hcm/pkg/criteria/enumor"
	tabletypes "hcm/pkg/dal/table/types"
	"hcm/pkg/iac/iacstate"
	"hcm/pkg/kit"
	"hcm/pkg/logs"
)

var _ Interface = (*Orchestrator)(nil)

// Orchestrator implements the IaC DAG orchestrator and non-blocking run state machine.
type Orchestrator struct {
	apiClient *client.ClientSet
	stateMgr  *iacstate.StateManager
	planDisp  *plan.PlanDispatcher
	applyDisp *apply.ApplyDispatcher
}

// New creates an Orchestrator wired with data-service, task-server and StateManager clients.
func New(apiClient *client.ClientSet) (*Orchestrator, error) {
	if apiClient == nil || apiClient.DataService() == nil || apiClient.TaskServer() == nil {
		return nil, fmt.Errorf("orchestrator requires data-service and task-server clients")
	}

	stateMgr, err := iacstate.NewStateManager(apiClient.DataService())
	if err != nil {
		return nil, err
	}

	return &Orchestrator{
		apiClient: apiClient,
		stateMgr:  stateMgr,
		planDisp:  plan.NewPlanDispatcher(apiClient),
		applyDisp: apply.NewApplyDispatcher(apiClient),
	}, nil
}

// ProcessRuns advances a batch of non-terminal runs concurrently within MaxConcurrency.
func (o *Orchestrator) ProcessRuns(kt *kit.Kit, runs []coreiac.Run) {
	if len(runs) == 0 {
		return
	}

	sem := make(chan struct{}, cc.IacServer().Orchestrator.MaxConcurrency)
	var wg sync.WaitGroup

	for i := range runs {
		if kt.Ctx.Err() != nil {
			break
		}

		run := runs[i]
		if run.ID == "" {
			continue
		}

		select {
		case sem <- struct{}{}:
		case <-kt.Ctx.Done():
			wg.Wait()
			return
		}

		wg.Add(1)
		subKt := kt.NewSubKit()
		go func(r coreiac.Run, runKt *kit.Kit) {
			defer func() {
				<-sem
				wg.Done()
			}()

			if err := o.ProcessRun(runKt, &r); err != nil {
				logs.Errorf("orchestrator process run failed, run_id: %s, phase: %s, err: %v, rid: %s",
					r.ID, r.Phase, err, runKt.Rid)
			}
		}(run, subKt)
	}

	wg.Wait()
}

// Execute synchronously validates input, builds the Plan DAG, persists iac_run with plan_graph,
// and submits the Plan flow. Subsequent stage transitions are driven asynchronously by ProcessRun.
func (o *Orchestrator) Execute(kt *kit.Kit, req *ExecuteReq) (*ExecuteResp, error) {
	if err := req.Validate(); err != nil {
		logs.Errorf("orchestrator execute invalid request, err: %v, rid: %s", err, kt.Rid)
		return nil, err
	}

	states, err := o.stateMgr.GetRepositoryStates(kt, req.RepositoryID, nil)
	if err != nil {
		logs.Errorf("orchestrator execute get repository states failed, repo_id: %s, err: %v, rid: %s",
			req.RepositoryID, err, kt.Rid)
		return nil, err
	}

	planNodes, err := plan.BuildPlanGraph(kt, req.Blocks, states)
	if err != nil {
		logs.Errorf("orchestrator execute build plan graph failed, repo_id: %s, spec_id: %s, err: %v, rid: %s",
			req.RepositoryID, req.SpecID, err, kt.Rid)
		// TODO: iac_run 的初始创建后续收口至上层调用方；届时此处改为更新已有 iac_run 状态为 failed。
		if createErr := o.createFailedRun(kt, req, err.Error()); createErr != nil {
			logs.Errorf("orchestrator execute record failed run failed, repo_id: %s, spec_id: %s, err: %v, rid: %s",
				req.RepositoryID, req.SpecID, createErr, kt.Rid)
		}
		return nil, err
	}

	if planNodes == nil {
		planNodes = []plan.PlanNode{}
	}
	rawPlanGraph, err := json.Marshal(planNodes)
	if err != nil {
		encodeErr := fmt.Errorf("encode plan graph failed: repo_id=%s spec_id=%s", req.RepositoryID, req.SpecID)
		logs.Errorf("orchestrator execute marshal plan graph failed, repo_id: %s, spec_id: %s, err: %v, rid: %s",
			req.RepositoryID, req.SpecID, err, kt.Rid)
		return nil, encodeErr
	}

	// TODO: iac_run 的初始创建后续收口至上层调用方；届时此处改为更新已有 iac_run 的 plan_graph。
	runID, err := o.createBuildingRun(kt, req, rawPlanGraph)
	if err != nil {
		return nil, err
	}

	submitRes, err := o.planDisp.SubmitPlanFlow(kt, runID, req.BkBizID, planNodes)
	if err != nil {
		logs.Errorf("orchestrator execute submit plan flow failed, run_id: %s, err: %v, rid: %s",
			runID, err, kt.Rid)
		return nil, err
	}

	phase := enumor.RunPhasePlanRunning
	if len(planNodes) == 0 {
		phase = enumor.RunPhasePlanBuilding
	}
	return &ExecuteResp{
		RunID:                runID,
		Phase:                phase,
		PlanTaskManagementID: submitRes.TaskManagementID,
		PlanFlowID:           submitRes.FlowID,
	}, nil
}

// createBuildingRun persists a new iac_run in plan_building phase along with the serialized plan graph.
func (o *Orchestrator) createBuildingRun(kt *kit.Kit, req *ExecuteReq, rawPlanGraph []byte) (string, error) {
	createReq := &iacapi.IacRunBatchCreateReq{
		Items: []iacapi.IacRunCreateField{{
			BkBizID:     req.BkBizID,
			RepoID:      req.RepositoryID,
			SpecID:      req.SpecID,
			SpecVersion: req.SpecVersion,
			Mode:        req.Mode,
			Phase:       enumor.RunPhasePlanBuilding,
			PlanGraph:   tabletypes.JsonField(rawPlanGraph),
		}},
	}
	res, err := o.apiClient.DataService().Global.IacRun.Create(kt, createReq)
	if err != nil {
		logs.Errorf("orchestrator create building iac_run failed, repo_id: %s, spec_id: %s, err: %v, rid: %s",
			req.RepositoryID, req.SpecID, err, kt.Rid)
		return "", err
	}
	if res == nil || len(res.IDs) == 0 || res.IDs[0] == "" {
		err := fmt.Errorf("create iac_run returned empty id: repo_id=%s spec_id=%s",
			req.RepositoryID, req.SpecID)
		logs.Errorf("orchestrator create building iac_run empty id, repo_id: %s, spec_id: %s, rid: %s",
			req.RepositoryID, req.SpecID, kt.Rid)
		return "", err
	}
	return res.IDs[0], nil
}

// createFailedRun records a failed iac_run when synchronous Plan graph building fails.
func (o *Orchestrator) createFailedRun(kt *kit.Kit, req *ExecuteReq, reason string) error {
	createReq := &iacapi.IacRunBatchCreateReq{
		Items: []iacapi.IacRunCreateField{{
			BkBizID:     req.BkBizID,
			RepoID:      req.RepositoryID,
			SpecID:      req.SpecID,
			SpecVersion: req.SpecVersion,
			Mode:        req.Mode,
			Phase:       enumor.RunPhaseFailed,
			Reason:      reason,
		}},
	}
	_, err := o.apiClient.DataService().Global.IacRun.Create(kt, createReq)
	return err
}
