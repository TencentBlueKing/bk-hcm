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

package apply

import (
	"encoding/json"
	"fmt"
	"sort"
	"testing"
	"time"

	"hcm/cmd/iac-server/logics/orchestrator/common"
	"hcm/cmd/iac-server/logics/orchestrator/plan"
	"hcm/pkg/criteria/enumor"
	"hcm/pkg/iac/iacstate"
	"hcm/pkg/iacparser"
	"hcm/pkg/kit"
	"hcm/pkg/tools/slice"

	"github.com/stretchr/testify/require"
)

const (
	applyExampleRunID = "000001a9"
	applyExampleKey   = "d_000001a9"
	applyMatrixRunID  = "r1"
	applyMatrixKey    = "d_r1"

	exSG          = "tencentcloud_security_group.sg"
	exListenerNew = "tencentcloud_clb_listener.https"
	exWeb         = "tencentcloud_instance.web"
	exBind        = "tencentcloud_clb_attachment.bind"
	exListenerOld = "tencentcloud_clb_listener.http"
	exOldBind     = "tencentcloud_clb_attachment.old"
	exZone        = "data.tencentcloud_availability_zones.gz"
)

func TestStateObjectRoundTrip(t *testing.T) {
	in := iacstate.StateObject{
		Plugin:           "tencentcloud",
		PluginInstanceID: "pi-1",
		Type:             "tencentcloud_instance",
		State:            map[string]any{"name": "web"},
		DependsOn:        []string{"sg"},
		Private:          "opaque-private",
		Identity:         map[string]any{"id": "ins-1"},
		ProviderConfig:   map[string]any{"region": "ap-guangzhou"},
	}
	body, err := json.Marshal(in)
	require.NoError(t, err)
	var got iacstate.StateObject
	require.NoError(t, json.Unmarshal(body, &got))
	require.Equal(t, in, got)

	var minimal iacstate.StateObject
	require.NoError(t, json.Unmarshal([]byte(`{"state":{"name":"web"}}`), &minimal))
	require.Empty(t, minimal.DependsOn)
	require.Empty(t, minimal.Plugin)
	require.Empty(t, minimal.PluginInstanceID)
}

func TestBuildApplyGraphExample(t *testing.T) {
	// Seven-instance scenario covering CBD replacement, in-place rebinding, orphan deletion,
	// and orphan data forget: 5 layers, 9 nodes, 8 edges after transitive reduction:
	//
	//   old_bind#destroy ─┬─> data_zone#forget
	//                     └─> web#destroy ──────────────> sg#destroy
	//   sg#apply ─> web#apply ─┐
	//   listener_new#apply ─> bind#apply ─┬─> listener_old#destroy
	//                                     └─> web#destroy
	//
	// Pruned redundant direct edges: sg#apply -> sg#destroy, web#apply -> sg#destroy, web#apply -> web#destroy.
	in := exampleApplyInput()
	before, err := json.Marshal(in.PlanNodes)
	require.NoError(t, err)

	nodes, err := BuildApplyGraph(kit.New(), in)
	require.NoError(t, err)
	after, err := json.Marshal(in.PlanNodes)
	require.NoError(t, err)
	require.JSONEq(t, string(before), string(after))
	require.Len(t, nodes, 9)
	require.Len(t, applyEdgeList(nodes), 8)

	key := applyExampleKey
	sgApply := exSG + "#apply@" + key
	sgDestroy := exSG + "#destroy@" + key
	webApply := exWeb + "#apply@" + key
	webDestroy := exWeb + "#destroy@" + key
	want := []string{
		exOldBind + "#destroy -> " + exZone + "#forget",
		exOldBind + "#destroy -> " + webDestroy,
		sgApply + " -> " + webApply,
		exListenerNew + "#apply -> " + exBind + "#apply",
		webApply + " -> " + exBind + "#apply",
		exBind + "#apply -> " + exListenerOld + "#destroy",
		exBind + "#apply -> " + webDestroy,
		webDestroy + " -> " + sgDestroy,
	}
	require.ElementsMatch(t, want, applyEdgeList(nodes))
	absent := []string{
		sgApply + " -> " + sgDestroy,
		webApply + " -> " + sgDestroy,
		webApply + " -> " + webDestroy,
	}
	got := applyEdgeList(nodes)
	for _, edge := range absent {
		require.NotContains(t, got, edge)
	}

	again, err := BuildApplyGraph(kit.New(), in)
	require.NoError(t, err)
	require.Equal(t, nodes, again)
}

