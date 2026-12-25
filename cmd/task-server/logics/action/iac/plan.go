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
	"sort"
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
	"hcm/pkg/iacparser"
	"hcm/pkg/kit"
	"hcm/pkg/logs"
	cvt "hcm/pkg/tools/converter"
	toolsjson "hcm/pkg/tools/json"
	"hcm/pkg/tools/maps"
)

var (
	_ action.Action          = ActionIaCPlanNode{}
	_ action.ParameterAction = ActionIaCPlanNode{}
)

// ActionIaCPlanNode 执行单个 IaC Plan 节点，只读不写 iac_state，通过 async_flow_task.result 读取上游 Plan 结果。
type ActionIaCPlanNode struct{}

// Name 返回 Action 名称。
func (a ActionIaCPlanNode) Name() enumor.ActionName {
	return enumor.ActionIaCPlanNode
}

// ParameterNew 返回 Plan 节点任务参数结构。
func (a ActionIaCPlanNode) ParameterNew() any {
	return new(taskserver.PlanNodeTaskParam)
}

// Run 执行单个 IaC Plan 节点。
func (a ActionIaCPlanNode) Run(execKit run.ExecuteKit, rawParams any) (any, error) {
	kt := execKit.Kit()
	param, ok := rawParams.(*taskserver.PlanNodeTaskParam)
	if !ok || param == nil {
		return nil, errf.New(errf.InvalidParameter, "params type mismatch")
	}
	if strings.TrimSpace(kt.TenantID) == "" {
		return nil, errf.New(errf.InvalidParameter, "tenant_id is required")
	}
	if err := param.Validate(); err != nil {
		if strings.TrimSpace(param.TaskDetailID) != "" {
			_ = failPlanNode(kt, param, err, nil)
		}
		return nil, err
	}

	err := actionflow.BatchUpdateTaskDetailState(kt, []string{param.TaskDetailID}, enumor.TaskDetailRunning)
	if err != nil {
		return nil, failPlanNode(kt, param, err, nil)
	}
	if param.Block == nil {
		res := &taskserver.PlanTaskResult{
			BlockID: param.BlockID,
			Status:  enumor.PlanTaskStatusSucceeded,
		}
		if err := actionflow.BatchUpdateTaskDetailResultState(kt, []string{param.TaskDetailID},
			enumor.TaskDetailSuccess, res, nil); err != nil {
			return nil, failPlanNode(kt, param, err, nil)
		}
		return res, nil
	}

	upstreamMap, err := loadPlanUpstreamIfNeeded(kt, execKit.FlowID(), param)
	if err != nil {
		return nil, failPlanNode(kt, param, err, nil)
	}
	evalConfig := trialEvalPlanPendingExprs(kt, param.Block.Config, param.Block.PendingExprs, upstreamMap)
	res, err := dispatchPlanNorthbound(kt, param, evalConfig, upstreamMap)
	if err != nil {
		var diags []coreplugin.Diagnostic
		if res != nil {
			diags = res.Diagnostics
		}
		return res, failPlanNode(kt, param, err, diags)
	}
	if err = actionflow.BatchUpdateTaskDetailResultState(kt, []string{param.TaskDetailID},
		enumor.TaskDetailSuccess, res, nil); err != nil {
		return nil, failPlanNode(kt, param, err, nil)
	}
	return res, nil
}

func loadPlanUpstreamIfNeeded(kt *kit.Kit, flowID string, param *taskserver.PlanNodeTaskParam) (
	map[string]*UpstreamPlanInfo, error) {

	if len(param.DependOn) == 0 || (len(param.Block.PendingExprs) == 0 && !hasPlanReplaceTriggeredBy(param)) {
		return map[string]*UpstreamPlanInfo{}, nil
	}
	return loadUpstreamPlans(kt, flowID, param.DependOn)
}

func hasPlanReplaceTriggeredBy(param *taskserver.PlanNodeTaskParam) bool {
	return param.Kind == enumor.BlockKindResource &&
		param.Prior != nil &&
		param.Block != nil &&
		param.Block.Lifecycle != nil &&
		len(param.Block.Lifecycle.ReplaceTriggeredBy) > 0
}

