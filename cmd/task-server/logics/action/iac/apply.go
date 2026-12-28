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

package actioniac

import (
	"errors"
	"fmt"
	"strings"

	actcli "hcm/cmd/task-server/logics/action/cli"
	actionflow "hcm/cmd/task-server/logics/flow"
	coreplugin "hcm/pkg/api/core/plugin"
	proto "hcm/pkg/api/hc-service/iac-plugin"
	taskserver "hcm/pkg/api/task-server"
	"hcm/pkg/async/action"
	"hcm/pkg/async/action/run"
	"hcm/pkg/criteria/enumor"
	"hcm/pkg/criteria/errf"
	"hcm/pkg/iac/iacstate"
	"hcm/pkg/iacparser"
	"hcm/pkg/kit"
	"hcm/pkg/logs"
	cvt "hcm/pkg/tools/converter"
)

var (
	_ action.Action          = ActionIaCApplyNode{}
	_ action.ParameterAction = ActionIaCApplyNode{}
	_ action.CancelAction    = ActionIaCApplyNode{}
)

// ActionIaCApplyNode 执行单个 IaC Apply 节点，支持同步执行、异步挂起轮询和取消时停止远端任务。
type ActionIaCApplyNode struct {
	stateMgr *iacstate.StateManager
}

// NewActionIaCApplyNode 创建 IaC Apply 节点 Action 并初始化复用的 StateManager。
func NewActionIaCApplyNode() ActionIaCApplyNode {
	mgr, err := iacstate.NewStateManager(actcli.GetDataService())
	if err != nil {
		panic(fmt.Sprintf("new iac state manager failed, err: %v", err))
	}
	return ActionIaCApplyNode{stateMgr: mgr}
}

// Name 返回 Action 名称。
func (a ActionIaCApplyNode) Name() enumor.ActionName {
	return enumor.ActionIaCApplyNode
}

// ParameterNew 返回 Apply 节点任务参数结构。
func (a ActionIaCApplyNode) ParameterNew() any {
	return new(taskserver.ApplyNodeTaskParam)
}

// Run 执行单个 IaC Apply 节点；若存在历史检查点则恢复异步轮询，否则发起首次执行。
func (a ActionIaCApplyNode) Run(execKit run.ExecuteKit, rawParams any) (any, error) {
	kt := execKit.Kit()
	param, ok := rawParams.(*taskserver.ApplyNodeTaskParam)
	if !ok || param == nil {
		return nil, errf.New(errf.InvalidParameter, "params type mismatch")
	}
	if strings.TrimSpace(kt.TenantID) == "" {
		return nil, errf.New(errf.InvalidParameter, "tenant_id is required")
	}
	if err := param.Validate(); err != nil {
		if strings.TrimSpace(param.TaskDetailID) != "" {
			_ = failApplyNode(kt, param, err, nil)
		}
		return nil, err
	}

	// 如果 result 里已经有 apply_id，说明是异步挂起重入或重启恢复，直接去查进度，不再重复提单和更新 running。
	ckpt, err := parseApplyCheckpoint(execKit.PrevResult())
	if err != nil {
		return &taskserver.ApplyTaskResult{}, failApplyNode(kt, param, err, nil)
	}
	if ckpt.ApplyID != "" {
		return a.resumeAsyncApply(kt, execKit.FlowID(), param, ckpt)
	}

	if err = actionflow.BatchUpdateTaskDetailState(kt, []string{param.TaskDetailID},
		enumor.TaskDetailRunning); err != nil {
		return &taskserver.ApplyTaskResult{}, failApplyNode(kt, param, err, nil)
	}
	return a.executeFirstApplyAttempt(kt, execKit.FlowID(), param)
}

func (a ActionIaCApplyNode) executeFirstApplyAttempt(kt *kit.Kit, flowID string,
	param *taskserver.ApplyNodeTaskParam) (any, error) {

	switch param.Op {
	case enumor.ApplyOpForget:
		return a.executeForgetNode(kt, flowID, param)
	case enumor.ApplyOpDestroy:
		return a.executeDestroyNode(kt, flowID, param)
	case enumor.ApplyOpApply:
		return a.executeApplyOpNode(kt, flowID, param)
	default:
		err := errf.Newf(errf.InvalidParameter, "unsupported apply op: %s", param.Op)
		return &taskserver.ApplyTaskResult{}, failApplyNode(kt, param, err, nil)
	}
}