func TestBuildApplyGraphSplitAndInvalid(t *testing.T) {
	t.Run("cbd shares derived deposed key", func(t *testing.T) {
		in := ApplyBuildInput{
			RunID: applyExampleRunID,
			PlanNodes: []plan.PlanNode{
				{BlockID: "sg", Kind: enumor.BlockKindResource, Block: &iacparser.Block{
					BlockID: "sg", Kind: enumor.BlockKindResource,
				}, Prior: &iacstate.StateObject{}},
			},
			PlanRecords: []plan.PlanRecord{{
				BlockID: "sg", Kind: enumor.BlockKindResource, Action: enumor.ApplyActionCreateThenDelete,
			}},
		}
		nodes, err := BuildApplyGraph(kit.New(), in)
		require.NoError(t, err)
		require.Len(t, nodes, 2)
		for _, node := range nodes {
			require.Equal(t, applyExampleKey, node.DeposedKey)
			require.NotNil(t, node.Block)
		}
	})

	t.Run("historical deposed keeps the stored key", func(t *testing.T) {
		obj := &iacstate.StateObject{
			DependsOn: []string{"sg"},
			State:     map[string]any{"secret": "do-not-log"},
			Plugin:    "tencentcloud",
		}
		in := ApplyBuildInput{
			PlanRecords: []plan.PlanRecord{{
				BlockID: "tencentcloud_instance.old", Kind: enumor.BlockKindResource,
				Action: enumor.ApplyActionDelete, DeposedKey: "d_00000100",
			}},
			States: []*iacstate.StateRecord{
				{
					BlockID: "tencentcloud_instance.old",
					Kind:    enumor.IacStateKindResource,
					Deposed: map[string]*iacstate.StateObject{
						"d_00000100": obj,
					},
				},
			},
		}
		nodes, err := BuildApplyGraph(kit.New(), in)
		require.NoError(t, err)
		require.Len(t, nodes, 1)
		require.Nil(t, nodes[0].Block)
		require.Equal(t, "d_00000100", nodes[0].DeposedKey)
		require.Same(t, obj, nodes[0].Prior)
		require.Equal(t, enumor.ApplyOpDestroy, nodes[0].Op)
	})

	t.Run("all noop returns an empty slice", func(t *testing.T) {
		nodes, err := BuildApplyGraph(kit.New(), ApplyBuildInput{
			PlanRecords: []plan.PlanRecord{{
				BlockID: "sg", Kind: enumor.BlockKindResource, Action: enumor.ApplyActionNoOp,
			}},
		})
		require.NoError(t, err)
		require.NotNil(t, nodes)
		require.Empty(t, nodes)
	})

	t.Run("empty run id is accepted without create then delete", func(t *testing.T) {
		nodes, err := BuildApplyGraph(kit.New(), buildInstances("", []applyInst{{
			id: "sg", action: enumor.ApplyActionCreate,
		}}))
		require.NoError(t, err)
		require.Len(t, nodes, 1)
		require.Empty(t, nodes[0].DeposedKey)
	})

	secret := "super-secret-state"
	tests := []struct {
		name    string
		in      ApplyBuildInput
		blockID string
		key     string
	}{
		{
			name: "create then delete requires a run id",
			in: buildInstances("", []applyInst{{
				id: "sg", action: enumor.ApplyActionCreateThenDelete, oldDeps: []string{"secret"},
			}}),
		},
		{
			name: "planned record without a plan node",
			in: ApplyBuildInput{PlanRecords: []plan.PlanRecord{{
				BlockID: "missing", Kind: enumor.BlockKindResource, Action: enumor.ApplyActionCreate,
			}}},
			blockID: "missing",
		},
		{
			name: "historical deposed object is missing",
			in: ApplyBuildInput{
				PlanRecords: []plan.PlanRecord{{
					BlockID: "old", Kind: enumor.BlockKindResource,
					Action: enumor.ApplyActionDelete, DeposedKey: "d_missing",
				}},
				States: []*iacstate.StateRecord{
					{
						BlockID: "old",
						Kind:    enumor.IacStateKindResource,
						Deposed: map[string]*iacstate.StateObject{
							"other": {State: map[string]any{"v": secret}},
						},
					},
				},
			},
			blockID: "old",
			key:     "d_missing",
		},
		{
			name: "cbd derived deposed key collides with existing deposed state",
			in: ApplyBuildInput{
				RunID: applyExampleRunID,
				PlanNodes: []plan.PlanNode{{
					BlockID: "sg", Kind: enumor.BlockKindResource,
					Block: &iacparser.Block{BlockID: "sg", Kind: enumor.BlockKindResource},
					Prior: &iacstate.StateObject{},
				}},
				PlanRecords: []plan.PlanRecord{{
					BlockID: "sg", Kind: enumor.BlockKindResource, Action: enumor.ApplyActionCreateThenDelete,
				}},
				States: []*iacstate.StateRecord{{
					BlockID: "sg",
					Kind:    enumor.IacStateKindResource,
					Deposed: map[string]*iacstate.StateObject{
						applyExampleKey: {State: map[string]any{"v": secret}},
					},
				}},
			},
			blockID: "sg",
			key:     applyExampleKey,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := BuildApplyGraph(kit.New(), tt.in)
			require.Error(t, err)
			require.NotContains(t, err.Error(), secret)
			if tt.blockID != "" {
				require.Contains(t, err.Error(), tt.blockID)
			}
			if tt.key != "" {
				require.Contains(t, err.Error(), tt.key)
			}
		})
	}
}

