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

// Package common holds shared errors and the flow submission pipeline used by both the plan and
// apply orchestrator subpackages.
package common

import (
	"encoding/json"
	"fmt"

	"hcm/pkg/api/core"
	coreiac "hcm/pkg/api/core/iac"
	iacapi "hcm/pkg/api/data-service/iac"
	taskapi "hcm/pkg/api/data-service/task"
	apits "hcm/pkg/api/task-server"
	"hcm/pkg/async/action"
	"hcm/pkg/async/backend"
	"hcm/pkg/async/producer"
	"hcm/pkg/client"
	dataservice "hcm/pkg/client/data-service"
	tsclient "hcm/pkg/client/task-server"
	"hcm/pkg/criteria/constant"
	"hcm/pkg/criteria/enumor"
	"hcm/pkg/criteria/errf"
	"hcm/pkg/dal/dao/tools"
	"hcm/pkg/kit"
	"hcm/pkg/logs"
	"hcm/pkg/tools/slice"
)

// FlowSubmitter encapsulates the shared submission pipeline used by both plan and apply
// dispatchers to persist graph snapshots, create task_management / task_detail / async_flow
// records in a deterministic order, handle idempotent retries, and roll back safely on failure.
type FlowSubmitter struct {
	dataCli *dataservice.Client
	taskCli *tsclient.Client
}

// NewFlowSubmitter builds a FlowSubmitter from the iac-server API client set.
func NewFlowSubmitter(apiClient *client.ClientSet) FlowSubmitter {
	if apiClient == nil {
		return FlowSubmitter{}
	}
	return FlowSubmitter{
		dataCli: apiClient.DataService(),
		taskCli: apiClient.TaskServer(),
	}
}

// HasClients reports whether both data-service and task-server clients are initialized.
func (s *FlowSubmitter) HasClients() bool {
	return s != nil && s.dataCli != nil && s.taskCli != nil
}

// FlowSubmitResult holds the IDs created (or reconciled on idempotent retry) by Submit.
// Both fields are empty when the submitted graph has no nodes.
type FlowSubmitResult struct {
	TaskManagementID string
	FlowID           string
}

// FlowNodeSpec is the stage-agnostic representation of a single DAG node passed into FlowSubmitter.
type FlowNodeSpec struct {
	ID          string                    // monotonic flow-local action ID ("1", "2", ...), mapped to async_flow_task.action_id
	DependOn    []string                  // direct predecessor action IDs, mapped to CustomFlowTask.DependOn
	DetailParam any                       // stage-specific payload written to task_detail.param
	TaskParam   func(detailID string) any // builds CustomFlowTask.Params once task_detail.id is allocated
}

// FlowSubmitSpec parameterizes stage-specific enums, run-phase boundaries, and iac_run field
// mappings so plan and apply share the exact same submission and recovery state machine.
type FlowSubmitSpec struct {
	Stage         string               // stage label for logs and error messages ("plan" or "apply")
	TaskOp        enumor.TaskOperation // task_management / task_detail operation enum
	FlowName      enumor.FlowName      // async_flow.name enum
	ActionName    enumor.ActionName    // async_flow_task.action_name enum
	BuildingPhase enumor.RunPhase      // iac_run.phase while the graph is being persisted and submitted
	RunningPhase  enumor.RunPhase      // iac_run.phase once the flow ID is persisted and ready to run

	// GetFlowID reads this stage's persisted flow ID (PlanFlowID or ApplyFlowID) from iac_run.
	GetFlowID func(run *coreiac.Run) string
	// GetTaskManagementID reads this stage's persisted task_management ID from iac_run.
	GetTaskManagementID func(run *coreiac.Run) string
	// IsEmptyCompleted reports whether an empty-graph submission for this stage has already been
	// persisted on iac_run, allowing empty retries to return immediately without redundant writes.
	IsEmptyCompleted func(run *coreiac.Run) bool
	// BuildSaveGraphField builds the iac_run update that persists the graph snapshot in BuildingPhase.
	BuildSaveGraphField func(runID string, raw json.RawMessage) iacapi.IacRunUpdateField
	// BuildEmptyField builds the single iac_run update used when the graph has zero nodes.
	BuildEmptyField func(runID string) iacapi.IacRunUpdateField
	// BuildTaskIDField builds the iac_run update that records the created task_management.id.
	BuildTaskIDField func(runID, taskID string) iacapi.IacRunUpdateField
	// BuildRunningField builds the iac_run update that binds flow_id, advances phase to RunningPhase,
	// and clears the large graph snapshot column to "[]".
	BuildRunningField func(runID, flowID string) iacapi.IacRunUpdateField
}

