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
	"encoding/json"
	"testing"

	coreasync "hcm/pkg/api/core/async"
	"hcm/pkg/criteria/enumor"
	tabletypes "hcm/pkg/dal/table/types"
	"hcm/pkg/iac/iacstate"
	"hcm/pkg/iacparser"
	"hcm/pkg/kit"

	"github.com/stretchr/testify/require"
)

func TestTranslateTaskResults(t *testing.T) {
	t.Run("success tasks preserve tri-state has_diff and replacement fields", func(t *testing.T) {
		tasks := []coreasync.AsyncFlowTask{
			{
				ActionID: "1",
				State:    enumor.TaskSuccess,
				Result:   tabletypes.JsonField(`{"has_diff":true,"planned_state":{"cidr":"10.0.0.0/16"},"replace_paths":["zone"],"triggered_by":["sg"],"unknown_paths":["id"]}`),
			},
			{
				ActionID: "2",
				State:    enumor.TaskSuccess,
				Result:   tabletypes.JsonField(`{"has_diff":false,"planned_state":{"name":"same"}}`),
			},
			{
				ActionID: "3",
				State:    enumor.TaskSuccess,
				Result:   tabletypes.JsonField(`{"planned_state":{"name":"nil_diff"}}`),
			},
			{
				ActionID: "4",
				State:    enumor.TaskSuccess,
				Result:   tabletypes.JsonField(`{"has_diff":null}`),
			},
			{
				ActionID: "5",
				State:    enumor.TaskSuccess,
				Result:   tabletypes.JsonField(`null`),
			},
			{
				ActionID: "6",
				State:    enumor.TaskSuccess,
				Result:   "",
			},
		}

		got, err := TranslateTaskResults(tasks)
		require.NoError(t, err)
		require.Len(t, got, 6)

		require.Equal(t, enumor.TaskSuccess, got["1"].Status)
		require.NotNil(t, got["1"].HasDiff)
		require.True(t, *got["1"].HasDiff)
		require.Equal(t, map[string]any{"cidr": "10.0.0.0/16"}, got["1"].PlannedState)
		require.Equal(t, []string{"zone"}, got["1"].ReplacePaths)
		require.Equal(t, []string{"sg"}, got["1"].TriggeredBy)
		require.Equal(t, []string{"id"}, got["1"].UnknownPaths)

		require.Equal(t, enumor.TaskSuccess, got["2"].Status)
		require.NotNil(t, got["2"].HasDiff)
		require.False(t, *got["2"].HasDiff)

		require.Equal(t, enumor.TaskSuccess, got["3"].Status)
		require.Nil(t, got["3"].HasDiff)
		require.Equal(t, map[string]any{"name": "nil_diff"}, got["3"].PlannedState)

		require.Equal(t, enumor.TaskSuccess, got["4"].Status)
		require.Nil(t, got["4"].HasDiff)

		require.Equal(t, enumor.TaskSuccess, got["5"].Status)
		require.Nil(t, got["5"].HasDiff)

		require.Equal(t, enumor.TaskSuccess, got["6"].Status)
		require.Nil(t, got["6"].HasDiff)
	})

	t.Run("non-success task states are rejected by SynthesizePlan", func(t *testing.T) {
		for _, state := range []enumor.TaskState{enumor.TaskFailed, enumor.TaskCancel, enumor.TaskRunning} {
			got, err := TranslateTaskResults([]coreasync.AsyncFlowTask{
				{ActionID: "1", State: state},
			})
			require.NoError(t, err)
			require.NotEqual(t, enumor.TaskSuccess, got["1"].Status)

			_, synthErr := SynthesizePlan(kit.New(), []PlanNode{resourceNode("web", nil)}, got, nil)
			require.Error(t, synthErr)
		}
	})

	t.Run("invalid result json returns sanitized decode error without leaking payload", func(t *testing.T) {
		_, err := TranslateTaskResults([]coreasync.AsyncFlowTask{
			{
				ActionID: "7",
				State:    enumor.TaskSuccess,
				Result:   tabletypes.JsonField(`{"secret":"` + secretValue + `"`),
			},
		})
		require.Error(t, err)
		require.ErrorContains(t, err, "action_id=7")
		assertNoSecret(t, err)
	})

	t.Run("missing or duplicate action_id rejected", func(t *testing.T) {
		_, err := TranslateTaskResults([]coreasync.AsyncFlowTask{{State: enumor.TaskSuccess}})
		require.Error(t, err)

		_, err = TranslateTaskResults([]coreasync.AsyncFlowTask{
			{ActionID: "1", State: enumor.TaskSuccess},
			{ActionID: "1", State: enumor.TaskSuccess},
		})
		require.Error(t, err)
		require.ErrorContains(t, err, "action_id=1")
	})
}