// executeForgetNode 处理孤儿 data 节点：不调云端接口，只清理本地状态记录。
func (a ActionIaCApplyNode) executeForgetNode(kt *kit.Kit, flowID string,
	param *taskserver.ApplyNodeTaskParam) (any, error) {

	if err := a.removeIaCState(kt, flowID, param); err != nil {
		return &taskserver.ApplyTaskResult{}, failApplyNode(kt, param, err, nil)
	}
	if err := actionflow.BatchUpdateTaskDetailResultState(kt, []string{param.TaskDetailID},
		enumor.TaskDetailSuccess, map[string]any{"op": param.Op}, nil); err != nil {
		return &taskserver.ApplyTaskResult{}, failApplyNode(kt, param, err, nil)
	}
	return &taskserver.ApplyTaskResult{}, nil
}

// executeDestroyNode 销毁云上资源；销毁任务没有 Block，插件三元组和历史状态都从 Prior 取，Config 传 nil。
func (a ActionIaCApplyNode) executeDestroyNode(kt *kit.Kit, flowID string,
	param *taskserver.ApplyNodeTaskParam) (any, error) {

	req := &proto.ExecuteReq{
		CommonInstanceReq: priorCommonInstanceReq(param.Prior),
		PriorState:        param.Prior.State,
		Config:            nil,
		PriorPrivate:      cvt.StrNilPtr(param.Prior.Private),
		PriorIdentity:     param.Prior.Identity,
	}
	resp, err := actcli.GetHCService().IaCPlugin.Execute(kt, req)
	if err != nil {
		return &taskserver.ApplyTaskResult{}, failApplyNode(kt, param, err, nil)
	}
	return a.handleExecuteResult(kt, flowID, param, resp)
}

func (a ActionIaCApplyNode) executeApplyOpNode(kt *kit.Kit, flowID string,
	param *taskserver.ApplyNodeTaskParam) (any, error) {

	evalConfig, err := a.evalApplyConfig(kt, param)
	if err != nil {
		return &taskserver.ApplyTaskResult{}, failApplyNode(kt, param, err, nil)
	}

	switch param.Kind {
	case enumor.BlockKindData:
		return a.executeApplyDataNode(kt, flowID, param, evalConfig)
	case enumor.BlockKindImport:
		return a.executeApplyImportNode(kt, flowID, param, evalConfig)
	case enumor.BlockKindResource:
		return a.executeApplyResourceNode(kt, flowID, param, evalConfig)
	default:
		err = errf.Newf(errf.InvalidParameter, "unsupported apply block kind: %s", param.Kind)
		return &taskserver.ApplyTaskResult{}, failApplyNode(kt, param, err, nil)
	}
}

// evalApplyConfig 在 Apply 阶段从状态库读取上游真实输出，一次性全量求值 PendingExprs，任一报错即中断。
// 上游为 import 节点时，状态库里存的是剥离 import. 段后的资源地址，查库前先做地址映射，查回后再按原 depID 传给 EvalBlock。
func (a ActionIaCApplyNode) evalApplyConfig(kt *kit.Kit, param *taskserver.ApplyNodeTaskParam) (map[string]any, error) {
	if len(param.Block.PendingExprs) == 0 {
		return param.Block.Config, nil
	}
	queryIDs := make([]string, 0, len(param.Block.DependsOn))
	depToQuery := make(map[string]string, len(param.Block.DependsOn))
	for _, depID := range param.Block.DependsOn {
		queryID, _ := iacparser.StripImportSegment(depID)
		queryIDs = append(queryIDs, queryID)
		depToQuery[depID] = queryID
	}
	rawStates, err := a.stateMgr.GetDependencyStates(kt, param.RepositoryID, queryIDs)
	if err != nil {
		return nil, fmt.Errorf("load dependency states failed: %w", err)
	}
	depStates := make(map[string]map[string]any, len(depToQuery))
	for depID, queryID := range depToQuery {
		depStates[depID] = rawStates[queryID]
	}
	return iacparser.NewParser().EvalBlock(&iacparser.EvalReq{
		Config:           param.Block.Config,
		PendingExprs:     param.Block.PendingExprs,
		DependencyStates: depStates,
	})
}