func TestBuildApplyGraphUVMatrix(t *testing.T) {
	// Representative U/V action and dependency combinations. Edges are direct predecessors after transitive reduction.
	tests := []struct {
		name  string
		run   string
		insts []applyInst
		edges []string
	}{
		{
			name: "cascade delete then create",
			insts: []applyInst{
				{id: "U", action: enumor.ApplyActionDeleteThenCreate},
				{id: "V", action: enumor.ApplyActionDeleteThenCreate, newDeps: []string{"U"}, oldDeps: []string{"U"}},
			},
			edges: []string{"V#destroy -> U#destroy", "U#destroy -> U#apply", "U#apply -> V#apply"},
		},
		{
			name: "cascade create then delete",
			run:  applyMatrixRunID,
			insts: []applyInst{
				{id: "U", action: enumor.ApplyActionCreateThenDelete},
				{id: "V", action: enumor.ApplyActionCreateThenDelete, newDeps: []string{"U"}, oldDeps: []string{"U"}},
			},
			edges: []string{
				"U#apply@" + applyMatrixKey + " -> V#apply@" + applyMatrixKey,
				"V#apply@" + applyMatrixKey + " -> V#destroy@" + applyMatrixKey,
				"V#destroy@" + applyMatrixKey + " -> U#destroy@" + applyMatrixKey,
			},
		},
		{
			name: "cbd upstream and dbc downstream",
			run:  applyMatrixRunID,
			insts: []applyInst{
				{id: "U", action: enumor.ApplyActionCreateThenDelete},
				{id: "V", action: enumor.ApplyActionDeleteThenCreate, newDeps: []string{"U"}, oldDeps: []string{"U"}},
			},
			edges: []string{
				"U#apply@" + applyMatrixKey + " -> V#apply",
				"V#destroy -> V#apply",
				"V#apply -> U#destroy@" + applyMatrixKey,
			},
		},
		{
			name: "cbd upstream and update downstream",
			run:  applyMatrixRunID,
			insts: []applyInst{
				{id: "U", action: enumor.ApplyActionCreateThenDelete},
				{id: "V", action: enumor.ApplyActionUpdate, newDeps: []string{"U"}, oldDeps: []string{"U"}},
			},
			edges: []string{
				"U#apply@" + applyMatrixKey + " -> V#apply",
				"V#apply -> U#destroy@" + applyMatrixKey,
			},
		},
		{
			name: "dbc upstream and update downstream",
			insts: []applyInst{
				{id: "U", action: enumor.ApplyActionDeleteThenCreate},
				{id: "V", action: enumor.ApplyActionUpdate, newDeps: []string{"U"}, oldDeps: []string{"U"}},
			},
			edges: []string{"U#destroy -> U#apply", "U#apply -> V#apply"},
		},
		{
			name: "delete downstream updates the old upstream",
			insts: []applyInst{
				{id: "U", action: enumor.ApplyActionUpdate},
				{id: "V", action: enumor.ApplyActionDelete, oldDeps: []string{"U"}},
			},
			edges: []string{"V#destroy -> U#apply"},
		},
		{
			name: "delete downstream forgets orphan data",
			insts: []applyInst{
				{id: "U", kind: enumor.BlockKindData, action: enumor.ApplyActionForget},
				{id: "V", action: enumor.ApplyActionDelete, oldDeps: []string{"U"}},
			},
			edges: []string{"V#destroy -> U#forget"},
		},
		{
			name: "rebuild changes its upstream",
			insts: []applyInst{
				{id: "U1", action: enumor.ApplyActionDelete},
				{id: "U2", action: enumor.ApplyActionCreate},
				{id: "V", action: enumor.ApplyActionDeleteThenCreate, newDeps: []string{"U2"}, oldDeps: []string{"U1"}},
			},
			edges: []string{"V#destroy -> U1#destroy", "U1#destroy -> V#apply", "U2#apply -> V#apply"},
		},
		{
			name: "update rebinds onto a new upstream",
			insts: []applyInst{
				{id: "U1", action: enumor.ApplyActionDelete},
				{id: "U2", action: enumor.ApplyActionCreate},
				{id: "V", action: enumor.ApplyActionUpdate, newDeps: []string{"U2"}, oldDeps: []string{"U1"}},
			},
			edges: []string{"U2#apply -> V#apply", "V#apply -> U1#destroy"},
		},
		{
			name: "delete the middle instance and depend directly",
			insts: []applyInst{
				{id: "U", action: enumor.ApplyActionUpdate},
				{id: "V", action: enumor.ApplyActionDelete, oldDeps: []string{"U"}},
				{id: "W", action: enumor.ApplyActionUpdate, newDeps: []string{"U"}, oldDeps: []string{"V"}},
			},
			edges: []string{"U#apply -> W#apply", "W#apply -> V#destroy"},
		},
		{
			name: "dependency reversal exempts cbd to dbc",
			run:  applyMatrixRunID,
			insts: []applyInst{
				{id: "U", action: enumor.ApplyActionDeleteThenCreate, newDeps: []string{"V"}},
				{id: "V", action: enumor.ApplyActionCreateThenDelete, oldDeps: []string{"U"}},
			},
			edges: []string{
				"U#destroy -> V#apply@" + applyMatrixKey,
				"V#apply@" + applyMatrixKey + " -> U#apply",
				"V#apply@" + applyMatrixKey + " -> V#destroy@" + applyMatrixKey,
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			nodes, err := BuildApplyGraph(kit.New(), buildInstances(tt.run, tt.insts))
			require.NoError(t, err)
			require.ElementsMatch(t, tt.edges, applyEdgeList(nodes))
		})
	}

	t.Run("two updates with a removed dependency have no edge", func(t *testing.T) {
		nodes, err := BuildApplyGraph(kit.New(), buildInstances("", []applyInst{
			{id: "U", action: enumor.ApplyActionUpdate},
			{id: "V", action: enumor.ApplyActionUpdate, oldDeps: []string{"U"}},
		}))
		require.NoError(t, err)
		require.Empty(t, applyEdgeList(nodes))
	})
}