// Submit executes the 9-step submission boundary:
//  0. Validate arguments and load iac_run for idempotency / leftover cleanup.
//  1. Empty graph: update iac_run once and return without creating task_management or async_flow.
//  2. Persist the serialized DAG snapshot on iac_run in BuildingPhase.
//  3. Create task_management (if this fails, iac_run stays in BuildingPhase for upper-layer retry).
//  4. Batch-create task_detail rows (1:1 index alignment with nodes).
//  5. Record task_management.id on iac_run.
//  6. Create the async custom flow in init state (IsInitState=true, not scheduled yet).
//  7. Bind flow_id onto task_management and batch-update task_detail rows with flow_id + action_id.
//  8. Advance iac_run to RunningPhase, persist flow_id, and clear the graph snapshot to "[]".
//  9. CAS async_flow from init to pending so task-server starts scheduling it.
func (s *FlowSubmitter) Submit(kt *kit.Kit, runID string, bkBizID int64, rawGraph json.RawMessage,
	nodes []FlowNodeSpec, spec FlowSubmitSpec) (*FlowSubmitResult, error) {

	if err := s.validateSubmitArgs(runID, bkBizID, spec.Stage); err != nil {
		logs.Errorf("submit %s flow invalid args, run_id: %s, bk_biz_id: %d, err: %v, rid: %s",
			spec.Stage, runID, bkBizID, err, kt.Rid)
		return nil, err
	}

	run, err := LoadRun(kt, s.dataCli, runID)
	if err != nil {
		logs.Errorf("submit %s flow load iac_run failed, run_id: %s, err: %v, rid: %s",
			spec.Stage, runID, err, kt.Rid)
		return nil, err
	}

	if len(nodes) == 0 {
		return s.submitEmpty(kt, run, spec)
	}

	res, done, err := s.prepareNonEmptySubmit(kt, run, spec)
	if err != nil {
		logs.Errorf("submit %s flow idempotency check failed, run_id: %s, err: %v, rid: %s",
			spec.Stage, runID, err, kt.Rid)
		return nil, err
	}
	if done {
		return res, nil
	}

	if err := s.UpdateRun(kt, spec.BuildSaveGraphField(runID, rawGraph)); err != nil {
		logs.Errorf("submit %s flow save graph failed, run_id: %s, err: %v, rid: %s",
			spec.Stage, runID, err, kt.Rid)
		return nil, err
	}

	taskID, err := s.createTaskManagement(kt, bkBizID, spec.TaskOp)
	if err != nil {
		// Keep iac_run in building phase so upper-layer retry can resume from this checkpoint.
		logs.Errorf("submit %s flow create task management failed, run_id: %s, err: %v, rid: %s",
			spec.Stage, runID, err, kt.Rid)
		return nil, err
	}

	detailIDs, err := s.createTaskDetails(kt, bkBizID, taskID, spec.TaskOp, nodes)
	if err != nil {
		logs.Errorf("submit %s flow create task details failed, run_id: %s, task_id: %s, err: %v, rid: %s",
			spec.Stage, runID, taskID, err, kt.Rid)
		return nil, s.failSubmit(kt, runID, taskID, "", err)
	}

	if err := s.UpdateRun(kt, spec.BuildTaskIDField(runID, taskID)); err != nil {
		logs.Errorf("submit %s flow save task management id failed, run_id: %s, task_id: %s, err: %v, rid: %s",
			spec.Stage, runID, taskID, err, kt.Rid)
		return nil, s.failSubmit(kt, runID, taskID, "", err)
	}

	flowID, err := s.createCustomFlow(kt, spec.FlowName, spec.ActionName, nodes, detailIDs)
	if err != nil {
		logs.Errorf("submit %s flow create custom flow failed, run_id: %s, task_id: %s, err: %v, rid: %s",
			spec.Stage, runID, taskID, err, kt.Rid)
		return nil, s.failSubmit(kt, runID, taskID, "", err)
	}

	if err := s.bindFlow(kt, taskID, flowID, nodes, detailIDs); err != nil {
		logs.Errorf("submit %s flow bind flow failed, run_id: %s, task_id: %s, flow_id: %s, err: %v, rid: %s",
			spec.Stage, runID, taskID, flowID, err, kt.Rid)
		return nil, s.failSubmit(kt, runID, taskID, flowID, err)
	}

	if err := s.UpdateRun(kt, spec.BuildRunningField(runID, flowID)); err != nil {
		logs.Errorf("submit %s flow mark running failed, run_id: %s, task_id: %s, flow_id: %s, err: %v, rid: %s",
			spec.Stage, runID, taskID, flowID, err, kt.Rid)
		return nil, s.failSubmit(kt, runID, taskID, flowID, err)
	}

	if err := s.pendingFlow(kt, flowID); err != nil {
		logs.Errorf("submit %s flow pending flow failed, run_id: %s, task_id: %s, flow_id: %s, err: %v, rid: %s",
			spec.Stage, runID, taskID, flowID, err, kt.Rid)
		return nil, s.failSubmit(kt, runID, taskID, flowID, err)
	}

	return &FlowSubmitResult{TaskManagementID: taskID, FlowID: flowID}, nil
}

