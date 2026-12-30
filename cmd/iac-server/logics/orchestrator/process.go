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

	"hcm/cmd/iac-server/logics/orchestrator/apply"
	"hcm/cmd/iac-server/logics/orchestrator/common"
	"hcm/cmd/iac-server/logics/orchestrator/plan"
	coreiac "hcm/pkg/api/core/iac"
	"hcm/pkg/criteria/enumor"
	"hcm/pkg/iac/iacstate"
	"hcm/pkg/kit"
	"hcm/pkg/logs"
	toolsjson "hcm/pkg/tools/json"
)

// ProcessRun advances a single iac_run according to its persisted six-stage checkpoint columns.
// It is non-blocking: stages waiting on an active async flow return immediately for the next tick,
// while local transitions (such as plan completion -> apply submission) continue in the same call.
func (o *Orchestrator) ProcessRun(kt *kit.Kit, run *coreiac.Run) error {
	if run == nil || run.ID == "" {
		return fmt.Errorf("process run requires non-empty run_id")
	}

	current := run
	var cachedPlanNodes []plan.PlanNode

	for {
		nextPlanNodes, continueNext, err := o.processStep(kt, current, cachedPlanNodes)
		if err != nil {
			return err
		}
		if !continueNext {
			return nil
		}
		if nextPlanNodes != nil {
			cachedPlanNodes = nextPlanNodes
		}

		reloaded, err := common.LoadRun(kt, o.apiClient.DataService(), run.ID)
		if err != nil {
			return err
		}
		current = reloaded
	}
}

// processStep dispatches one state-machine transition based on run.Phase.
// It returns optional plan nodes to pass to the next step (avoiding duplicate ListTask RPCs),
// whether ProcessRun should reload iac_run and continue immediately, and any error.
func (o *Orchestrator) processStep(kt *kit.Kit, run *coreiac.Run,
	cachedPlanNodes []plan.PlanNode) ([]plan.PlanNode, bool, error) {

	switch run.Phase {
	case enumor.RunPhaseSucceeded, enumor.RunPhaseFailed:
		return nil, false, nil
	case enumor.RunPhasePlanBuilding:
		continueNext, err := o.processPlanBuilding(kt, run)
		return nil, continueNext, err
	case enumor.RunPhasePlanRunning:
		return o.processPlanRunning(kt, run)
	case enumor.RunPhaseApplyBuilding:
		continueNext, err := o.processApplyBuilding(kt, run, cachedPlanNodes)
		return nil, continueNext, err
	case enumor.RunPhaseApplyRunning:
		continueNext, err := o.processApplyRunning(kt, run)
		return nil, continueNext, err
	default:
		return nil, false, fmt.Errorf("unsupported run phase: run_id=%s phase=%s", run.ID, run.Phase)
	}
}

// processPlanBuilding handles runs in plan_building: fails orphan runs without plan_graph,
// completes empty plan graphs directly, or submits the persisted plan graph without rebuilding it.
func (o *Orchestrator) processPlanBuilding(kt *kit.Kit, run *coreiac.Run) (bool, error) {
	// Branch 1: plan_building && plan_graph IS NULL -> orphan record, converge directly to failed.
	if toolsjson.IsNullOrEmpty(run.PlanGraph) {
		reason := fmt.Sprintf("stage=plan run_id=%s interrupted before plan_graph persisted", run.ID)
		return false, common.MarkRunFailed(kt, o.apiClient.DataService(), run.ID, reason)
	}

	if run.PlanFlowID != "" {
		return false, fmt.Errorf("inconsistent plan_building run: run_id=%s plan_flow_id=%s",
			run.ID, run.PlanFlowID)
	}

	// Branch 2: plan_building && plan_graph IS NOT NULL && plan_flow_id == "" -> reuse persisted graph.
	var nodes []plan.PlanNode
	if err := json.Unmarshal(run.PlanGraph, &nodes); err != nil {
		logs.Errorf("process plan_building decode plan_graph failed, run_id: %s, rid: %s", run.ID, kt.Rid)
		reason := fmt.Sprintf("stage=plan run_id=%s decode plan_graph failed", run.ID)
		return false, common.MarkRunFailed(kt, o.apiClient.DataService(), run.ID, reason)
	}

	if len(nodes) == 0 {
		states, err := o.stateMgr.GetRepositoryStates(kt, run.RepoID, nil)
		if err != nil {
			logs.Errorf("process empty plan get states failed, run_id: %s, repo_id: %s, err: %v, rid: %s",
				run.ID, run.RepoID, err, kt.Rid)
			return false, err
		}
		return o.completePlanAndSync(kt, run, nil, nil, states)
	}

	if _, err := o.planDisp.SubmitPlanFlow(kt, run.ID, run.BkBizID, nodes); err != nil {
		return false, err
	}
	return false, nil
}