func (a ActionIaCApplyNode) executeApplyDataNode(kt *kit.Kit, flowID string,
	param *taskserver.ApplyNodeTaskParam, evalConfig map[string]any) (any, error) {

	resp, err := actcli.GetHCService().IaCPlugin.ReadData(kt, &proto.ReadDataReq{
		CommonInstanceReq: blockCommonInstanceReq(param.Block),
		Config:            evalConfig,
	})
	if err != nil {
		return &taskserver.ApplyTaskResult{}, failApplyNode(kt, param, err, nil)
	}
	if hasErrorDiagnostics(resp.Diagnostics) {
		return &taskserver.ApplyTaskResult{}, failApplyNode(kt, param,
			errors.New("read_data returned error diagnostics"), resp.Diagnostics)
	}
	obj := buildStateObjectFromBlock(param.Block, resp.State, nil, nil)
	return a.commitSyncUpsertAndSucceed(kt, flowID, param, obj)
}

func (a ActionIaCApplyNode) executeApplyImportNode(kt *kit.Kit, flowID string,
	param *taskserver.ApplyNodeTaskParam, evalConfig map[string]any) (any, error) {

	importID, err := extractImportID(evalConfig)
	if err != nil {
		return &taskserver.ApplyTaskResult{}, failApplyNode(kt, param, err, nil)
	}
	resp, err := actcli.GetHCService().IaCPlugin.Import(kt, &proto.ImportReq{
		CommonInstanceReq: blockCommonInstanceReq(param.Block),
		ImportID:          importID,
	})
	if err != nil {
		return &taskserver.ApplyTaskResult{}, failApplyNode(kt, param, err, nil)
	}
	if hasErrorDiagnostics(resp.Diagnostics) {
		return &taskserver.ApplyTaskResult{}, failApplyNode(kt, param,
			errors.New("import returned error diagnostics"), resp.Diagnostics)
	}
	obj := buildStateObjectFromBlock(param.Block, resp.State, resp.Private, resp.Identity)
	return a.commitSyncUpsertAndSucceed(kt, flowID, param, obj)
}

// executeApplyResourceNode 先按 ignore_changes 还原被忽略字段，再调北向 Execute 创建或更新资源。
func (a ActionIaCApplyNode) executeApplyResourceNode(kt *kit.Kit, flowID string,
	param *taskserver.ApplyNodeTaskParam, evalConfig map[string]any) (any, error) {

	finalCfg, err := applyIgnoreChanges(param.Prior, param.Block.Lifecycle, evalConfig)
	if err != nil {
		return &taskserver.ApplyTaskResult{}, failApplyNode(kt, param, err, nil)
	}
	req := buildResourceExecuteReq(param, finalCfg)
	resp, err := actcli.GetHCService().IaCPlugin.Execute(kt, req)
	if err != nil {
		return &taskserver.ApplyTaskResult{}, failApplyNode(kt, param, err, nil)
	}
	return a.handleExecuteResult(kt, flowID, param, resp)
}

// buildResourceExecuteReq 构造北向 Execute 请求：新建和替换建新时 Prior 为空，原地更新时透传存量状态和 Recompute。
func buildResourceExecuteReq(param *taskserver.ApplyNodeTaskParam, cfg map[string]any) *proto.ExecuteReq {
	req := &proto.ExecuteReq{
		CommonInstanceReq: blockCommonInstanceReq(param.Block),
		Config:            cfg,
	}
	if param.Prior == nil {
		return req
	}
	req.PriorState = param.Prior.State
	req.PriorPrivate = cvt.StrNilPtr(param.Prior.Private)
	req.PriorIdentity = param.Prior.Identity
	if param.Block.Lifecycle != nil {
		req.Recompute = param.Block.Lifecycle.Recompute
	}
	return req
}

// handleExecuteResult 按北向返回的状态分发处理：running 挂起释放 Worker，succeeded/failed 写回状态并清空检查点。
func (a ActionIaCApplyNode) handleExecuteResult(kt *kit.Kit, flowID string,
	param *taskserver.ApplyNodeTaskParam, resp *proto.ExecuteResult) (any, error) {

	switch resp.Status {
	case enumor.IaCPluginTaskStatusRunning:
		return a.handleAsyncRunning(kt, flowID, param, resp)
	case enumor.IaCPluginTaskStatusSucceeded:
		if hasErrorDiagnostics(resp.Diagnostics) {
			return a.handleApplyFailedResponse(kt, flowID, param, resp,
				errors.New("execute returned error diagnostics"))
		}
		return a.handleApplySucceededResponse(kt, flowID, param, resp)
	case enumor.IaCPluginTaskStatusFailed:
		cause := errors.New("northbound apply failed")
		if strings.TrimSpace(resp.Message) != "" {
			cause = errors.New(resp.Message)
		}
		return a.handleApplyFailedResponse(kt, flowID, param, resp, cause)
	default:
		err := fmt.Errorf("unsupported northbound execute status: %s", resp.Status)
		return &taskserver.ApplyTaskResult{}, failApplyNode(kt, param, err, resp.Diagnostics)
	}
}