func TestBuildApplyGraphDeferPropagationAndCycle(t *testing.T) {
	t.Run("cbd destroy pulls the orphan it used to depend on", func(t *testing.T) {
		nodes, err := BuildApplyGraph(kit.New(), buildInstances(applyMatrixRunID, []applyInst{
			{id: "A", action: enumor.ApplyActionCreateThenDelete, oldDeps: []string{"B"}},
			{id: "B", action: enumor.ApplyActionDelete},
		}))
		require.NoError(t, err)
		require.ElementsMatch(t, []string{
			"A#apply@" + applyMatrixKey + " -> A#destroy@" + applyMatrixKey,
			"A#destroy@" + applyMatrixKey + " -> B#destroy",
		}, applyEdgeList(nodes))
	})

	t.Run("mutual apply dependencies are a cycle", func(t *testing.T) {
		secret := "cycle-secret-state"
		in := buildInstances("", []applyInst{
			{id: "A", action: enumor.ApplyActionUpdate, newDeps: []string{"B"}},
			{id: "B", action: enumor.ApplyActionUpdate, newDeps: []string{"A"}},
		})
		in.PlanNodes[0].Prior.State = map[string]any{"v": secret}
		_, err := BuildApplyGraph(kit.New(), in)
		require.ErrorIs(t, err, common.ErrGraphCycle)
		require.Contains(t, err.Error(), "A#apply")
		require.Contains(t, err.Error(), "B#apply")
		require.NotContains(t, err.Error(), secret)
	})
}