// processPlanRunning checks the active Plan flow once: activates stuck init flows, waits on
// running flows, fails on flow failure/cancel, or synthesizes plan results on success.
func (o *Orchestrator) processPlanRunning(kt *kit.Kit, run *coreiac.Run) ([]plan.PlanNode, bool, error) {
	if run.PlanFlowID == "" {
		reason := fmt.Sprintf("stage=plan run_id=%s missing plan_flow_id", run.ID)
		return nil, false, common.MarkRunFailed(kt, o.apiClient.DataService(), run.ID, reason)
	}

	// Branch 3: plan_running && plan_flow_id != "" -> single non-blocking GetFlow check.
	flow, err := o.apiClient.TaskServer().GetFlow(kt, run.PlanFlowID)
	if err != nil {
		logs.Errorf("process plan_running get flow failed, run_id: %s, flow_id: %s, err: %v, rid: %s",
			run.ID, run.PlanFlowID, err, kt.Rid)
		return nil, false, err
	}
	if flow == nil {
		return nil, false, fmt.Errorf("plan flow not found: run_id=%s flow_id=%s", run.ID, run.PlanFlowID)
	}

	switch flow.State {
	case enumor.FlowInit:
		if err := common.UpdateFlowInitToPending(kt, o.apiClient.TaskServer(), run.PlanFlowID, true); err != nil {
			logs.Errorf("process plan_running push flow init->pending failed, run_id: %s, flow_id: %s, err: %v, rid: %s",
				run.ID, run.PlanFlowID, err, kt.Rid)
			return nil, false, err
		}
		return nil, false, nil

	case enumor.FlowPending, enumor.FlowScheduled, enumor.FlowRunning:
		return nil, false, nil

	case enumor.FlowFailed, enumor.FlowCancel:
		reason := fmt.Sprintf("stage=plan run_id=%s flow_id=%s state=%s", run.ID, run.PlanFlowID, flow.State)
		if err := o.failPlanStage(kt, run, reason); err != nil {
			return nil, false, err
		}
		return nil, false, nil

	case enumor.FlowSuccess:
		if !toolsjson.IsNullOrEmpty(run.PlanResults) {
			continueNext, err := o.advancePlanCompletedRun(kt, run)
			return nil, continueNext, err
		}

		tasks, err := common.ListAllFlowTasks(kt, o.apiClient.TaskServer(), run.PlanFlowID)
		if err != nil {
			return nil, false, err
		}
		planNodes, err := plan.RestorePlanNodesFromTasks(tasks)
		if err != nil {
			logs.Errorf("process plan_running restore plan nodes failed, run_id: %s, flow_id: %s, err: %v, rid: %s",
				run.ID, run.PlanFlowID, err, kt.Rid)
			reason := fmt.Sprintf("stage=plan run_id=%s flow_id=%s restore plan nodes failed",
				run.ID, run.PlanFlowID)
			return nil, false, o.failPlanStage(kt, run, reason)
		}
		planResults, err := plan.TranslateTaskResults(tasks)
		if err != nil {
			logs.Errorf("process plan_running translate task results failed, run_id: %s, flow_id: %s, err: %v, rid: %s",
				run.ID, run.PlanFlowID, err, kt.Rid)
			reason := fmt.Sprintf("stage=plan run_id=%s flow_id=%s translate task results failed",
				run.ID, run.PlanFlowID)
			return nil, false, o.failPlanStage(kt, run, reason)
		}

		states, err := o.stateMgr.GetRepositoryStates(kt, run.RepoID, nil)
		if err != nil {
			logs.Errorf("process plan_running get states failed, run_id: %s, repo_id: %s, err: %v, rid: %s",
				run.ID, run.RepoID, err, kt.Rid)
			return nil, false, err
		}

		continueNext, err := o.completePlanAndSync(kt, run, planNodes, planResults, states)
		if err != nil {
			return nil, false, err
		}
		if continueNext {
			return planNodes, true, nil
		}
		return nil, false, nil

	default:
		return nil, false, fmt.Errorf("unexpected plan flow state: run_id=%s flow_id=%s state=%s",
			run.ID, run.PlanFlowID, flow.State)
	}
}