// UpdateRun updates a single iac_run row in data-service.
func (s *FlowSubmitter) UpdateRun(kt *kit.Kit, field iacapi.IacRunUpdateField) error {
	return s.dataCli.Global.IacRun.Update(kt, &iacapi.IacRunBatchUpdateReq{Items: []iacapi.IacRunUpdateField{field}})
}

// MarkRunFailed updates iac_run to failed with cause.Error() as reason, returning cause unchanged
// when the update succeeds.
func (s *FlowSubmitter) MarkRunFailed(kt *kit.Kit, runID string, cause error) error {
	if err := MarkRunFailed(kt, s.dataCli, runID, cause.Error()); err != nil {
		return fmt.Errorf("mark iac_run failed: %v: %w", err, cause)
	}
	return cause
}

func (s *FlowSubmitter) validateSubmitArgs(runID string, bkBizID int64, stage string) error {
	if !s.HasClients() {
		return fmt.Errorf("%s dispatcher client is not initialized", stage)
	}
	if runID == "" {
		return fmt.Errorf("%s flow submit requires run id", stage)
	}
	if bkBizID <= 0 {
		return fmt.Errorf("%s flow submit requires positive bk_biz_id", stage)
	}
	return nil
}

// submitEmpty handles a zero-node graph in a single iac_run update (or returns immediately on retry).
func (s *FlowSubmitter) submitEmpty(kt *kit.Kit, run *coreiac.Run, spec FlowSubmitSpec) (*FlowSubmitResult, error) {
	if spec.IsEmptyCompleted(run) {
		return &FlowSubmitResult{}, nil
	}
	if run.Phase == enumor.RunPhaseFailed || run.Phase == enumor.RunPhaseSucceeded {
		err := fmt.Errorf("iac_run is already in terminal phase: run_id=%s phase=%s", run.ID, run.Phase)
		logs.Errorf("submit %s flow empty graph rejected, run_id: %s, phase: %s, err: %v, rid: %s",
			spec.Stage, run.ID, run.Phase, err, kt.Rid)
		return nil, err
	}
	if run.Phase != "" && run.Phase != spec.BuildingPhase {
		err := fmt.Errorf("unexpected iac_run phase for empty %s graph: run_id=%s phase=%s",
			spec.Stage, run.ID, run.Phase)
		logs.Errorf("submit %s flow empty graph rejected, run_id: %s, phase: %s, err: %v, rid: %s",
			spec.Stage, run.ID, run.Phase, err, kt.Rid)
		return nil, err
	}
	if err := s.UpdateRun(kt, spec.BuildEmptyField(run.ID)); err != nil {
		logs.Errorf("submit %s flow update empty graph failed, run_id: %s, err: %v, rid: %s",
			spec.Stage, run.ID, err, kt.Rid)
		return nil, err
	}
	return &FlowSubmitResult{}, nil
}