func TestRestorePlanNodesFromTasks(t *testing.T) {
	mustJSON := func(v any) tabletypes.JsonField {
		raw, err := json.Marshal(v)
		require.NoError(t, err)
		return tabletypes.JsonField(raw)
	}

	t.Run("restores full plan nodes sorted by numeric action_id", func(t *testing.T) {
		tasks := []coreasync.AsyncFlowTask{
			{
				ActionID: "10",
				DependOn: tabletypes.StringArray{"2"},
				Params: mustJSON(&PlanNodeTaskParam{
					BlockID:      "tencentcloud_cvm.app",
					Kind:         enumor.BlockKindResource,
					DependOn:     []string{"2"},
					Block:        &iacparser.Block{BlockID: "tencentcloud_cvm.app", Kind: enumor.BlockKindResource, DependsOn: []string{"tencentcloud_subnet.sub"}},
					Prior:        &iacstate.StateObject{State: map[string]any{"name": "old"}, DependsOn: []string{"tencentcloud_subnet.sub"}},
					EffectiveCBD: true,
					TaskDetailID: "td-10",
				}),
			},
			{
				ActionID: "2",
				Params: mustJSON(&PlanNodeTaskParam{
					BlockID:      "tencentcloud_subnet.sub",
					Kind:         enumor.BlockKindResource,
					DependOn:     []string{"1"},
					Block:        &iacparser.Block{BlockID: "tencentcloud_subnet.sub", Kind: enumor.BlockKindResource},
					TaskDetailID: "td-2",
				}),
			},
			{
				ActionID: "1",
				Params: mustJSON(&PlanNodeTaskParam{
					BlockID:      "old_orphan",
					Kind:         enumor.BlockKindResource,
					Prior:        &iacstate.StateObject{State: map[string]any{"id": "orphan-1"}},
					TaskDetailID: "td-1",
				}),
			},
		}

		nodes, err := RestorePlanNodesFromTasks(tasks)
		require.NoError(t, err)
		require.Len(t, nodes, 3)

		require.Equal(t, "1", nodes[0].ID)
		require.Equal(t, "old_orphan", nodes[0].BlockID)
		require.Nil(t, nodes[0].Block)
		require.NotNil(t, nodes[0].Prior)

		require.Equal(t, "2", nodes[1].ID)
		require.Equal(t, "tencentcloud_subnet.sub", nodes[1].BlockID)
		require.Equal(t, []string{"1"}, nodes[1].DependOn)

		require.Equal(t, "10", nodes[2].ID)
		require.Equal(t, "tencentcloud_cvm.app", nodes[2].BlockID)
		require.Equal(t, []string{"2"}, nodes[2].DependOn)
		require.True(t, nodes[2].EffectiveCBD)
		require.Equal(t, []string{"tencentcloud_subnet.sub"}, nodes[2].Block.DependsOn)
		require.Equal(t, []string{"tencentcloud_subnet.sub"}, nodes[2].Prior.DependsOn)
	})

	t.Run("invalid params json returns sanitized error without leaking secret", func(t *testing.T) {
		_, err := RestorePlanNodesFromTasks([]coreasync.AsyncFlowTask{
			{
				ActionID: "3",
				Params:   tabletypes.JsonField(`{"private":"` + secretValue + `"`),
			},
		})
		require.Error(t, err)
		require.ErrorContains(t, err, "action_id=3")
		assertNoSecret(t, err)
	})

	t.Run("empty params or invalid kind rejected", func(t *testing.T) {
		_, err := RestorePlanNodesFromTasks([]coreasync.AsyncFlowTask{
			{ActionID: "1", Params: ""},
		})
		require.Error(t, err)

		_, err = RestorePlanNodesFromTasks([]coreasync.AsyncFlowTask{
			{ActionID: "2", Params: mustJSON(&PlanNodeTaskParam{BlockID: "b", Kind: "bad"})},
		})
		require.Error(t, err)
	})
}
