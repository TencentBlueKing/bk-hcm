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

	"hcm/cmd/iac-server/logics/orchestrator/common"
	coreiac "hcm/pkg/api/core/iac"
	"hcm/pkg/criteria/enumor"
	"hcm/pkg/iac/iacstate"
	"hcm/pkg/iacparser"
	"hcm/pkg/kit"
	"hcm/pkg/tools/converter"

	"github.com/stretchr/testify/require"
)

func TestSynthesizePlanActions(t *testing.T) {
	same := map[string]any{"cidr": "10.0.0.0/16"}
	prior := &iacstate.StateObject{State: map[string]any{"cidr": "10.0.0.0/16"}}

	nodes := []PlanNode{
		{ID: "1", BlockID: "web", Kind: enumor.BlockKindResource, EffectiveCBD: true, Prior: prior,
			Block: &iacparser.Block{BlockID: "web", Kind: enumor.BlockKindResource}},
		{ID: "2", BlockID: "db", Kind: enumor.BlockKindResource, Prior: prior,
			Block: &iacparser.Block{BlockID: "db", Kind: enumor.BlockKindResource}},
		{ID: "3", BlockID: "imp_done", Kind: enumor.BlockKindImport, Prior: prior,
			Block: &iacparser.Block{BlockID: "imp_done", Kind: enumor.BlockKindImport}},
		{ID: "4", BlockID: "imp_todo", Kind: enumor.BlockKindImport,
			Block: &iacparser.Block{BlockID: "imp_todo", Kind: enumor.BlockKindImport}},
		{ID: "5", BlockID: "zone", Kind: enumor.BlockKindData,
			Block: &iacparser.Block{BlockID: "zone", Kind: enumor.BlockKindData}},
		{ID: "6", BlockID: "eip", Kind: enumor.BlockKindResource,
			Block: &iacparser.Block{BlockID: "eip", Kind: enumor.BlockKindResource}},
		{ID: "7", BlockID: "sg_drift", Kind: enumor.BlockKindResource, Prior: prior,
			Block: &iacparser.Block{BlockID: "sg_drift", Kind: enumor.BlockKindResource}},
		{ID: "8", BlockID: "old_cvm", Kind: enumor.BlockKindResource},
		{ID: "9", BlockID: "old_zone", Kind: enumor.BlockKindData},
	}
	results := map[string]PlanTaskResult{
		"1": {Status: enumor.TaskSuccess, PlanNodeTaskResult: coreiac.PlanNodeTaskResult{TriggeredBy: []string{"sg"}}},
		"2": {Status: enumor.TaskSuccess, PlanNodeTaskResult: coreiac.PlanNodeTaskResult{ReplacePaths: []string{"engine_version"}}},
		"3": {Status: enumor.TaskSuccess},
		"4": {Status: enumor.TaskSuccess},
		"5": {Status: enumor.TaskSuccess},
		"6": {Status: enumor.TaskSuccess},
		"7": {Status: enumor.TaskSuccess, PlanNodeTaskResult: coreiac.PlanNodeTaskResult{HasDiff: converter.ValToPtr(true), PlannedState: same}},
	}

	got, err := SynthesizePlan(kit.New(), nodes, results, nil)
	require.NoError(t, err)
	require.Equal(t, []PlanRecord{
		{BlockID: "web", Kind: enumor.BlockKindResource, Action: enumor.ApplyActionCreateThenDelete, TriggeredBy: []string{"sg"}},
		{BlockID: "db", Kind: enumor.BlockKindResource, Action: enumor.ApplyActionDeleteThenCreate, ReplacePaths: []string{"engine_version"}},
		{BlockID: "imp_done", Kind: enumor.BlockKindImport, Action: enumor.ApplyActionNoOp},
		{BlockID: "imp_todo", Kind: enumor.BlockKindImport, Action: enumor.ApplyActionImport},
		{BlockID: "zone", Kind: enumor.BlockKindData, Action: enumor.ApplyActionRead},
		{BlockID: "eip", Kind: enumor.BlockKindResource, Action: enumor.ApplyActionCreate},
		{BlockID: "sg_drift", Kind: enumor.BlockKindResource, Action: enumor.ApplyActionUpdate},
		{BlockID: "old_cvm", Kind: enumor.BlockKindResource, Action: enumor.ApplyActionDelete},
		{BlockID: "old_zone", Kind: enumor.BlockKindData, Action: enumor.ApplyActionForget},
	}, got)
}