// prepareNonEmptySubmit reconciles retries before creating new task_management or async_flow records:
//   - Terminal phases (failed / succeeded) are rejected so completed runs are never overwritten.
//   - If this stage already persisted a flow_id in RunningPhase, retry CAS FlowInit -> FlowPending;
//     errf.RecordNotUpdate indicates the flow has already left init state and can be returned as-is.
//   - If no flow_id is persisted yet but a leftover task_management_id exists from an interrupted
//     prior attempt, cleanupLeftoverTask cancels it (guarded by CAS init->cancel) before rebuilding.
func (s *FlowSubmitter) prepareNonEmptySubmit(kt *kit.Kit, run *coreiac.Run, spec FlowSubmitSpec) (
	*FlowSubmitResult, bool, error) {

	if run.Phase == enumor.RunPhaseFailed || run.Phase == enumor.RunPhaseSucceeded {
		err := fmt.Errorf("iac_run is already in terminal phase: run_id=%s phase=%s", run.ID, run.Phase)
		logs.Errorf("prepare %s flow submit rejected, run_id: %s, phase: %s, err: %v, rid: %s",
			spec.Stage, run.ID, run.Phase, err, kt.Rid)
		return nil, false, err
	}

	existingFlowID := spec.GetFlowID(run)
	existingTaskID := spec.GetTaskManagementID(run)
	if existingFlowID != "" {
		if run.Phase != spec.RunningPhase {
			err := fmt.Errorf("unexpected iac_run phase with existing %s flow: run_id=%s phase=%s flow_id=%s",
				spec.Stage, run.ID, run.Phase, existingFlowID)
			logs.Errorf("prepare %s flow submit rejected, run_id: %s, phase: %s, flow_id: %s, err: %v, rid: %s",
				spec.Stage, run.ID, run.Phase, existingFlowID, err, kt.Rid)
			return nil, false, err
		}
		// A prior attempt may have crashed between step 8 (persisting flow_id on iac_run) and step 9
		// (activating the flow), leaving the flow stuck in init. Retry CAS init->pending here and
		// ignore RecordNotUpdate, which means the flow has already advanced past init.
		if err := UpdateFlowInitToPending(kt, s.taskCli, existingFlowID, true); err != nil {
			logs.Errorf("update existing %s flow init to pending failed, run_id: %s, flow_id: %s, err: %v, rid: %s",
				spec.Stage, run.ID, existingFlowID, err, kt.Rid)
			return nil, false, err
		}
		return &FlowSubmitResult{TaskManagementID: existingTaskID, FlowID: existingFlowID}, true, nil
	}

	if run.Phase != "" && run.Phase != spec.BuildingPhase {
		err := fmt.Errorf("unexpected iac_run phase for %s submit: run_id=%s phase=%s",
			spec.Stage, run.ID, run.Phase)
		logs.Errorf("prepare %s flow submit rejected, run_id: %s, phase: %s, err: %v, rid: %s",
			spec.Stage, run.ID, run.Phase, err, kt.Rid)
		return nil, false, err
	}

	if existingTaskID != "" {
		if err := s.cleanupLeftoverTask(kt, existingTaskID); err != nil {
			logs.Errorf("cleanup leftover %s task management failed, run_id: %s, task_id: %s, err: %v, rid: %s",
				spec.Stage, run.ID, existingTaskID, err, kt.Rid)
			return nil, false, err
		}
	}
	return nil, false, nil
}

// cleanupLeftoverTask cancels an unfinished task_management left by an interrupted prior attempt
// (e.g. process exit between step 5 and step 8). Any init flow already bound to that task must be
// CAS-canceled first; if CAS fails, we abort so we never create a duplicate active flow.
func (s *FlowSubmitter) cleanupLeftoverTask(kt *kit.Kit, taskID string) error {
	req := &core.ListReq{
		Filter: tools.EqualExpression("id", taskID),
		Page:   core.NewDefaultBasePage(),
	}
	resp, err := s.dataCli.Global.TaskManagement.List(kt, req)
	if err != nil {
		logs.Errorf("list leftover task management failed, task_id: %s, err: %v, rid: %s", taskID, err, kt.Rid)
		return fmt.Errorf("list leftover task management failed: task_id=%s: %w", taskID, err)
	}
	if resp == nil || len(resp.Details) == 0 {
		return nil
	}
	mgmt := resp.Details[0]
	if mgmt.State != enumor.TaskManagementRunning {
		return nil
	}
	for _, oldFlowID := range mgmt.FlowIDs {
		if oldFlowID == "" {
			continue
		}
		if err := s.cancelInitFlow(kt, oldFlowID); err != nil {
			logs.Errorf("cancel leftover init flow failed, task_id: %s, flow_id: %s, err: %v, rid: %s",
				taskID, oldFlowID, err, kt.Rid)
			return fmt.Errorf("cancel leftover init flow failed: task_id=%s flow_id=%s: %w",
				taskID, oldFlowID, err)
		}
	}
	if err := s.dataCli.Global.TaskManagement.Cancel(kt, &taskapi.CancelReq{IDs: []string{taskID}}); err != nil {
		logs.Errorf("cancel leftover task management failed, task_id: %s, err: %v, rid: %s", taskID, err, kt.Rid)
		return fmt.Errorf("cancel leftover task management failed: task_id=%s: %w", taskID, err)
	}
	return nil
}

