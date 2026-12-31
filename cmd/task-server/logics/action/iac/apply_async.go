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
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"strings"
	"time"

	actcli "hcm/cmd/task-server/logics/action/cli"
	actionflow "hcm/cmd/task-server/logics/flow"
	proto "hcm/pkg/api/hc-service/iac-plugin"
	taskserver "hcm/pkg/api/task-server"
	"hcm/pkg/async/action"
	"hcm/pkg/criteria/constant"
	"hcm/pkg/criteria/enumor"
	"hcm/pkg/criteria/errf"
	"hcm/pkg/dal/table/types"
	"hcm/pkg/kit"
	"hcm/pkg/logs"
)

// parseApplyCheckpoint 解析上次挂起时存进 async_flow_task.result 的 apply_id。
func parseApplyCheckpoint(prev types.JsonField) (*taskserver.ApplyTaskResult, error) {
	ckpt := new(taskserver.ApplyTaskResult)
	raw := strings.TrimSpace(string(prev))
	if raw == "" || raw == "{}" || raw == "null" {
		return ckpt, nil
	}
	if err := json.Unmarshal([]byte(raw), ckpt); err != nil {
		return nil, fmt.Errorf("decode apply task checkpoint failed: %w", err)
	}
	return ckpt, nil
}

// handleAsyncRunning 北向返回 running 时，带了 State 就先写库，再返回 HoldResult 释放 worker 等下次重入查进度。
func (a ActionIaCApplyNode) handleAsyncRunning(kt *kit.Kit, flowID string,
	param *taskserver.ApplyNodeTaskParam, resp *proto.ExecuteResult) (any, error) {

	if strings.TrimSpace(resp.ApplyID) == "" {
		err := errors.New("northbound returned running status with empty apply_id")
		return &taskserver.ApplyTaskResult{}, failApplyNode(kt, param, err, resp.Diagnostics)
	}
	if err := a.persistAsyncRunningState(kt, flowID, param, resp); err != nil {
		return &taskserver.ApplyTaskResult{}, failApplyNode(kt, param, err, nil)
	}

	return &action.HoldResult{
		Checkpoint: &taskserver.ApplyTaskResult{ApplyID: resp.ApplyID},
		After:      time.Duration(constant.DefaultIaCAsyncInitialPollIntervalSec) * time.Second,
	}, nil
}

// persistAsyncRunningState 异步执行中带回 State 时先落库。
// 销毁 deposed 旧对象时跳过，避免把旧对象状态写进 current 覆盖新对象。
func (a ActionIaCApplyNode) persistAsyncRunningState(kt *kit.Kit, flowID string,
	param *taskserver.ApplyNodeTaskParam, resp *proto.ExecuteResult) error {

	if resp.State == nil {
		return nil
	}
	if isDeposedDestroyOp(param) {
		logs.Warnf("skip incremental upsert for deposed destroy running state to protect current slot, "+
			"block_id: %s, deposed_key: %s, apply_id: %s, rid: %s",
			param.BlockID, param.DeposedKey, resp.ApplyID, kt.Rid)
		return nil
	}
	obj := buildStateObjectFromExecute(param, resp)
	return a.upsertIaCState(kt, flowID, param, obj)
}