// handleApplySucceededResponse 处理北向执行成功：destroy 清理状态记录，apply 写回最新状态。
func (a ActionIaCApplyNode) handleApplySucceededResponse(kt *kit.Kit, flowID string,
	param *taskserver.ApplyNodeTaskParam, resp *proto.ExecuteResult) (any, error) {

	if param.Op == enumor.ApplyOpDestroy {
		if err := a.removeIaCState(kt, flowID, param); err != nil {
			return &taskserver.ApplyTaskResult{}, failApplyNode(kt, param, err, nil)
		}
		if err := actionflow.BatchUpdateTaskDetailResultState(kt, []string{param.TaskDetailID},
			enumor.TaskDetailSuccess, map[string]any{"status": resp.Status}, nil); err != nil {
			return &taskserver.ApplyTaskResult{}, failApplyNode(kt, param, err, nil)
		}
		return &taskserver.ApplyTaskResult{}, nil
	}
	obj := buildStateObjectFromExecute(param, resp)
	return a.commitSyncUpsertAndSucceed(kt, flowID, param, obj)
}

// commitSyncUpsertAndSucceed 先写状态库再更新 task_detail 为 success，写库失败直接报错阻断下游。
func (a ActionIaCApplyNode) commitSyncUpsertAndSucceed(kt *kit.Kit, flowID string,
	param *taskserver.ApplyNodeTaskParam, obj *iacstate.StateObject) (any, error) {

	if err := a.upsertIaCState(kt, flowID, param, obj); err != nil {
		return &taskserver.ApplyTaskResult{}, failApplyNode(kt, param, err, nil)
	}
	if err := actionflow.BatchUpdateTaskDetailResultState(kt, []string{param.TaskDetailID},
		enumor.TaskDetailSuccess, map[string]any{"block_id": param.BlockID}, nil); err != nil {
		return &taskserver.ApplyTaskResult{}, failApplyNode(kt, param, err, nil)
	}
	return &taskserver.ApplyTaskResult{}, nil
}

// handleApplyFailedResponse 处理执行失败：如果远端带回了部分状态，先落库再标失败；返回空检查点以便后续重试重新提单。
func (a ActionIaCApplyNode) handleApplyFailedResponse(kt *kit.Kit, flowID string,
	param *taskserver.ApplyNodeTaskParam, resp *proto.ExecuteResult, cause error) (any, error) {

	if resp.State != nil {
		a.salvagePartialState(kt, flowID, param, resp)
	}
	return &taskserver.ApplyTaskResult{}, failApplyNode(kt, param, cause, resp.Diagnostics)
}

// isDeposedDestroyOp 判断当前是不是在销毁 CBD 替换退下来的旧对象（deposed 槽位）。
func isDeposedDestroyOp(param *taskserver.ApplyNodeTaskParam) bool {
	return param.Op == enumor.ApplyOpDestroy && strings.TrimSpace(param.DeposedKey) != ""
}

// salvagePartialState 失败或取消中途带回部分状态时先写回状态库；
// 销毁 deposed 旧对象时跳过写回，避免拿旧对象状态覆盖 current 槽位里正在服役的新对象。
func (a ActionIaCApplyNode) salvagePartialState(kt *kit.Kit, flowID string,
	param *taskserver.ApplyNodeTaskParam, resp *proto.ExecuteResult) {

	if resp.State == nil {
		return
	}
	if isDeposedDestroyOp(param) {
		logs.Warnf("skip salvage upsert for deposed destroy partial state to protect current slot, "+
			"block_id: %s, deposed_key: %s, rid: %s", param.BlockID, param.DeposedKey, kt.Rid)
		return
	}
	obj := buildStateObjectFromExecute(param, resp)
	if err := a.upsertIaCState(kt, flowID, param, obj); err != nil {
		logs.Errorf("salvage partial iac state failed, block_id: %s, err: %v, rid: %s",
			param.BlockID, err, kt.Rid)
	}
}