func (s *FlowSubmitter) createTaskManagement(kt *kit.Kit, bkBizID int64,
	op enumor.TaskOperation) (string, error) {

	req := &taskapi.CreateManagementReq{Items: []taskapi.CreateManagementField{{
		BkBizID:    bkBizID,
		Source:     enumor.TaskManagementSourceAPI.RefineByRequestSource(kt.RequestSource),
		Vendors:    []enumor.Vendor{},
		AccountIDs: []string{},
		Resource:   enumor.TaskManagementResIac,
		State:      enumor.TaskManagementRunning,
		Operations: []enumor.TaskOperation{op},
	}}}
	result, err := s.dataCli.Global.TaskManagement.Create(kt, req)
	if err != nil {
		logs.Errorf("create task management failed, bk_biz_id: %d, err: %v, rid: %s", bkBizID, err, kt.Rid)
		return "", err
	}
	if result == nil || len(result.IDs) == 0 || result.IDs[0] == "" {
		err := fmt.Errorf("create task management returned empty id")
		logs.Errorf("create task management failed, bk_biz_id: %d, err: %v, rid: %s", bkBizID, err, kt.Rid)
		return "", err
	}
	return result.IDs[0], nil
}

// createTaskDetails creates one init-state task_detail per node in batches of BatchOperationMaxLimit.
// Returned IDs preserve the exact index order of nodes so detailIDs[i] corresponds to nodes[i].
func (s *FlowSubmitter) createTaskDetails(kt *kit.Kit, bkBizID int64, taskID string,
	op enumor.TaskOperation, nodes []FlowNodeSpec) ([]string, error) {

	items := make([]taskapi.CreateDetailField, 0, len(nodes))
	for _, node := range nodes {
		items = append(items, taskapi.CreateDetailField{
			BkBizID:          bkBizID,
			TaskManagementID: taskID,
			Operation:        op,
			State:            enumor.TaskDetailInit,
			Param:            node.DetailParam,
		})
	}

	ids := make([]string, 0, len(items))
	createReq := new(taskapi.CreateDetailReq)
	for _, part := range slice.Split(items, constant.BatchOperationMaxLimit) {
		createReq.Items = part
		result, err := s.dataCli.Global.TaskDetail.Create(kt, createReq)
		if err != nil {
			logs.Errorf("create task detail failed, task_id: %s, err: %v, rid: %s", taskID, err, kt.Rid)
			return nil, err
		}
		if result == nil {
			return nil, fmt.Errorf("create task detail returned empty result")
		}
		ids = append(ids, result.IDs...)
	}
	if len(ids) != len(items) {
		return nil, fmt.Errorf("create task detail count mismatch: want %d got %d", len(items), len(ids))
	}
	return ids, nil
}

// createCustomFlow submits the DAG as an init-state custom flow so tasks cannot be scheduled
// until task_management, task_detail, and iac_run all reference the new flow_id.
func (s *FlowSubmitter) createCustomFlow(kt *kit.Kit, flowName enumor.FlowName, actionName enumor.ActionName,
	nodes []FlowNodeSpec, detailIDs []string) (string, error) {

	tasks := make([]apits.CustomFlowTask, 0, len(nodes))
	for i, node := range nodes {
		deps := slice.Map(node.DependOn, func(id string) action.ActIDType {
			return action.ActIDType(id)
		})
		tasks = append(tasks, apits.CustomFlowTask{
			ActionID:   action.ActIDType(node.ID),
			ActionName: actionName,
			DependOn:   deps,
			Params:     node.TaskParam(detailIDs[i]),
		})
	}
	req := &apits.AddCustomFlowReq{
		Name:        flowName,
		Tasks:       tasks,
		IsInitState: true,
	}
	result, err := s.taskCli.CreateCustomFlow(kt, req)
	if err != nil {
		logs.Errorf("create custom flow failed, flow_name: %s, err: %v, rid: %s", flowName, err, kt.Rid)
		return "", err
	}
	if result == nil || result.ID == "" {
		return "", fmt.Errorf("create custom flow returned empty id")
	}
	return result.ID, nil
}