// resumeAsyncApply 挂起重入或重启恢复后，拿已保存的 apply_id 调一次 /result 查进度。
func (a ActionIaCApplyNode) resumeAsyncApply(kt *kit.Kit, flowID string,
	param *taskserver.ApplyNodeTaskParam, ckpt *taskserver.ApplyTaskResult) (any, error) {

	resp, err := actcli.GetHCService().IaCPlugin.GetResult(kt, &proto.GetResultReq{
		CommonInstanceReq: resolveApplyCommonInstanceReq(param),
		ApplyID:           ckpt.ApplyID,
	})
	if err == nil {
		return a.handleExecuteResult(kt, flowID, param, resp)
	}
	if errors.Is(err, context.Canceled) || errf.IsContextCanceled(err) {
		return nil, err
	}
	nextCkpt := &taskserver.ApplyTaskResult{
		ApplyID:      ckpt.ApplyID,
		PollErrCount: ckpt.PollErrCount + 1,
	}
	if isRetryableGetResultErr(err) && nextCkpt.PollErrCount <= constant.DefaultIaCAsyncMaxPollErrRetries {
		secrets := extractPriorPrivateSecrets(param.Prior)
		logs.Warnf("iac apply get_result retryable error, hold and retry, flow_id: %s, block_id: %s, "+
			"apply_id: %s, poll_err_count: %d/%d, err: %s, rid: %s", flowID, param.BlockID, ckpt.ApplyID,
			nextCkpt.PollErrCount, constant.DefaultIaCAsyncMaxPollErrRetries,
			sanitizeSensitive(err.Error(), secrets...), kt.Rid)
		return &action.HoldResult{
			Checkpoint: nextCkpt,
			After:      time.Duration(constant.DefaultIaCAsyncInitialPollIntervalSec) * time.Second,
		}, nil
	}
	return &taskserver.ApplyTaskResult{ApplyID: ckpt.ApplyID}, failApplyNode(kt, param, err, nil)
}

func isRetryableGetResultErr(err error) bool {
	if errors.Is(err, context.DeadlineExceeded) || errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF) {
		return true
	}
	var netErr net.Error
	if errors.As(err, &netErr) {
		return true
	}
	var ef *errf.ErrorF
	if errors.As(err, &ef) {
		switch ef.Code {
		case errf.Aborted, errf.TooManyRequest, errf.UnHealthy, errf.Unknown:
			return true
		default:
			return false
		}
	}
	return strings.Contains(err.Error(), "http request failed: 5")
}

// Cancel 实现 action.CancelAction，取消时通知远端停任务，并把非失败节点的 task_detail 改成 cancel。
// 出错只打日志并返回 nil，不影响 CancelFlow 继续取消其他任务。
func (a ActionIaCApplyNode) Cancel(kt *kit.Kit, task action.CancelTask) error {
	param := new(taskserver.ApplyNodeTaskParam)
	if strings.TrimSpace(string(task.Params)) != "" {
		if err := json.Unmarshal([]byte(task.Params), param); err != nil {
			logs.Errorf("cancel decode apply params failed, err: %v, flow_id: %s, task_id: %s, rid: %s",
				err, task.FlowID, task.TaskID, kt.Rid)
			return nil
		}
	}

	ckpt, err := parseApplyCheckpoint(task.Result)
	if err != nil {
		logs.Errorf("cancel decode apply checkpoint failed, err: %v, flow_id: %s, task_id: %s, rid: %s",
			err, task.FlowID, task.TaskID, kt.Rid)
	}
	cancelReason := "canceled by flow cancel"
	if ckpt != nil && strings.TrimSpace(ckpt.ApplyID) != "" {
		cancelReason = a.stopAndConverge(kt, task.FlowID, task.TaskID, param, ckpt.ApplyID)
	}
	if task.State == enumor.TaskFailed {
		return nil
	}
	markCancelDetail(kt, param.TaskDetailID, cancelReason)
	return nil
}

// stopAndConverge 调北向 /stop 停远端任务，超时按等待上限控制；若远端还没停完则继续轮询。
func (a ActionIaCApplyNode) stopAndConverge(kt *kit.Kit, flowID, taskID string,
	param *taskserver.ApplyNodeTaskParam, applyID string) string {

	grace := time.Duration(constant.DefaultIaCAsyncCancelGracePeriodSec) * time.Second
	ctx, cancel := context.WithTimeout(kt.Ctx, grace)
	defer cancel()
	stopKt := kt.NewSubKitWithCtx(ctx)

	secrets := extractPriorPrivateSecrets(param.Prior)
	inst := resolveApplyCommonInstanceReq(param)
	stopResp, err := actcli.GetHCService().IaCPlugin.Stop(stopKt, &proto.StopReq{
		CommonInstanceReq: inst,
		ApplyID:           applyID,
	})
	if err != nil {
		cleanErr := sanitizeSensitive(err.Error(), secrets...)
		logs.Errorf("iac apply stop failed, flow_id: %s, task_id: %s, block_id: %s, apply_id: %s, err: %s, rid: %s",
			flowID, taskID, param.BlockID, applyID, cleanErr, stopKt.Rid)
		return fmt.Sprintf("canceled (stop error: %s)", cleanErr)
	}
	if stopResp.Status != enumor.IaCPluginTaskStatusRunning {
		a.salvageTerminalStopState(stopKt, flowID, param, stopResp)
		return fmt.Sprintf("canceled (remote status: %s)", stopResp.Status)
	}
	if stopResp.State != nil {
		a.salvagePartialState(stopKt, flowID, param, stopResp)
	}
	return a.pollStopGracePeriod(stopKt, flowID, taskID, param, inst, applyID, grace, secrets)
}