func TestPlanTaskResultHasDiffJSON(t *testing.T) {
	encoded, err := json.Marshal(PlanTaskResult{Status: enumor.TaskSuccess})
	require.NoError(t, err)
	require.Contains(t, string(encoded), `"has_diff":null`)

	tests := []struct {
		name    string
		raw     string
		wantNil bool
		want    bool
	}{
		{name: "true", raw: `{"status":"success","has_diff":true}`, want: true},
		{name: "false", raw: `{"status":"success","has_diff":false}`},
		{name: "missing", raw: `{"status":"success"}`, wantNil: true},
		{name: "null", raw: `{"status":"success","has_diff":null}`, wantNil: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var got PlanTaskResult
			require.NoError(t, json.Unmarshal([]byte(tt.raw), &got))
			if tt.wantNil {
				require.Nil(t, got.HasDiff)
				return
			}
			require.NotNil(t, got.HasDiff)
			require.Equal(t, tt.want, *got.HasDiff)
		})
	}
}

func TestSynthesizePlanHasDiffFallback(t *testing.T) {
	same := map[string]any{"cidr": "10.0.0.0/16"}
	different := map[string]any{"cidr": "10.1.0.0/16"}
	prior := &iacstate.StateObject{State: map[string]any{"cidr": "10.0.0.0/16"}, Private: secretValue}

	tests := []struct {
		name    string
		node    PlanNode
		result  PlanTaskResult
		want    enumor.ApplyAction
		wantErr string
	}{
		{
			name:   "explicit true overrides equal state",
			node:   resourceNode("sg_drift", prior),
			result: PlanTaskResult{Status: enumor.TaskSuccess, PlanNodeTaskResult: coreiac.PlanNodeTaskResult{HasDiff: converter.ValToPtr(true), PlannedState: same}},
			want:   enumor.ApplyActionUpdate,
		},
		{
			name:   "explicit false overrides different state",
			node:   resourceNode("sg_quiet", prior),
			result: PlanTaskResult{Status: enumor.TaskSuccess, PlanNodeTaskResult: coreiac.PlanNodeTaskResult{HasDiff: converter.ValToPtr(false), PlannedState: different}},
			want:   enumor.ApplyActionNoOp,
		},
		{
			name:   "nil has_diff equal state is noop",
			node:   resourceNode("eip", prior),
			result: PlanTaskResult{Status: enumor.TaskSuccess, PlanNodeTaskResult: coreiac.PlanNodeTaskResult{PlannedState: same}},
			want:   enumor.ApplyActionNoOp,
		},
		{
			name:   "nil has_diff numeric int and float64 compare equal",
			node:   resourceNode("num", &iacstate.StateObject{State: map[string]any{"count": 2}}),
			result: PlanTaskResult{Status: enumor.TaskSuccess, PlanNodeTaskResult: coreiac.PlanNodeTaskResult{PlannedState: map[string]any{"count": float64(2)}}},
			want:   enumor.ApplyActionNoOp,
		},
		{
			name:   "nil has_diff different state is update",
			node:   resourceNode("subnet", prior),
			result: PlanTaskResult{Status: enumor.TaskSuccess, PlanNodeTaskResult: coreiac.PlanNodeTaskResult{PlannedState: different}},
			want:   enumor.ApplyActionUpdate,
		},
		{
			name:   "nil has_diff unknown paths is update",
			node:   resourceNode("cvm", prior),
			result: PlanTaskResult{Status: enumor.TaskSuccess, PlanNodeTaskResult: coreiac.PlanNodeTaskResult{PlannedState: same, UnknownPaths: []string{"tags"}}},
			want:   enumor.ApplyActionUpdate,
		},
		{
			name:    "encode failure does not leak state values",
			node:    resourceNode("secret", &iacstate.StateObject{State: map[string]any{"password": secretValue, "bad": func() {}}}),
			result:  PlanTaskResult{Status: enumor.TaskSuccess, PlanNodeTaskResult: coreiac.PlanNodeTaskResult{PlannedState: same}},
			wantErr: "secret",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := SynthesizePlan(kit.New(), []PlanNode{tt.node},
				map[string]PlanTaskResult{tt.node.ID: tt.result}, nil)
			if tt.wantErr != "" {
				require.Nil(t, got)
				require.ErrorContains(t, err, tt.wantErr)
				assertNoSecret(t, err)
				return
			}
			require.NoError(t, err)
			require.Equal(t, tt.want, got[0].Action)
		})
	}
}

func TestSynthesizePlanRequiresSucceededResult(t *testing.T) {
	node := resourceNode("web", &iacstate.StateObject{State: map[string]any{}})
	tests := []struct {
		name    string
		results map[string]PlanTaskResult
	}{
		{name: "missing", results: map[string]PlanTaskResult{}},
		{name: "failed", results: map[string]PlanTaskResult{"1": {Status: enumor.TaskFailed}}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := SynthesizePlan(kit.New(), []PlanNode{node}, tt.results, nil)
			require.Nil(t, got)
			require.ErrorContains(t, err, "web")
		})
	}

	got, err := SynthesizePlan(kit.New(), []PlanNode{{BlockID: "old_cvm", Kind: enumor.BlockKindResource}}, nil, nil)
	require.NoError(t, err)
	require.Equal(t, enumor.ApplyActionDelete, got[0].Action)
}