func (a ActionIaCApplyNode) upsertIaCState(kt *kit.Kit, flowID string,
	param *taskserver.ApplyNodeTaskParam, obj *iacstate.StateObject) error {

	return a.stateMgr.UpsertAppliedState(kt, &iacstate.UpsertAppliedReq{
		RepositoryID: param.RepositoryID,
		BlockID:      param.BlockID,
		Kind:         toIacStateKind(param.Kind),
		Object:       obj,
		DeposedKey:   param.DeposedKey,
		FlowID:       flowID,
	})
}

func (a ActionIaCApplyNode) removeIaCState(kt *kit.Kit, flowID string, param *taskserver.ApplyNodeTaskParam) error {
	return a.stateMgr.RemoveDestroyedState(kt, &iacstate.RemoveDestroyedReq{
		RepositoryID: param.RepositoryID,
		BlockID:      param.BlockID,
		DeposedKey:   param.DeposedKey,
		FlowID:       flowID,
	})
}

func toIacStateKind(kind enumor.BlockKind) enumor.IacStateKind {
	if kind == enumor.BlockKindData {
		return enumor.IacStateKindData
	}
	return enumor.IacStateKindResource
}

func buildStateObjectFromBlock(block *iacparser.Block, state map[string]any,
	private *string, identity map[string]any) *iacstate.StateObject {

	return &iacstate.StateObject{
		Plugin:           block.Plugin,
		PluginInstanceID: block.PluginInstanceID,
		Type:             block.TypeName,
		State:            state,
		DependsOn:        block.DependsOn,
		Private:          cvt.PtrToVal(private),
		Identity:         identity,
	}
}

// buildStateObjectFromExecute 组装要落库的状态快照；没有 Block 时（如 destroy 部分落地）退回从 Prior 取插件信息和依赖。
func buildStateObjectFromExecute(param *taskserver.ApplyNodeTaskParam,
	resp *proto.ExecuteResult) *iacstate.StateObject {

	if param.Block != nil {
		return buildStateObjectFromBlock(param.Block, resp.State, resp.Private, resp.Identity)
	}
	obj := &iacstate.StateObject{
		State:    resp.State,
		Private:  cvt.PtrToVal(resp.Private),
		Identity: resp.Identity,
	}
	if param.Prior != nil {
		obj.Plugin = param.Prior.Plugin
		obj.PluginInstanceID = param.Prior.PluginInstanceID
		obj.Type = param.Prior.Type
		obj.DependsOn = param.Prior.DependsOn
	}
	return obj
}

func priorCommonInstanceReq(prior *iacstate.StateObject) proto.CommonInstanceReq {
	return proto.CommonInstanceReq{
		Plugin:           prior.Plugin,
		PluginInstanceID: prior.PluginInstanceID,
		TypeName:         prior.Type,
	}
}

// resolveApplyCommonInstanceReq 提取调用北向 /result 或 /stop 所需的插件三元组（destroy 无 Block，从 Prior 取）。
func resolveApplyCommonInstanceReq(param *taskserver.ApplyNodeTaskParam) proto.CommonInstanceReq {
	if param.Op == enumor.ApplyOpDestroy && param.Prior != nil {
		return priorCommonInstanceReq(param.Prior)
	}
	if param.Block != nil {
		return blockCommonInstanceReq(param.Block)
	}
	if param.Prior != nil {
		return priorCommonInstanceReq(param.Prior)
	}
	return proto.CommonInstanceReq{}
}

// failApplyNode 拼接错误和插件诊断并脱敏 Prior.Private，写回 task_detail 为 failed。
func failApplyNode(kt *kit.Kit, param *taskserver.ApplyNodeTaskParam, cause error,
	diags []coreplugin.Diagnostic) error {

	secrets := extractPriorPrivateSecrets(param.Prior)
	cleanErr := errors.New(formatDiagnosticsReason(cause, diags, secrets...))
	logs.Errorf("iac apply node failed, task_detail_id: %s, reason: %v, rid: %s", param.TaskDetailID, cleanErr, kt.Rid)
	if updateErr := actionflow.BatchUpdateTaskDetailResultState(kt, []string{param.TaskDetailID},
		enumor.TaskDetailFailed, nil, cleanErr); updateErr != nil {
		logs.Errorf("mark apply task_detail failed error: %v, task_detail_id: %s, rid: %s",
			updateErr, param.TaskDetailID, kt.Rid)
	}
	return cleanErr
}