func TestBenchmarkApplyInputShape(t *testing.T) {
	in := benchApplyInput()
	require.Len(t, in.PlanNodes, 1000)
	edges := 0
	for _, node := range in.PlanNodes {
		edges += len(node.Block.DependsOn)
	}
	require.Equal(t, 3000, edges)
}

func BenchmarkBuildApplyGraph(b *testing.B) {
	in := benchApplyInput()
	kt := kit.New()
	if _, err := BuildApplyGraph(kt, in); err != nil {
		b.Fatal(err)
	}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		start := time.Now()
		nodes, err := BuildApplyGraph(kt, in)
		elapsed := time.Since(start)
		if err != nil {
			b.Fatal(err)
		}
		if len(nodes) != 1000 {
			b.Fatalf("nodes = %d", len(nodes))
		}
		if elapsed > 35*time.Millisecond {
			b.Fatalf("build took %s, want < 35ms", elapsed)
		}
	}
}

type applyInst struct {
	id      string
	kind    enumor.BlockKind
	action  enumor.ApplyAction
	newDeps []string
	oldDeps []string
}

func buildInstances(runID string, insts []applyInst) ApplyBuildInput {
	nodes := make([]plan.PlanNode, 0, len(insts))
	records := make([]plan.PlanRecord, 0, len(insts))
	for _, inst := range insts {
		kind := inst.kind
		if kind == "" {
			kind = enumor.BlockKindResource
		}
		var block *iacparser.Block
		var prior *iacstate.StateObject
		switch inst.action {
		case enumor.ApplyActionCreate, enumor.ApplyActionRead, enumor.ApplyActionImport:
			block = &iacparser.Block{BlockID: inst.id, Kind: kind, DependsOn: inst.newDeps}
		case enumor.ApplyActionDelete, enumor.ApplyActionForget:
			prior = &iacstate.StateObject{DependsOn: inst.oldDeps}
		default:
			block = &iacparser.Block{BlockID: inst.id, Kind: kind, DependsOn: inst.newDeps}
			prior = &iacstate.StateObject{DependsOn: inst.oldDeps}
		}
		nodes = append(nodes, plan.PlanNode{BlockID: inst.id, Kind: kind, Block: block, Prior: prior})
		records = append(records, plan.PlanRecord{BlockID: inst.id, Kind: kind, Action: inst.action})
	}
	return ApplyBuildInput{RunID: runID, PlanNodes: nodes, PlanRecords: records}
}

