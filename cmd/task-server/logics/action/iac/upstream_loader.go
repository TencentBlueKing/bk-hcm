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
	"encoding/json"
	"fmt"
	"strings"

	actcli "hcm/cmd/task-server/logics/action/cli"
	"hcm/pkg/api/core"
	taskserver "hcm/pkg/api/task-server"
	"hcm/pkg/dal/dao/tools"
	daotypes "hcm/pkg/dal/dao/types"
	tableasync "hcm/pkg/dal/table/async"
	"hcm/pkg/iac/iacstate"
	"hcm/pkg/kit"
	"hcm/pkg/logs"
	"hcm/pkg/tools/slice"
)

// UpstreamPlanInfo 上游 Plan 节点的执行结果与历史状态快照，从 async_flow_task 表加载。
type UpstreamPlanInfo struct {
	Result *taskserver.PlanTaskResult
	Prior  *iacstate.StateObject
}

// loadUpstreamPlans 按 (flowID, dependOnActionIDs) 批量查询 async_flow_task 并解析上游 Plan 结果。
func loadUpstreamPlans(kt *kit.Kit, flowID string, dependOnActionIDs []string) (map[string]*UpstreamPlanInfo, error) {
	uniqueIDs := slice.Unique(slice.FilterMap(dependOnActionIDs, func(s string) bool {
		return strings.TrimSpace(s) != ""
	}, strings.TrimSpace))
	if len(uniqueIDs) == 0 {
		return map[string]*UpstreamPlanInfo{}, nil
	}

	taskDao := actcli.GetDaoSet().AsyncFlowTask()
	result := make(map[string]*UpstreamPlanInfo, len(uniqueIDs))
	for _, chunk := range slice.Split(uniqueIDs, int(core.DefaultMaxPageLimit)) {
		opt := &daotypes.ListOption{
			Filter: tools.ExpressionAnd(
				tools.RuleEqual("flow_id", flowID),
				tools.RuleIn("action_id", chunk),
			),
			Page: &core.BasePage{
				Start: 0,
				Limit: core.DefaultMaxPageLimit,
			},
		}
		resp, err := taskDao.List(kt, opt)
		if err != nil {
			logs.Errorf("list upstream async_flow_task failed, err: %v, flow_id: %s, rid: %s", err, flowID, kt.Rid)
			return nil, fmt.Errorf("list upstream async_flow_task failed: %w", err)
		}
		for _, row := range resp.Details {
			blockID, info, decodeErr := decodeUpstreamPlanRow(row)
			if decodeErr != nil {
				return nil, decodeErr
			}
			if blockID != "" {
				result[blockID] = info
			}
		}
	}
	return result, nil
}

func decodeUpstreamPlanRow(row tableasync.AsyncFlowTaskTable) (string, *UpstreamPlanInfo, error) {
	info := &UpstreamPlanInfo{}
	blockID := ""
	if strings.TrimSpace(string(row.Result)) != "" {
		res := new(taskserver.PlanTaskResult)
		if err := json.Unmarshal([]byte(row.Result), res); err != nil {
			return "", nil, fmt.Errorf("decode upstream task %s plan result failed: %w", row.ActionID, err)
		}
		info.Result = res
		blockID = res.BlockID
	}
	if strings.TrimSpace(string(row.Params)) != "" {
		param := new(taskserver.PlanNodeTaskParam)
		if err := json.Unmarshal([]byte(row.Params), param); err != nil {
			return "", nil, fmt.Errorf("decode upstream task %s plan params failed: %w", row.ActionID, err)
		}
		info.Prior = param.Prior
		if blockID == "" {
			blockID = param.BlockID
		}
	}
	return blockID, info, nil
}