func TestSynthesizePlanDeposedDeletes(t *testing.T) {
	states := []*iacstate.StateRecord{
		{
			BlockID: "deposed_only",
			Kind:    enumor.IacStateKindResource,
			Deposed: map[string]*iacstate.StateObject{
				"d_00000100": {State: map[string]any{"password": secretValue}},
			},
		},
		{
			BlockID: "b",
			Kind:    enumor.IacStateKindResource,
			Deposed: map[string]*iacstate.StateObject{
				"d2": {},
				"d1": {},
			},
		},
		{
			BlockID:          "staging_ignored",
			Kind:             enumor.IacStateKindResource,
			ImportFromSpecID: "spec-1",
			Deposed:          map[string]*iacstate.StateObject{"d_stage": {}},
		},
	}
	got, err := SynthesizePlan(kit.New(), nil, nil, states)
	require.NoError(t, err)
	require.Equal(t, []PlanRecord{
		{BlockID: "b", Kind: enumor.BlockKindResource, Action: enumor.ApplyActionDelete, DeposedKey: "d1"},
		{BlockID: "b", Kind: enumor.BlockKindResource, Action: enumor.ApplyActionDelete, DeposedKey: "d2"},
		{BlockID: "deposed_only", Kind: enumor.BlockKindResource, Action: enumor.ApplyActionDelete, DeposedKey: "d_00000100"},
	}, got)
	for _, rec := range got {
		require.NotContains(t, rec.DeposedKey, secretValue)
	}
}

func TestPreventDestroyBlocksDestroyActions(t *testing.T) {
	actions := []enumor.ApplyAction{
		enumor.ApplyActionDelete,
		enumor.ApplyActionCreateThenDelete,
		enumor.ApplyActionDeleteThenCreate,
	}
	for _, action := range actions {
		t.Run(string(action), func(t *testing.T) {
			block := &iacparser.Block{
				BlockID: "db", Kind: enumor.BlockKindResource,
				Lifecycle: &iacparser.Lifecycle{PreventDestroy: true},
				Config:    map[string]any{"password": secretValue},
			}
			err := preventDestroyErrorIfAny(kit.New(), "db", block, action)
			require.ErrorIs(t, err, common.ErrPreventDestroy)
			require.ErrorContains(t, err, "db")
			require.ErrorContains(t, err, string(action))
			assertNoSecret(t, err)
		})
	}

	prior := &iacstate.StateObject{State: map[string]any{"engine": "5.7"}}
	for _, tt := range []struct {
		name   string
		cbd    bool
		action enumor.ApplyAction
	}{
		{name: "delete then create", action: enumor.ApplyActionDeleteThenCreate},
		{name: "create then delete", cbd: true, action: enumor.ApplyActionCreateThenDelete},
	} {
		t.Run(tt.name, func(t *testing.T) {
			node := PlanNode{
				ID: "1", BlockID: "db", Kind: enumor.BlockKindResource, Prior: prior, EffectiveCBD: tt.cbd,
				Block: &iacparser.Block{
					BlockID: "db", Kind: enumor.BlockKindResource,
					Lifecycle: &iacparser.Lifecycle{PreventDestroy: true},
					Config:    map[string]any{"password": secretValue},
				},
			}
			got, err := SynthesizePlan(kit.New(), []PlanNode{node}, map[string]PlanTaskResult{
				"1": {Status: enumor.TaskSuccess, PlanNodeTaskResult: coreiac.PlanNodeTaskResult{ReplacePaths: []string{"engine"}}},
			}, nil)
			require.Nil(t, got)
			require.ErrorIs(t, err, common.ErrPreventDestroy)
			require.ErrorContains(t, err, string(tt.action))
			assertNoSecret(t, err)
		})
	}

	node := resourceNode("sg", prior)
	node.Block.Lifecycle = &iacparser.Lifecycle{PreventDestroy: true}
	got, err := SynthesizePlan(kit.New(), []PlanNode{node}, map[string]PlanTaskResult{
		node.ID: {Status: enumor.TaskSuccess, PlanNodeTaskResult: coreiac.PlanNodeTaskResult{HasDiff: converter.ValToPtr(true)}},
	}, nil)
	require.NoError(t, err)
	require.Equal(t, enumor.ApplyActionUpdate, got[0].Action)
}