// processApplyBuilding handles runs in apply_building: submits an already persisted apply_graph
// directly without rebuilding, or builds the Apply DAG from plan_results + states and submits it.
func (o *Orchestrator) processApplyBuilding(kt *kit.Kit, run *coreiac.Run,
	cachedPlanNodes []plan.PlanNode) (bool, error) {

	dataCli := o.apiClient.DataService()
	if run.ApplyFlowID != "" {
		return false, fmt.Errorf("inconsistent apply_building run: run_id=%s apply_flow_id=%s",
			run.ID, run.ApplyFlowID)
	}

	// Branch 5: apply_building && apply_graph IS NOT NULL && apply_flow_id == "" -> reuse persisted graph.
	if !toolsjson.IsNullOrEmpty(run.ApplyGraph) {
		var applyNodes []apply.ApplyNode
		if err := json.Unmarshal(run.ApplyGraph, &applyNodes); err != nil {
			logs.Errorf("process apply_building decode apply_graph failed, run_id: %s, rid: %s", run.ID, kt.Rid)
			reason := fmt.Sprintf("stage=apply run_id=%s decode apply_graph failed", run.ID)
			return false, common.MarkRunFailed(kt, dataCli, run.ID, reason)
		}
		if _, err := o.applyDisp.SubmitApplyFlow(kt, run.ID, run.BkBizID, applyNodes); err != nil {
			return false, err
		}
		return false, nil
	}

	// Branch 4: apply_building && apply_graph IS NULL -> build Apply DAG and submit.
	if toolsjson.IsNullOrEmpty(run.PlanResults) {
		reason := fmt.Sprintf("stage=apply run_id=%s missing plan_results", run.ID)
		return false, common.MarkRunFailed(kt, dataCli, run.ID, reason)
	}
	var planRecords []plan.PlanRecord
	if err := json.Unmarshal(run.PlanResults, &planRecords); err != nil {
		logs.Errorf("process apply_building decode plan_results failed, run_id: %s, rid: %s", run.ID, kt.Rid)
		reason := fmt.Sprintf("stage=apply run_id=%s decode plan_results failed", run.ID)
		return false, common.MarkRunFailed(kt, dataCli, run.ID, reason)
	}

	var planNodes []plan.PlanNode
	if cachedPlanNodes != nil {
		planNodes = cachedPlanNodes
	} else if run.PlanFlowID != "" {
		tasks, err := common.ListAllFlowTasks(kt, o.apiClient.TaskServer(), run.PlanFlowID)
		if err != nil {
			return false, err
		}
		planNodes, err = plan.RestorePlanNodesFromTasks(tasks)
		if err != nil {
			logs.Errorf("process apply_building restore plan nodes failed, run_id: %s, flow_id: %s, err: %v, rid: %s",
				run.ID, run.PlanFlowID, err, kt.Rid)
			reason := fmt.Sprintf("stage=apply run_id=%s flow_id=%s restore plan nodes failed",
				run.ID, run.PlanFlowID)
			return false, common.MarkRunFailed(kt, dataCli, run.ID, reason)
		}
	}

	states, err := o.stateMgr.GetRepositoryStates(kt, run.RepoID, nil)
	if err != nil {
		logs.Errorf("process apply_building get states failed, run_id: %s, repo_id: %s, err: %v, rid: %s",
			run.ID, run.RepoID, err, kt.Rid)
		return false, err
	}

	applyNodes, err := apply.BuildApplyGraph(kt, apply.ApplyBuildInput{
		RunID:       run.ID,
		PlanNodes:   planNodes,
		PlanRecords: planRecords,
		States:      states,
	})
	if err != nil {
		logs.Errorf("process apply_building build apply graph failed, run_id: %s, err: %v, rid: %s",
			run.ID, err, kt.Rid)
		return false, common.MarkRunFailed(kt, dataCli, run.ID, err.Error())
	}

	if _, err := o.applyDisp.SubmitApplyFlow(kt, run.ID, run.BkBizID, applyNodes); err != nil {
		return false, err
	}
	return false, nil
}