// pollStopGracePeriod /stop 返回 running 时，在等待时间内轮询 /result 等远端结束，超时打日志退出。
func (a ActionIaCApplyNode) pollStopGracePeriod(kt *kit.Kit, flowID, taskID string,
	param *taskserver.ApplyNodeTaskParam, inst proto.CommonInstanceReq, applyID string,
	grace time.Duration, secrets []string) string {

	pollInterval := time.Duration(constant.DefaultIaCAsyncCancelGracePollIntervalSec) * time.Second
	deadline := time.Now().Add(grace)
	for time.Now().Before(deadline) {
		sleepDur := min(time.Until(deadline), pollInterval)
		if sleepDur > 0 {
			time.Sleep(sleepDur)
		}
		res, err := actcli.GetHCService().IaCPlugin.GetResult(kt, &proto.GetResultReq{
			CommonInstanceReq: inst,
			ApplyID:           applyID,
		})
		if err != nil {
			logs.Errorf("iac apply cancel grace poll failed, flow_id: %s, task_id: %s, block_id: %s, apply_id: %s, "+
				"err: %s, rid: %s", flowID, taskID, param.BlockID, applyID,
				sanitizeSensitive(err.Error(), secrets...), kt.Rid)
			continue
		}
		if res.Status != enumor.IaCPluginTaskStatusRunning {
			a.salvageTerminalStopState(kt, flowID, param, res)
			return fmt.Sprintf("canceled (remote status: %s)", res.Status)
		}
		if res.State != nil {
			a.salvagePartialState(kt, flowID, param, res)
		}
	}

	logs.Errorf("iac apply cancel grace period exceeded while still running, flow_id: %s, task_id: %s, block_id: %s, "+
		"apply_id: %s, grace: %s, rid: %s", flowID, taskID, param.BlockID, applyID, grace, kt.Rid)
	return fmt.Sprintf("canceled after %s grace period timeout, apply_id=%s", grace, applyID)
}

// salvageTerminalStopState 远端停止后更新本地状态：销毁成功就删记录，其余情况带了 State 就保存。
func (a ActionIaCApplyNode) salvageTerminalStopState(kt *kit.Kit, flowID string,
	param *taskserver.ApplyNodeTaskParam, resp *proto.ExecuteResult) {

	if param.Op == enumor.ApplyOpDestroy && resp.Status == enumor.IaCPluginTaskStatusSucceeded {
		if err := a.removeIaCState(kt, flowID, param); err != nil {
			logs.Errorf("remove destroyed state on stop converged failed, block_id: %s, err: %v, rid: %s",
				param.BlockID, err, kt.Rid)
		}
		return
	}
	if resp.State != nil {
		a.salvagePartialState(kt, flowID, param, resp)
	}
}

// markCancelDetail 把 task_detail 改成 cancel 并写入取消原因。
func markCancelDetail(kt *kit.Kit, taskDetailID, reason string) {
	if strings.TrimSpace(taskDetailID) == "" {
		return
	}
	if err := actionflow.BatchUpdateTaskDetailResultState(kt, []string{taskDetailID},
		enumor.TaskDetailCancel, nil, errors.New(reason)); err != nil {
		logs.Errorf("mark apply task_detail cancel failed, task_detail_id: %s, err: %v, rid: %s",
			taskDetailID, err, kt.Rid)
	}
}
