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

package plan

import (
	"bytes"
	"encoding/json"
	"fmt"
	"sort"
	"strconv"

	coreasync "hcm/pkg/api/core/async"
)

// TranslateTaskResults converts task-server AsyncFlowTask rows into the PlanTaskResult map
// expected by SynthesizePlan, keyed by task.ActionID.
// Decode errors only include action_id so raw task payloads are never exposed.
func TranslateTaskResults(tasks []coreasync.AsyncFlowTask) (map[string]PlanTaskResult, error) {
	results := make(map[string]PlanTaskResult, len(tasks))
	for _, task := range tasks {
		if task.ActionID == "" {
			return nil, fmt.Errorf("plan task missing action_id")
		}
		if _, dup := results[task.ActionID]; dup {
			return nil, fmt.Errorf("duplicate plan task action_id=%s", task.ActionID)
		}

		res := PlanTaskResult{Status: task.State}
		if trimmed := bytes.TrimSpace([]byte(task.Result)); len(trimmed) > 0 {
			if err := json.Unmarshal(trimmed, &res.PlanNodeTaskResult); err != nil {
				return nil, fmt.Errorf("decode plan task result failed: action_id=%s", task.ActionID)
			}
		}
		results[task.ActionID] = res
	}
	return results, nil
}

// RestorePlanNodesFromTasks losslessly reconstructs []PlanNode from persisted task-server
// AsyncFlowTask records (ActionID + Params decoded as PlanNodeTaskParam) and orders them by
// ascending numeric ActionID. This allows recovery after SubmitPlanFlow clears iac_run.plan_graph.
func RestorePlanNodesFromTasks(tasks []coreasync.AsyncFlowTask) ([]PlanNode, error) {
	seen := make(map[string]struct{}, len(tasks))
	nodes := make([]PlanNode, 0, len(tasks))
	for _, task := range tasks {
		if task.ActionID == "" {
			return nil, fmt.Errorf("plan task missing action_id")
		}
		if _, dup := seen[task.ActionID]; dup {
			return nil, fmt.Errorf("duplicate plan task action_id=%s", task.ActionID)
		}
		seen[task.ActionID] = struct{}{}

		trimmed := bytes.TrimSpace([]byte(task.Params))
		if len(trimmed) == 0 {
			return nil, fmt.Errorf("plan task params is empty: action_id=%s", task.ActionID)
		}

		var param PlanNodeTaskParam
		if err := json.Unmarshal(trimmed, &param); err != nil {
			return nil, fmt.Errorf("decode plan task params failed: action_id=%s", task.ActionID)
		}
		if param.BlockID == "" || param.Kind.Validate() != nil {
			return nil, fmt.Errorf("invalid plan task params: action_id=%s block_id=%s", task.ActionID, param.BlockID)
		}

		dependOn := append([]string(nil), param.DependOn...)
		if len(dependOn) == 0 && len(task.DependOn) > 0 {
			dependOn = append([]string(nil), []string(task.DependOn)...)
		}

		nodes = append(nodes, PlanNode{
			ID:           task.ActionID,
			BlockID:      param.BlockID,
			Kind:         param.Kind,
			Block:        param.Block,
			Prior:        param.Prior,
			DependOn:     dependOn,
			EffectiveCBD: param.EffectiveCBD,
		})
	}

	sort.Slice(nodes, func(i, j int) bool {
		ni, errI := strconv.Atoi(nodes[i].ID)
		nj, errJ := strconv.Atoi(nodes[j].ID)
		if errI == nil && errJ == nil {
			return ni < nj
		}
		return nodes[i].ID < nodes[j].ID
	})
	return nodes, nil
}
