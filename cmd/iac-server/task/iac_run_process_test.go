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

package task

import (
	"context"
	"testing"
	"time"

	"hcm/cmd/iac-server/logics/orchestrator"
	"hcm/cmd/iac-server/logics/orchestrator/common/flowtest"
	coreiac "hcm/pkg/api/core/iac"
	"hcm/pkg/cc"
	"hcm/pkg/criteria/constant"
	"hcm/pkg/criteria/enumor"
	"hcm/pkg/kit"

	"github.com/stretchr/testify/require"
)

type fakeState struct {
	master bool
}

func (f fakeState) IsMaster() bool            { return f.master }
func (f fakeState) DisableMasterSlave(bool)   {}

func TestIacRunProcessTask_MasterGuardAndMetadata(t *testing.T) {
	cc.InitService(cc.IacServerName)
	cc.InitRuntime(&cc.IacServerSetting{
		Orchestrator: cc.IacOrchestratorConfig{
			WatchIntervalSec: 3,
			MaxConcurrency:   8,
		},
	})

	stub := flowtest.NewMultiServer(t)
	stub.AddRun(coreiac.Run{
		ID:          "run-master-test",
		BkBizID:     100,
		RepoID:      "repo-1",
		SpecID:      "spec-1",
		SpecVersion: "v1",
		Mode:        enumor.RunModePlanOnly,
		Phase:       enumor.RunPhasePlanBuilding,
		PlanGraph:   nil, // orphan -> converges to failed when scanned
	})

	orch, err := orchestrator.New(stub.ClientSet())
	require.NoError(t, err)

	kt := &kit.Kit{
		Ctx:      context.Background(),
		Rid:      "cron-rid",
		User:     "cron",
		AppCode:  "iac-server",
		TenantID: constant.DefaultTenantID,
	}

	// Non-master replica must skip without making any RPC calls.
	nonMasterTask, err := NewIacRunProcessTask(orch, fakeState{master: false})
	require.NoError(t, err)
	require.Equal(t, string(enumor.CronTaskIacRunProcess), nonMasterTask.Name())
	require.Equal(t, "/iac_runs/process", nonMasterTask.GetURL())

	before := time.Now()
	nextTime, err := nonMasterTask.Next()
	require.NoError(t, err)
	require.True(t, nextTime.After(before.Add(2*time.Second)))
	require.True(t, nextTime.Before(before.Add(5*time.Second)))

	require.NoError(t, nonMasterTask.Do(kt))
	require.Empty(t, stub.Names())
	run, _ := stub.GetRun("run-master-test")
	require.Equal(t, enumor.RunPhasePlanBuilding, run.Phase)

	// Nil serviced.State also safely skips.
	nilStateTask, err := NewIacRunProcessTask(orch, nil)
	require.NoError(t, err)
	require.NoError(t, nilStateTask.Do(kt))
	require.Empty(t, stub.Names())

	// Master replica executes ProcessActiveRuns and converges the orphan run.
	masterTask, err := NewIacRunProcessTask(orch, fakeState{master: true})
	require.NoError(t, err)
	require.NoError(t, masterTask.Do(kt))
	run, _ = stub.GetRun("run-master-test")
	require.Equal(t, enumor.RunPhaseFailed, run.Phase)
}