// bindFlow writes flow_id onto task_management and batch-updates task_detail with flow_id and action_id.
func (s *FlowSubmitter) bindFlow(kt *kit.Kit, taskID, flowID string, nodes []FlowNodeSpec, detailIDs []string) error {
	mgmtReq := &taskapi.UpdateManagementReq{Items: []taskapi.UpdateTaskManagementField{{
		ID:      taskID,
		FlowIDs: []string{flowID},
	}}}
	if err := s.dataCli.Global.TaskManagement.Update(kt, mgmtReq); err != nil {
		logs.Errorf("update task management flow failed, task_id: %s, flow_id: %s, err: %v, rid: %s",
			taskID, flowID, err, kt.Rid)
		return err
	}

	updates := make([]taskapi.UpdateTaskDetailField, 0, len(nodes))
	for i, node := range nodes {
		updates = append(updates, taskapi.UpdateTaskDetailField{
			ID:            detailIDs[i],
			FlowID:        flowID,
			TaskActionIDs: []string{node.ID},
		})
	}
	updateReq := new(taskapi.UpdateDetailReq)
	for _, part := range slice.Split(updates, constant.BatchOperationMaxLimit) {
		updateReq.Items = part
		if err := s.dataCli.Global.TaskDetail.Update(kt, updateReq); err != nil {
			logs.Errorf("update task detail flow failed, task_id: %s, flow_id: %s, err: %v, rid: %s",
				taskID, flowID, err, kt.Rid)
			return err
		}
	}
	return nil
}

// UpdateFlowInitToPending transitions a flow from FlowInit to FlowPending via CAS.
// When ignoreNotUpdated is true, errf.RecordNotUpdate is treated as nil because the flow has
// already left init state.
func UpdateFlowInitToPending(kt *kit.Kit, taskCli *tsclient.Client, flowID string, ignoreNotUpdated bool) error {
	if taskCli == nil {
		return fmt.Errorf("task-server client is not initialized")
	}
	if flowID == "" {
		return fmt.Errorf("flow_id is required to update flow state")
	}
	req := &producer.UpdateCustomFlowStateOption{FlowInfos: []backend.UpdateFlowInfo{{
		ID:     flowID,
		Source: enumor.FlowInit,
		Target: enumor.FlowPending,
	}}}
	err := taskCli.UpdateCustomFlowState(kt, req)
	if ignoreNotUpdated && err != nil && errf.Error(err).Code == errf.RecordNotUpdate {
		return nil
	}
	return err
}

// pendingFlow transitions the flow from init to pending via CAS to trigger scheduling.
func (s *FlowSubmitter) pendingFlow(kt *kit.Kit, flowID string) error {
	return UpdateFlowInitToPending(kt, s.taskCli, flowID, false)
}

// cancelInitFlow transitions an unstarted init flow to cancel via CAS so it can never be scheduled.
func (s *FlowSubmitter) cancelInitFlow(kt *kit.Kit, flowID string) error {
	req := &producer.UpdateCustomFlowStateOption{FlowInfos: []backend.UpdateFlowInfo{{
		ID:     flowID,
		Source: enumor.FlowInit,
		Target: enumor.FlowCancel,
	}}}
	return s.taskCli.UpdateCustomFlowState(kt, req)
}

// failSubmit rolls back an in-progress submission using CAS FlowInit -> FlowCancel as the guard.
// If the flow has already advanced past init (e.g. pendingFlow timed out after succeeding on
// task-server) or task-server is unreachable, CAS fails and we skip canceling task_management and
// marking iac_run failed so an active flow can converge on its own.
func (s *FlowSubmitter) failSubmit(kt *kit.Kit, runID, taskID, flowID string, cause error) error {
	if flowID != "" {
		if err := s.cancelInitFlow(kt, flowID); err != nil {
			logs.Errorf("cancel init flow failed, skip cancel task management and mark run failed, "+
				"run_id: %s, task_id: %s, flow_id: %s, err: %v, rid: %s",
				runID, taskID, flowID, err, kt.Rid)
			return cause
		}
	}
	if taskID != "" {
		if err := s.dataCli.Global.TaskManagement.Cancel(kt, &taskapi.CancelReq{IDs: []string{taskID}}); err != nil {
			logs.Errorf("cancel task management failed, run_id: %s, task_id: %s, flow_id: %s, err: %v, rid: %s",
				runID, taskID, flowID, err, kt.Rid)
		}
	}
	return s.MarkRunFailed(kt, runID, cause)
}