func exampleApplyInput() ApplyBuildInput {
	sgPrior := &iacstate.StateObject{}
	webPrior := &iacstate.StateObject{DependsOn: []string{exSG}}
	bindPrior := &iacstate.StateObject{DependsOn: []string{exListenerOld, exWeb}}
	oldBindPrior := &iacstate.StateObject{DependsOn: []string{exWeb, exZone}}
	listenerOldPrior := &iacstate.StateObject{}
	zonePrior := &iacstate.StateObject{}
	return ApplyBuildInput{
		RunID: applyExampleRunID,
		PlanNodes: []plan.PlanNode{
			{BlockID: exSG, Kind: enumor.BlockKindResource, Block: &iacparser.Block{
				BlockID: exSG, Kind: enumor.BlockKindResource,
			}, Prior: sgPrior},
			{BlockID: exListenerNew, Kind: enumor.BlockKindResource, Block: &iacparser.Block{
				BlockID: exListenerNew, Kind: enumor.BlockKindResource,
			}},
			{BlockID: exWeb, Kind: enumor.BlockKindResource, Block: &iacparser.Block{
				BlockID: exWeb, Kind: enumor.BlockKindResource, DependsOn: []string{exSG},
			}, Prior: webPrior},
			{BlockID: exBind, Kind: enumor.BlockKindResource, Block: &iacparser.Block{
				BlockID: exBind, Kind: enumor.BlockKindResource, DependsOn: []string{exListenerNew, exWeb},
			}, Prior: bindPrior},
			{BlockID: exListenerOld, Kind: enumor.BlockKindResource, Prior: listenerOldPrior},
			{BlockID: exOldBind, Kind: enumor.BlockKindResource, Prior: oldBindPrior},
			{BlockID: exZone, Kind: enumor.BlockKindData, Prior: zonePrior},
		},
		PlanRecords: []plan.PlanRecord{
			{BlockID: exSG, Kind: enumor.BlockKindResource, Action: enumor.ApplyActionCreateThenDelete},
			{BlockID: exListenerNew, Kind: enumor.BlockKindResource, Action: enumor.ApplyActionCreate},
			{BlockID: exWeb, Kind: enumor.BlockKindResource, Action: enumor.ApplyActionCreateThenDelete},
			{BlockID: exBind, Kind: enumor.BlockKindResource, Action: enumor.ApplyActionUpdate},
			{BlockID: exListenerOld, Kind: enumor.BlockKindResource, Action: enumor.ApplyActionDelete},
			{BlockID: exOldBind, Kind: enumor.BlockKindResource, Action: enumor.ApplyActionDelete},
			{BlockID: exZone, Kind: enumor.BlockKindData, Action: enumor.ApplyActionForget},
		},
	}
}

func benchApplyInput() ApplyBuildInput {
	const n = 1000
	nodes := make([]plan.PlanNode, n)
	records := make([]plan.PlanRecord, n)
	for i := 0; i < n; i++ {
		id := fmt.Sprintf("n%04d", i)
		var deps []string
		if i >= 1 {
			deps = append(deps, fmt.Sprintf("n%04d", i-1))
		}
		if i >= 2 {
			deps = append(deps, fmt.Sprintf("n%04d", i-2))
		}
		if i >= 3 {
			deps = append(deps, fmt.Sprintf("n%04d", i-3))
		}
		if i >= 4 && i <= 9 {
			deps = append(deps, "n0000")
		}
		block := &iacparser.Block{BlockID: id, Kind: enumor.BlockKindResource, DependsOn: deps}
		nodes[i] = plan.PlanNode{BlockID: id, Kind: enumor.BlockKindResource, Block: block}
		records[i] = plan.PlanRecord{BlockID: id, Kind: enumor.BlockKindResource, Action: enumor.ApplyActionCreate}
	}
	return ApplyBuildInput{PlanNodes: nodes, PlanRecords: records}
}

func applyEdgeList(nodes []ApplyNode) []string {
	byID := slice.FuncToMap(nodes, func(node ApplyNode) (string, ApplyNode) {
		return node.ID, node
	})
	edges := make([]string, 0)
	for _, node := range nodes {
		for _, dep := range node.DependOn {
			edges = append(edges, applyNodeLabel(byID[dep])+" -> "+applyNodeLabel(node))
		}
	}
	sort.Strings(edges)
	return edges
}

func applyNodeLabel(node ApplyNode) string {
	label := node.BlockID + "#" + string(node.Op)
	if node.DeposedKey != "" {
		label += "@" + node.DeposedKey
	}
	return label
}
