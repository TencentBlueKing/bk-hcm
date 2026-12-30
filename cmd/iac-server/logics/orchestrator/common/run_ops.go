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

package common

import (
	"fmt"

	"hcm/pkg/api/core"
	coreasync "hcm/pkg/api/core/async"
	coreiac "hcm/pkg/api/core/iac"
	iacapi "hcm/pkg/api/data-service/iac"
	taskapi "hcm/pkg/api/data-service/task"
	dataservice "hcm/pkg/client/data-service"
	tsclient "hcm/pkg/client/task-server"
	"hcm/pkg/criteria/enumor"
	"hcm/pkg/dal/dao/tools"
	"hcm/pkg/kit"
	"hcm/pkg/logs"
)

// ListAllFlowTasks paginates task-server ListTask to collect all AsyncFlowTask rows of flowID.
func ListAllFlowTasks(kt *kit.Kit, taskCli *tsclient.Client, flowID string) ([]coreasync.AsyncFlowTask, error) {
	req := &core.ListReq{
		Filter: tools.EqualExpression("flow_id", flowID),
		Page:   core.NewDefaultBasePage(),
	}
	var all []coreasync.AsyncFlowTask

	for {
		res, err := taskCli.ListTask(kt, req)
		if err != nil {
			logs.Errorf("list flow tasks failed, flow_id: %s, start: %d, err: %v, rid: %s",
				flowID, req.Page.Start, err, kt.Rid)
			return nil, err
		}
		if res == nil || len(res.Details) == 0 {
			break
		}
		all = append(all, res.Details...)
		if uint(len(res.Details)) < req.Page.Limit {
			break
		}
		req.Page.Start += uint32(len(res.Details))
	}
	return all, nil
}

// LoadRun fetches a single iac_run record by ID from data-service.
func LoadRun(kt *kit.Kit, dataCli *dataservice.Client, runID string) (*coreiac.Run, error) {
	res, err := dataCli.Global.IacRun.List(kt, &iacapi.IacRunListReq{
		Filter: tools.EqualExpression("id", runID),
		Page:   &core.BasePage{Start: 0, Limit: 1},
	})
	if err != nil {
		logs.Errorf("load iac_run failed, run_id: %s, err: %v, rid: %s", runID, err, kt.Rid)
		return nil, err
	}
	if res == nil || len(res.Details) == 0 {
		err := fmt.Errorf("iac_run not found: run_id=%s", runID)
		logs.Errorf("load iac_run failed, run_id: %s, err: %v, rid: %s", runID, err, kt.Rid)
		return nil, err
	}
	run := res.Details[0]
	return &run, nil
}

// UpdateRunPhase updates the phase column of a single iac_run record.
func UpdateRunPhase(kt *kit.Kit, dataCli *dataservice.Client, runID string, phase enumor.RunPhase) error {
	req := &iacapi.IacRunBatchUpdateReq{
		Items: []iacapi.IacRunUpdateField{{
			ID:    runID,
			Phase: phase,
		}},
	}
	if err := dataCli.Global.IacRun.Update(kt, req); err != nil {
		logs.Errorf("update iac_run phase failed, run_id: %s, phase: %s, err: %v, rid: %s",
			runID, phase, err, kt.Rid)
		return err
	}
	return nil
}

// MarkRunFailed updates iac_run to failed phase with the given sanitized reason.
func MarkRunFailed(kt *kit.Kit, dataCli *dataservice.Client, runID, reason string) error {
	req := &iacapi.IacRunBatchUpdateReq{
		Items: []iacapi.IacRunUpdateField{{
			ID:     runID,
			Phase:  enumor.RunPhaseFailed,
			Reason: &reason,
		}},
	}
	if err := dataCli.Global.IacRun.Update(kt, req); err != nil {
		logs.Errorf("mark iac_run failed error, run_id: %s, err: %v, rid: %s", runID, err, kt.Rid)
		return err
	}
	return nil
}

// UpdateTaskManagementState updates the state of a task_management record (no-op when taskID is empty).
func UpdateTaskManagementState(kt *kit.Kit, dataCli *dataservice.Client, taskID string,
	state enumor.TaskManagementState) error {

	if taskID == "" {
		return nil
	}
	req := &taskapi.UpdateManagementReq{
		Items: []taskapi.UpdateTaskManagementField{{
			ID:    taskID,
			State: state,
		}},
	}
	if err := dataCli.Global.TaskManagement.Update(kt, req); err != nil {
		logs.Errorf("update task_management state failed, task_id: %s, state: %s, err: %v, rid: %s",
			taskID, state, err, kt.Rid)
		return err
	}
	return nil
}