// trialEvalPlanPendingExprs 在 Plan 阶段逐字段试算 PendingExprs，算不出来的字段先保留原占位。
func trialEvalPlanPendingExprs(kt *kit.Kit, config map[string]any, pendingExprs map[string]string,
	upstreamMap map[string]*UpstreamPlanInfo) map[string]any {

	curConfig := maps.DeepCopyMap(config)
	if len(pendingExprs) == 0 {
		return curConfig
	}
	parser := iacparser.NewParser()
	depStates := buildPlanDepStates(upstreamMap)
	fieldPaths := maps.Keys(pendingExprs)
	sort.Strings(fieldPaths)

	for _, fieldPath := range fieldPaths {
		nextConfig, err := parser.EvalBlock(&iacparser.EvalReq{
			Config:           curConfig,
			PendingExprs:     map[string]string{fieldPath: pendingExprs[fieldPath]},
			DependencyStates: depStates,
		})
		if err != nil {
			// TODO: 当前协议和 iacparser 尚未支持 unknown 值，上游新建资源未生成的属性在 Plan 阶段表现为 null，
			// 会导致字符串拼接或函数调用求值报错，这里先跳过并保留原占位；待后续支持 unknown 后改为直接返回错误。
			logs.Warnf("skip plan pending expr %q, err: %v, rid: %s", fieldPath, err, kt.Rid)
			continue
		}
		curConfig = nextConfig
	}
	return curConfig
}

func buildPlanDepStates(upstreamMap map[string]*UpstreamPlanInfo) map[string]map[string]any {
	depStates := make(map[string]map[string]any, len(upstreamMap))
	for blockID, info := range upstreamMap {
		if info == nil || info.Result == nil || info.Result.PlannedState == nil {
			continue
		}
		depStates[blockID] = info.Result.PlannedState
	}
	return depStates
}

func dispatchPlanNorthbound(kt *kit.Kit, param *taskserver.PlanNodeTaskParam,
	evalConfig map[string]any, upstreamMap map[string]*UpstreamPlanInfo) (*taskserver.PlanTaskResult, error) {

	switch param.Kind {
	case enumor.BlockKindData:
		return planDataNode(kt, param, evalConfig)
	case enumor.BlockKindImport:
		return planImportNode(kt, param, evalConfig)
	case enumor.BlockKindResource:
		return planResourceNode(kt, param, evalConfig, upstreamMap)
	default:
		return nil, errf.Newf(errf.InvalidParameter, "unsupported plan block kind: %s", param.Kind)
	}
}

func planDataNode(kt *kit.Kit, param *taskserver.PlanNodeTaskParam,
	evalConfig map[string]any) (*taskserver.PlanTaskResult, error) {

	req := &proto.ReadDataReq{
		CommonInstanceReq: blockCommonInstanceReq(param.Block),
		Config:            evalConfig,
	}
	resp, err := actcli.GetHCService().IaCPlugin.ReadData(kt, req)
	if err != nil {
		return nil, err
	}
	if hasErrorDiagnostics(resp.Diagnostics) {
		return buildFailedPlanTaskResult(param.BlockID, resp.Diagnostics),
			errors.New("read_data returned error diagnostics")
	}
	return &taskserver.PlanTaskResult{
		BlockID:      param.BlockID,
		Status:       enumor.PlanTaskStatusSucceeded,
		PlannedState: resp.State,
		Diagnostics:  resp.Diagnostics,
	}, nil
}

func planImportNode(kt *kit.Kit, param *taskserver.PlanNodeTaskParam,
	evalConfig map[string]any) (*taskserver.PlanTaskResult, error) {

	importID, err := extractImportID(evalConfig)
	if err != nil {
		return nil, err
	}
	req := &proto.ImportReq{
		CommonInstanceReq: blockCommonInstanceReq(param.Block),
		ImportID:          importID,
	}
	resp, err := actcli.GetHCService().IaCPlugin.Import(kt, req)
	if err != nil {
		return nil, err
	}
	if hasErrorDiagnostics(resp.Diagnostics) {
		return buildFailedPlanTaskResult(param.BlockID,
			resp.Diagnostics), errors.New("import returned error diagnostics")
	}
	return &taskserver.PlanTaskResult{
		BlockID:      param.BlockID,
		Status:       enumor.PlanTaskStatusSucceeded,
		PlannedState: resp.State,
		Diagnostics:  resp.Diagnostics,
	}, nil
}