func TestSynthesizePlanImportAndResourceCoexist(t *testing.T) {
	blocks := []*iacparser.Block{
		{BlockID: "import.tencentcloud_vpc.legacy", Kind: enumor.BlockKindImport},
		{
			BlockID:   "tencentcloud_vpc.legacy",
			Kind:      enumor.BlockKindResource,
			DependsOn: []string{"import.tencentcloud_vpc.legacy"},
		},
		{BlockID: "module.net.import.tencentcloud_vpc.v", Kind: enumor.BlockKindImport},
		{
			BlockID:   "module.net.tencentcloud_vpc.v",
			Kind:      enumor.BlockKindResource,
			DependsOn: []string{"module.net.import.tencentcloud_vpc.v"},
		},
		{
			BlockID:   "tencentcloud_subnet.app",
			Kind:      enumor.BlockKindResource,
			DependsOn: []string{"import.tencentcloud_vpc.legacy"},
		},
	}

	t.Run("first run imports target and sets matching resource to noop", func(t *testing.T) {
		kt := kit.New()
		nodes, err := BuildPlanGraph(kt, blocks, nil)
		require.NoError(t, err)

		results := succeededResults(nodes, nil)
		got, err := SynthesizePlan(kt, nodes, results, nil)
		require.NoError(t, err)
		require.Equal(t, []PlanRecord{
			{BlockID: "import.tencentcloud_vpc.legacy", Kind: enumor.BlockKindImport, Action: enumor.ApplyActionImport},
			{BlockID: "tencentcloud_vpc.legacy", Kind: enumor.BlockKindResource, Action: enumor.ApplyActionNoOp},
			{BlockID: "module.net.import.tencentcloud_vpc.v", Kind: enumor.BlockKindImport, Action: enumor.ApplyActionImport},
			{BlockID: "module.net.tencentcloud_vpc.v", Kind: enumor.BlockKindResource, Action: enumor.ApplyActionNoOp},
			{BlockID: "tencentcloud_subnet.app", Kind: enumor.BlockKindResource, Action: enumor.ApplyActionCreate},
		}, got)
	})

	t.Run("subsequent run keeps import noop and updates resource normally", func(t *testing.T) {
		kt := kit.New()
		legacyPrior := &iacstate.StateObject{State: map[string]any{"name": "old"}}
		modPrior := &iacstate.StateObject{State: map[string]any{"name": "same"}}
		states := []*iacstate.StateRecord{
			{BlockID: "tencentcloud_vpc.legacy", Kind: enumor.IacStateKindResource, Current: legacyPrior},
			{BlockID: "module.net.tencentcloud_vpc.v", Kind: enumor.IacStateKindResource, Current: modPrior},
		}

		nodes, err := BuildPlanGraph(kt, blocks, states)
		require.NoError(t, err)

		results := succeededResults(nodes, map[string]map[string]any{
			"tencentcloud_vpc.legacy":       {"name": "new"},
			"module.net.tencentcloud_vpc.v": {"name": "same"},
		})
		got, err := SynthesizePlan(kt, nodes, results, states)
		require.NoError(t, err)
		require.Equal(t, []PlanRecord{
			{BlockID: "import.tencentcloud_vpc.legacy", Kind: enumor.BlockKindImport, Action: enumor.ApplyActionNoOp},
			{BlockID: "tencentcloud_vpc.legacy", Kind: enumor.BlockKindResource, Action: enumor.ApplyActionUpdate},
			{BlockID: "module.net.import.tencentcloud_vpc.v", Kind: enumor.BlockKindImport, Action: enumor.ApplyActionNoOp},
			{BlockID: "module.net.tencentcloud_vpc.v", Kind: enumor.BlockKindResource, Action: enumor.ApplyActionNoOp},
			{BlockID: "tencentcloud_subnet.app", Kind: enumor.BlockKindResource, Action: enumor.ApplyActionCreate},
		}, got)
	})
}

func resourceNode(blockID string, prior *iacstate.StateObject) PlanNode {
	return PlanNode{
		ID:      "1",
		BlockID: blockID,
		Kind:    enumor.BlockKindResource,
		Prior:   prior,
		Block:   &iacparser.Block{BlockID: blockID, Kind: enumor.BlockKindResource},
	}
}

func succeededResults(nodes []PlanNode, planned map[string]map[string]any) map[string]PlanTaskResult {
	results := make(map[string]PlanTaskResult, len(nodes))
	for _, node := range nodes {
		if node.Block == nil {
			continue
		}
		result := PlanTaskResult{Status: enumor.TaskSuccess}
		if state, ok := planned[node.BlockID]; ok {
			result.PlannedState = state
		}
		results[node.ID] = result
	}
	return results
}
