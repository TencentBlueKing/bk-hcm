/*
 * TencentBlueKing is pleased to support the open source community by making
 * 蓝鲸智云 - 混合云管理平台 (BlueKing - Hybrid Cloud Management System) available.
 * Copyright (C) 2024 THL A29 Limited,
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

// Package actionflow ...
package actionflow

import (
	"fmt"

	actcli "hcm/cmd/task-server/logics/action/cli"
	"hcm/pkg/api/core"
	coretask "hcm/pkg/api/core/task"
	datatask "hcm/pkg/api/data-service/task"
	"hcm/pkg/criteria/constant"
	"hcm/pkg/criteria/enumor"
	"hcm/pkg/criteria/errf"
	"hcm/pkg/dal/dao/tools"
	"hcm/pkg/kit"
	"hcm/pkg/logs"
	"hcm/pkg/tools/retry"
	"hcm/pkg/tools/slice"
)

const (
	// BatchTaskDefaultRetryTimes 批量任务默认重试次数
	BatchTaskDefaultRetryTimes = 3
	// BatchTaskDefaultRetryDelayMinMS 批量任务默认重试最小延迟时间
	BatchTaskDefaultRetryDelayMinMS = 600
	// BatchTaskDefaultRetryDelayMaxMS 批量任务默认重试最大延迟时间
	BatchTaskDefaultRetryDelayMaxMS = 1000
)

// ListTaskDetail list task detail
func ListTaskDetail(kt *kit.Kit, ids []string) ([]coretask.Detail, error) {
	result := make([]coretask.Detail, 0, len(ids))
	for _, idBatch := range slice.Split(ids, int(core.DefaultMaxPageLimit)) {
		// 查询任务状态
		detailListReq := &core.ListReq{
			Filter: tools.ContainersExpression("id", idBatch),
			Page:   core.NewDefaultBasePage(),
		}
		detailResp, err := actcli.GetDataService().Global.TaskDetail.List(kt, detailListReq)
		if err != nil {
			logs.Errorf("fail to query task detail, err: %v, ids: %s, rid: %s", err, ids, kt.Rid)
			return nil, err
		}
		if len(detailResp.Details) != len(idBatch) {
			return nil, fmt.Errorf("some of task management detail ids not found, want: %d, got: %d",
				len(ids), len(detailResp.Details))
		}
		result = append(result, detailResp.Details...)
	}

	return result, nil
}

// TaskDetailCheckResult 任务详情可执行性校验结果
type TaskDetailCheckResult struct {
	InitIDs     []string
	RunnableIDs []string
	Skip        bool
	SkipReason  string
}

// CheckTaskDetailRunnable 校验任务详情是否可执行：遇到 cancel 整批跳过；存在 init 或 running 时放行并返回
// 需置为 running 的 InitIDs 及全部未终态明细 RunnableIDs（跳过同批内已落盘的 success/failed 明细）；
// 当所有明细均已终态时，若存在 failed 返回 InvalidParameter，全为 success 返回 Skip=true；遇到未知状态返回 InvalidParameter。
func CheckTaskDetailRunnable(kt *kit.Kit, ids []string) (*TaskDetailCheckResult, error) {
	detailList, err := ListTaskDetail(kt, ids)
	if err != nil {
		return nil, err
	}

	initIDs := make([]string, 0, len(detailList))
	runnableIDs := make([]string, 0, len(detailList))
	firstFailedID := ""

	for _, detail := range detailList {
		switch detail.State {
		case enumor.TaskDetailCancel:
			// 取消粒度为整个 task_management，任一明细为 cancel 说明所属任务已取消，整批跳过避免覆盖取消态或误变更云资源
			reason := fmt.Sprintf("task detail %s canceled", detail.ID)
			logs.Infof("%s, skip, ids: %v, rid: %s", reason, ids, kt.Rid)
			return &TaskDetailCheckResult{Skip: true, SkipReason: reason}, nil
		case enumor.TaskDetailInit:
			initIDs = append(initIDs, detail.ID)
			runnableIDs = append(runnableIDs, detail.ID)
		case enumor.TaskDetailRunning:
			runnableIDs = append(runnableIDs, detail.ID)
		case enumor.TaskDetailSuccess:
			continue
		case enumor.TaskDetailFailed:
			if firstFailedID == "" {
				firstFailedID = detail.ID
			}
		default:
			return nil, errf.Newf(errf.InvalidParameter,
				"task management detail(%s) status(%s) is not init or running", detail.ID, detail.State)
		}
	}

	if len(runnableIDs) > 0 {
		return &TaskDetailCheckResult{InitIDs: initIDs, RunnableIDs: runnableIDs}, nil
	}
	if firstFailedID != "" {
		return nil, errf.Newf(errf.InvalidParameter,
			"task management detail(%s) status(%s) is not init or running", firstFailedID, enumor.TaskDetailFailed)
	}

	reason := "all task details already succeeded"
	logs.Infof("%s, skip, ids: %v, rid: %s", reason, ids, kt.Rid)
	return &TaskDetailCheckResult{Skip: true, SkipReason: reason}, nil
}

// StartTaskDetails 校验任务详情可执行性并将处于 init 的明细置为 running。
// 返回结果的 Skip=true 表示该批已取消或全部已成功，调用方应直接跳过并返回 SkipReason；
// 否则调用方继续执行，且终态写回仅针对 RunnableIDs，避免覆写已终态明细。
func StartTaskDetails(kt *kit.Kit, ids []string) (*TaskDetailCheckResult, error) {
	checkRes, err := CheckTaskDetailRunnable(kt, ids)
	if err != nil {
		return nil, err
	}
	if checkRes.Skip {
		return checkRes, nil
	}

	if err = BatchUpdateTaskDetailState(kt, checkRes.InitIDs, enumor.TaskDetailRunning); err != nil {
		return nil, err
	}

	return checkRes, nil
}

// BatchUpdateTaskDetailState batch update task detail state
func BatchUpdateTaskDetailState(kt *kit.Kit, ids []string, state enumor.TaskDetailState) error {
	if len(ids) == 0 {
		return nil
	}

	detailUpdates := make([]datatask.UpdateTaskDetailField, min(len(ids), constant.BatchOperationMaxLimit))
	for _, idBatch := range slice.Split(ids, constant.BatchOperationMaxLimit) {
		for i := range idBatch {
			detailUpdates[i] = datatask.UpdateTaskDetailField{ID: idBatch[i], State: state}
		}
		updateTaskReq := &datatask.UpdateDetailReq{Items: detailUpdates[:len(idBatch)]}
		rangeMS := [2]uint{BatchTaskDefaultRetryDelayMinMS, BatchTaskDefaultRetryDelayMaxMS}
		policy := retry.NewRetryPolicy(0, rangeMS)
		err := policy.BaseExec(kt, func() error {
			err := actcli.GetDataService().Global.TaskDetail.Update(kt, updateTaskReq)
			if err != nil {
				logs.Errorf("fail to update task detail state to %s, err: %v, ids: %s, rid: %s",
					state, err, idBatch, kt.Rid)
				return err
			}
			return nil
		})
		if err != nil {
			logs.Errorf("fail to update task detail state to %s after retry, err: %v, ids: %s, rid: %s",
				state, err, idBatch, kt.Rid)
			return err
		}
	}

	return nil
}

// BatchUpdateTaskDetailResultState batch update task detail result state
func BatchUpdateTaskDetailResultState(kt *kit.Kit, ids []string, state enumor.TaskDetailState,
	result any, reason error) error {

	detailUpdates := make([]datatask.UpdateTaskDetailField, min(len(ids), constant.BatchOperationMaxLimit))
	for _, idBatch := range slice.Split(ids, constant.BatchOperationMaxLimit) {
		for i := range idBatch {
			field := datatask.UpdateTaskDetailField{ID: idBatch[i], State: state, Result: result}
			if reason != nil {
				// 需要截取否则超出DB字段长度限制，会更新状态失败
				runesReason := []rune(reason.Error())
				field.Reason = string(runesReason[:min(1000, len(runesReason))])
			}
			detailUpdates[i] = field
		}
		updateTaskReq := &datatask.UpdateDetailReq{Items: detailUpdates[:len(idBatch)]}
		rangeMS := [2]uint{BatchTaskDefaultRetryDelayMinMS, BatchTaskDefaultRetryDelayMaxMS}
		policy := retry.NewRetryPolicy(0, rangeMS)
		err := policy.BaseExec(kt, func() error {
			err := actcli.GetDataService().Global.TaskDetail.Update(kt, updateTaskReq)
			if err != nil {
				logs.Errorf("fail to update task detail result state to %s, err: %v, ids: %s, rid: %s",
					state, err, idBatch, kt.Rid)
				return err
			}
			return nil
		})
		if err != nil {
			logs.Errorf("fail to update task detail result state to %s after retry, err: %v, ids: %s, rid: %s",
				state, err, idBatch, kt.Rid)
			return err
		}
	}
	return nil
}

// BatchUpdateTaskDetailStatesIndividually batch update task detail state individually
func BatchUpdateTaskDetailStatesIndividually(kt *kit.Kit, detailsUpdates []datatask.UpdateTaskDetailField) error {

	if detailsUpdates == nil {
		logs.Warnf("task detail states map is nil, rid: %s", kt.Rid)
		return nil
	}

	for _, batch := range slice.Split(detailsUpdates, constant.BatchOperationMaxLimit) {
		updateTaskReq := &datatask.UpdateDetailReq{Items: batch}
		rangeMS := [2]uint{BatchTaskDefaultRetryDelayMinMS, BatchTaskDefaultRetryDelayMaxMS}
		policy := retry.NewRetryPolicy(0, rangeMS)
		err := policy.BaseExec(kt, func() error {
			err := actcli.GetDataService().Global.TaskDetail.Update(kt, updateTaskReq)
			if err != nil {
				logs.Errorf("fail to update task detail, err: %v, req: %+v, rid: %s",
					err, updateTaskReq, kt.Rid)
				return err
			}
			return nil
		})
		if err != nil {
			logs.Errorf("fail to update task detail state after retry, err: %v, req: %+v, rid: %s",
				err, updateTaskReq, kt.Rid)
			return err
		}
	}

	return nil
}
