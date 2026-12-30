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

// Package task 定义 iac-server 的定时任务。
package task

import (
	"fmt"
	"time"

	"hcm/cmd/iac-server/logics/orchestrator"
	"hcm/pkg/cc"
	"hcm/pkg/criteria/enumor"
	croncore "hcm/pkg/cron/core"
	"hcm/pkg/kit"
	"hcm/pkg/logs"
	"hcm/pkg/serviced"
)

// IacRunProcessTask is the cron task that scans and advances active iac_run records.
type IacRunProcessTask struct {
	orch *orchestrator.Orchestrator
	sd   serviced.State
}

// NewIacRunProcessTask creates a new iac_run process cron task.
func NewIacRunProcessTask(orch *orchestrator.Orchestrator, sd serviced.State) (croncore.Task, error) {
	if orch == nil {
		return nil, fmt.Errorf("orchestrator is nil")
	}

	return &IacRunProcessTask{
		orch: orch,
		sd:   sd,
	}, nil
}

// Name returns the task name.
func (t *IacRunProcessTask) Name() string {
	return string(enumor.CronTaskIacRunProcess)
}

// Next returns the next execution time based on Orchestrator.WatchIntervalSec.
func (t *IacRunProcessTask) Next() (time.Time, error) {
	interval := cc.IacServer().Orchestrator.WatchIntervalSec
	return time.Now().Add(time.Duration(interval) * time.Second), nil
}

// GetURL returns the URL associated with this cron task.
func (t *IacRunProcessTask) GetURL() string {
	return "/iac_runs/process"
}

// Do scans and advances active iac_run records on the master node only.
func (t *IacRunProcessTask) Do(kt *kit.Kit) error {
	if t.sd == nil || !t.sd.IsMaster() {
		logs.V(3).Infof("current node is not master, skip iac_run process, rid: %s", kt.Rid)
		return nil
	}

	return t.orch.ProcessActiveRuns(kt)
}