// processApplyRunning checks the active Apply flow once and converges task_management and iac_run
// to their terminal state on completion (never rolling back iac_state on failure).
func (o *Orchestrator) processApplyRunning(kt *kit.Kit, run *coreiac.Run) (bool, error) {
	dataCli := o.apiClient.DataService()
	if run.ApplyFlowID == "" {
		reason := fmt.Sprintf("stage=apply run_id=%s missing apply_flow_id", run.ID)
		return false, common.MarkRunFailed(kt, dataCli, run.ID, reason)
	}

	// Branch 6: apply_running && apply_flow_id != "" -> single non-blocking GetFlow check.
	flow, err := o.apiClient.TaskServer().GetFlow(kt, run.ApplyFlowID)
	if err != nil {
		logs.Errorf("process apply_running get flow failed, run_id: %s, flow_id: %s, err: %v, rid: %s",
			run.ID, run.ApplyFlowID, err, kt.Rid)
		return false, err
	}
	if flow == nil {
		return false, fmt.Errorf("apply flow not found: run_id=%s flow_id=%s", run.ID, run.ApplyFlowID)
	}

	switch flow.State {
	case enumor.FlowInit:
		if err := common.UpdateFlowInitToPending(kt, o.apiClient.TaskServer(), run.ApplyFlowID, true); err != nil {
			logs.Errorf("process apply_running push flow init->pending failed, run_id: %s, flow_id: %s, err: %v, rid: %s",
				run.ID, run.ApplyFlowID, err, kt.Rid)
			return false, err
		}
		return false, nil

	case enumor.FlowPending, enumor.FlowScheduled, enumor.FlowRunning:
		return false, nil

	case enumor.FlowSuccess:
		if err := common.UpdateTaskManagementState(kt, dataCli, run.ApplyTaskManagementID,
			enumor.TaskManagementSuccess); err != nil {
			return false, err
		}
		if err := common.UpdateRunPhase(kt, dataCli, run.ID, enumor.RunPhaseSucceeded); err != nil {
			return false, err
		}
		return false, nil

	case enumor.FlowFailed, enumor.FlowCancel:
		// Never rollback or modify iac_state on apply failure; only mark task_management and iac_run failed.
		reason := fmt.Sprintf("stage=apply run_id=%s flow_id=%s state=%s", run.ID, run.ApplyFlowID, flow.State)
		if err := common.UpdateTaskManagementState(kt, dataCli, run.ApplyTaskManagementID,
			enumor.TaskManagementFailed); err != nil {
			return false, err
		}
		if err := common.MarkRunFailed(kt, dataCli, run.ID, reason); err != nil {
			return false, err
		}
		return false, nil

	default:
		return false, fmt.Errorf("unexpected apply flow state: run_id=%s flow_id=%s state=%s",
			run.ID, run.ApplyFlowID, flow.State)
	}
}

// completePlanAndSync runs Plan synthesis via CompletePlan and syncs plan_task_mgmt_id state.
// Returns true when run.Mode is plan_and_apply so ProcessRun continues directly into apply_building.
func (o *Orchestrator) completePlanAndSync(kt *kit.Kit, run *coreiac.Run, nodes []plan.PlanNode,
	results map[string]plan.PlanTaskResult, states []*iacstate.StateRecord) (bool, error) {

	dataCli := o.apiClient.DataService()
	err := o.planDisp.CompletePlan(kt, run, nodes, results, states)
	if err != nil {
		// Distinguish deterministic synthesis failure (iac_run already marked failed by CompletePlan)
		// from transient UpdateRun RPC failure so task_management is only marked failed on terminal failure.
		updated, loadErr := common.LoadRun(kt, dataCli, run.ID)
		if loadErr == nil && updated.Phase == enumor.RunPhaseFailed {
			if syncErr := common.UpdateTaskManagementState(kt, dataCli, run.PlanTaskManagementID,
				enumor.TaskManagementFailed); syncErr != nil {
				return false, syncErr
			}
			return false, nil
		}
		return false, err
	}

	if syncErr := common.UpdateTaskManagementState(kt, dataCli, run.PlanTaskManagementID,
		enumor.TaskManagementSuccess); syncErr != nil {
		logs.Errorf("update plan task management success failed after complete plan, run_id: %s, task_id: %s, err: %v, rid: %s",
			run.ID, run.PlanTaskManagementID, syncErr, kt.Rid)
	}
	return run.Mode == enumor.RunModePlanAndApply, nil
}

// advancePlanCompletedRun recovers a run whose plan_results is already persisted while phase
// stayed in plan_running, syncing plan_task_mgmt_id and advancing phase according to run.Mode.
func (o *Orchestrator) advancePlanCompletedRun(kt *kit.Kit, run *coreiac.Run) (bool, error) {
	dataCli := o.apiClient.DataService()
	if err := common.UpdateTaskManagementState(kt, dataCli, run.PlanTaskManagementID,
		enumor.TaskManagementSuccess); err != nil {
		return false, err
	}
	switch run.Mode {
	case enumor.RunModePlanOnly:
		return false, common.UpdateRunPhase(kt, dataCli, run.ID, enumor.RunPhaseSucceeded)
	case enumor.RunModePlanAndApply:
		if err := common.UpdateRunPhase(kt, dataCli, run.ID, enumor.RunPhaseApplyBuilding); err != nil {
			return false, err
		}
		return true, nil
	default:
		reason := fmt.Sprintf("stage=plan run_id=%s unsupported mode=%s", run.ID, run.Mode)
		return false, common.MarkRunFailed(kt, dataCli, run.ID, reason)
	}
}

// failPlanStage marks both plan_task_mgmt_id and iac_run as failed.
func (o *Orchestrator) failPlanStage(kt *kit.Kit, run *coreiac.Run, reason string) error {
	dataCli := o.apiClient.DataService()
	if err := common.UpdateTaskManagementState(kt, dataCli, run.PlanTaskManagementID,
		enumor.TaskManagementFailed); err != nil {
		return err
	}
	return common.MarkRunFailed(kt, dataCli, run.ID, reason)
}