func planResourceNode(kt *kit.Kit, param *taskserver.PlanNodeTaskParam,
	evalConfig map[string]any, upstreamMap map[string]*UpstreamPlanInfo) (*taskserver.PlanTaskResult, error) {

	triggeredBy, err := evalReplaceTriggeredBy(param.Prior, param.Block.Lifecycle, upstreamMap)
	if err != nil {
		return nil, err
	}
	planConfig := evalConfig
	if len(triggeredBy) == 0 {
		planConfig, err = applyIgnoreChanges(param.Prior, param.Block.Lifecycle, evalConfig)
		if err != nil {
			return nil, err
		}
	}

	req := buildResourcePlanReq(param, planConfig, triggeredBy)
	resp, err := actcli.GetHCService().IaCPlugin.Plan(kt, req)
	if err != nil {
		return nil, err
	}
	if hasErrorDiagnostics(resp.Diagnostics) {
		return buildFailedPlanTaskResult(param.BlockID, resp.Diagnostics), errors.New("plan returned error diagnostics")
	}
	return buildResourcePlanTaskResult(param, resp, triggeredBy), nil
}

func buildFailedPlanTaskResult(blockID string, diags []coreplugin.Diagnostic) *taskserver.PlanTaskResult {
	return &taskserver.PlanTaskResult{
		BlockID:     blockID,
		Status:      enumor.PlanTaskStatusFailed,
		Diagnostics: diags,
	}
}

func buildResourcePlanReq(param *taskserver.PlanNodeTaskParam, planConfig map[string]any,
	triggeredBy []string) *proto.PlanReq {

	req := &proto.PlanReq{
		CommonInstanceReq: blockCommonInstanceReq(param.Block),
		Config:            planConfig,
	}
	// 命中 replace_triggered_by 时按新建资源规划，不再传存量状态和 Recompute 字段。
	if param.Prior == nil || len(triggeredBy) > 0 {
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

func buildResourcePlanTaskResult(param *taskserver.PlanNodeTaskParam, resp *proto.PlanResult,
	triggeredBy []string) *taskserver.PlanTaskResult {

	// TODO: 待 proto.PlanResult 补充 has_diff 和 unknown_paths 后，直接透传北向字段。
	return &taskserver.PlanTaskResult{
		BlockID:      param.BlockID,
		Status:       enumor.PlanTaskStatusSucceeded,
		PlannedState: resp.State,
		// TODO 临时兜底：这里拿不到 hc-service Refresh 后的云上基线，也缺少 Schema/unknown 语义，
		// 云上发生手工漂移或涉及无序集合/unknown 属性时可能误判，待北向返回 has_diff 后替换。
		HasDiff:      resolveResourceHasDiff(param, resp, triggeredBy),
		ReplacePaths: resp.ReplacePaths,
		TriggeredBy:  triggeredBy,
		Diagnostics:  resp.Diagnostics,
	}
}

func resolveResourceHasDiff(param *taskserver.PlanNodeTaskParam, resp *proto.PlanResult, triggeredBy []string) *bool {
	if param.Prior == nil || len(resp.ReplacePaths) > 0 || len(triggeredBy) > 0 {
		return cvt.ValToPtr(true)
	}
	equal := toolsjson.DeepEqual(param.Prior.State, resp.State)
	return cvt.ValToPtr(!equal)
}

func blockCommonInstanceReq(block *iacparser.Block) proto.CommonInstanceReq {
	return proto.CommonInstanceReq{
		Plugin:           block.Plugin,
		PluginInstanceID: block.PluginInstanceID,
		TypeName:         block.TypeName,
	}
}

func extractImportID(evalConfig map[string]any) (string, error) {
	rawID, exists := evalConfig["import_id"]
	importID, ok := rawID.(string)
	if !exists || !ok || strings.TrimSpace(importID) == "" {
		return "", errf.New(errf.InvalidParameter, "block.config.import_id must be a non-empty string")
	}
	return importID, nil
}

func failPlanNode(kt *kit.Kit, param *taskserver.PlanNodeTaskParam, cause error,
	diags []coreplugin.Diagnostic) error {

	secrets := extractPriorPrivateSecrets(param.Prior)
	cleanErr := errors.New(formatDiagnosticsReason(cause, diags, secrets...))
	logs.Errorf("iac plan node failed, task_detail_id: %s, reason: %v, rid: %s", param.TaskDetailID, cleanErr, kt.Rid)
	if updateErr := actionflow.BatchUpdateTaskDetailResultState(kt, []string{param.TaskDetailID},
		enumor.TaskDetailFailed, nil, cleanErr); updateErr != nil {
		logs.Errorf("mark plan task_detail failed error: %v, task_detail_id: %s, rid: %s",
			updateErr, param.TaskDetailID, kt.Rid)
	}
	return cleanErr
}
