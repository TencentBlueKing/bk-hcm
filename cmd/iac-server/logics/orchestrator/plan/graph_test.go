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
	"fmt"
	"sort"
	"testing"
	"time"

	"hcm/cmd/iac-server/logics/orchestrator/common"
	"hcm/pkg/criteria/enumor"
	"hcm/pkg/iac/iacstate"
	"hcm/pkg/iacparser"
	"hcm/pkg/kit"
	"hcm/pkg/tools/slice"

	"github.com/stretchr/testify/require"
)

const secretValue = "super-secret-config"

/*
TestBuildPlanGraphFullScenario 验证完整的 Plan 图构建流程，覆盖配置节点顺序编号、
import 与配对 resource 共存（含子模块名为 import）、CBD 沿 resource 链向上游传播、
data/import 阻断 CBD 传播、存量 Prior 挂载、孤儿 resource/data 字典序追加，以及跳过仅含 Deposed 的记录。

期望构建结果图（箭头方向表示前置依赖 upstream -> downstream，即 downstream.DependOn 含 upstream.ID）：

	[1] vpc (resource, prior=vpcPrior, EffectiveCBD=true) <── CBD 从 [4] web 经 [3] sg 向上游传播到达
	      │                 │
	      ▼                 ▼
	[2] data.zone       [3] sg (resource, prior=sgPrior, EffectiveCBD=true)
	    (data,              │
	     prior=nil,         ▼
	     CBD=false)     [4] web (resource, cbd=true, prior=nil, EffectiveCBD=true)
	      │                 ▲
	      └─────────────────┘ (data.zone 阻断向其上游 vpc 的另一条传播路径；vpc 的 CBD 仅来自 sg 链)

	[5] vpc_base (resource, prior=nil, EffectiveCBD=false)
	      │
	      ▼
	[6] data.img (data, prior=imgPrior, EffectiveCBD=false)  ── 阻断 [7] app 的 CBD 向 vpc_base 传播
	      │
	      ▼
	[7] app (resource, cbd=true, prior=nil, EffectiveCBD=true)

	[8] module.import.import.tencentcloud_vpc.legacy (import, prior=legacyPrior, EffectiveCBD=false)
	      │  (共享目标地址 module.import.tencentcloud_vpc.legacy，同时阻断 [9] 的 CBD 向上传播)
	      ▼
	[9] module.import.tencentcloud_vpc.legacy (resource, cbd=true, prior=legacyPrior, EffectiveCBD=true)

	孤儿节点（无 Block、DependOn 为空，按 block_id 字典序追加在配置节点之后）：
	[10] old_data (data,     Block=nil, prior=oldDataPrior, DependOn=[], EffectiveCBD=false)
	[11] old_vm   (resource, Block=nil, prior=oldVMPrior,   DependOn=[], EffectiveCBD=false)

	跳过节点（不生成 PlanNode）：
	- deposed_only (Current=nil, 仅含 Deposed["d_00000100"])
	- import.orphan (Kind 非法 / 不产生孤儿)
	- staging_res (ImportFromSpecID 非空，属于导入暂存行)
*/
func TestBuildPlanGraphFullScenario(t *testing.T) {
	vpcPrior := &iacstate.StateObject{State: map[string]any{"id": "vpc-1"}}
	sgPrior := &iacstate.StateObject{State: map[string]any{"id": "sg-1"}}
	imgPrior := &iacstate.StateObject{State: map[string]any{"id": "img-1"}}
	legacyPrior := &iacstate.StateObject{State: map[string]any{"id": "vpc-legacy"}}
	oldDataPrior := &iacstate.StateObject{State: map[string]any{"id": "zone-old"}}
	oldVMPrior := &iacstate.StateObject{State: map[string]any{"id": "ins-old"}}

	blocks := []*iacparser.Block{
		{BlockID: "vpc", Kind: enumor.BlockKindResource, Lifecycle: &iacparser.Lifecycle{}},
		{BlockID: "data.zone", Kind: enumor.BlockKindData, DependsOn: []string{"vpc"}},
		{BlockID: "sg", Kind: enumor.BlockKindResource, DependsOn: []string{"vpc"}},
		{
			BlockID:   "web",
			Kind:      enumor.BlockKindResource,
			DependsOn: []string{"data.zone", "sg"},
			Lifecycle: &iacparser.Lifecycle{CreateBeforeDestroy: true},
		},
		{BlockID: "vpc_base", Kind: enumor.BlockKindResource},
		{BlockID: "data.img", Kind: enumor.BlockKindData, DependsOn: []string{"vpc_base"}},
		{
			BlockID:   "app",
			Kind:      enumor.BlockKindResource,
			DependsOn: []string{"data.img"},
			Lifecycle: &iacparser.Lifecycle{CreateBeforeDestroy: true},
		},
		{
			BlockID:   "module.import.import.tencentcloud_vpc.legacy",
			Kind:      enumor.BlockKindImport,
			DependsOn: []string{"vpc_base"},
		},
		{
			BlockID:   "module.import.tencentcloud_vpc.legacy",
			Kind:      enumor.BlockKindResource,
			DependsOn: []string{"module.import.import.tencentcloud_vpc.legacy"},
			Lifecycle: &iacparser.Lifecycle{CreateBeforeDestroy: true},
		},
	}

	states := []*iacstate.StateRecord{
		{BlockID: "vpc", Kind: enumor.IacStateKindResource, Current: vpcPrior},
		{BlockID: "sg", Kind: enumor.IacStateKindResource, Current: sgPrior},
		{BlockID: "data.img", Kind: enumor.IacStateKindData, Current: imgPrior},
		{BlockID: "module.import.tencentcloud_vpc.legacy", Kind: enumor.IacStateKindResource, Current: legacyPrior},
		{BlockID: "old_vm", Kind: enumor.IacStateKindResource, Current: oldVMPrior},
		{BlockID: "old_data", Kind: enumor.IacStateKindData, Current: oldDataPrior},
		{
			BlockID: "deposed_only",
			Kind:    enumor.IacStateKindResource,
			Deposed: map[string]*iacstate.StateObject{"d_00000100": {State: map[string]any{"id": "ins-dep"}}},
		},
		{BlockID: "import.orphan", Kind: enumor.IacStateKind("import"), Current: legacyPrior},
		{BlockID: "staging_res", Kind: enumor.IacStateKindResource, Current: legacyPrior, ImportFromSpecID: "spec-1"},
	}

	nodes, err := BuildPlanGraph(kit.New(), blocks, states)
	require.NoError(t, err)
	require.Len(t, nodes, 11)

	expected := []struct {
		id           string
		blockID      string
		kind         enumor.BlockKind
		hasBlock     bool
		prior        *iacstate.StateObject
		dependOn     []string
		effectiveCBD bool
	}{
		{"1", "vpc", enumor.BlockKindResource, true, vpcPrior, nil, true},
		{"2", "data.zone", enumor.BlockKindData, true, nil, []string{"1"}, false},
		{"3", "sg", enumor.BlockKindResource, true, sgPrior, []string{"1"}, true},
		{"4", "web", enumor.BlockKindResource, true, nil, []string{"2", "3"}, true},
		{"5", "vpc_base", enumor.BlockKindResource, true, nil, nil, false},
		{"6", "data.img", enumor.BlockKindData, true, imgPrior, []string{"5"}, false},
		{"7", "app", enumor.BlockKindResource, true, nil, []string{"6"}, true},
		{"8", "module.import.import.tencentcloud_vpc.legacy", enumor.BlockKindImport, true, legacyPrior, []string{"5"}, false},
		{"9", "module.import.tencentcloud_vpc.legacy", enumor.BlockKindResource, true, legacyPrior, []string{"8"}, true},
		{"10", "old_data", enumor.BlockKindData, false, oldDataPrior, nil, false},
		{"11", "old_vm", enumor.BlockKindResource, false, oldVMPrior, nil, false},
	}

	for i, want := range expected {
		got := nodes[i]
		require.Equal(t, want.id, got.ID, "node %d id", i)
		require.Equal(t, want.blockID, got.BlockID, "node %d block_id", i)
		require.Equal(t, want.kind, got.Kind, "node %d kind", i)
		require.Equal(t, want.hasBlock, got.Block != nil, "node %d hasBlock", i)
		require.Same(t, want.prior, got.Prior, "node %d prior", i)
		require.Equal(t, want.dependOn, got.DependOn, "node %d depend_on", i)
		require.Equal(t, want.effectiveCBD, got.EffectiveCBD, "node %d effective_cbd", i)
	}
	// 入参块不得被 BuildPlanGraph 修改
	require.False(t, blocks[0].Lifecycle.CreateBeforeDestroy)
}

func TestBuildPlanGraph(t *testing.T) {
	current := &iacstate.StateObject{
		State:   map[string]any{"id": "vpc-1"},
		Private: secretValue,
	}
	sg := &iacparser.Block{
		BlockID: "sg", Kind: enumor.BlockKindResource,
		Config:    map[string]any{"password": secretValue},
		Lifecycle: &iacparser.Lifecycle{},
	}
	web := &iacparser.Block{
		BlockID: "web", Kind: enumor.BlockKindResource, DependsOn: []string{"sg"},
		Lifecycle: &iacparser.Lifecycle{CreateBeforeDestroy: true},
		Config:    map[string]any{"password": secretValue},
	}

	tests := []struct {
		name   string
		blocks []*iacparser.Block
		states []*iacstate.StateRecord
		check  func(t *testing.T, nodes []PlanNode, err error)
	}{
		{
			name:   "config and orphan ids are deterministic",
			blocks: []*iacparser.Block{sg, web},
			states: []*iacstate.StateRecord{
				{BlockID: "sg", Kind: enumor.IacStateKindResource, Current: &iacstate.StateObject{State: map[string]any{"a": 1}}},
				{BlockID: "web", Kind: enumor.IacStateKindResource, Current: &iacstate.StateObject{State: map[string]any{"a": 1}}},
				{BlockID: "old_b", Kind: enumor.IacStateKindResource, Current: &iacstate.StateObject{State: map[string]any{"a": 1}}},
				{BlockID: "old_a", Kind: enumor.IacStateKindResource, Current: &iacstate.StateObject{State: map[string]any{"a": 1}}},
			},
			check: func(t *testing.T, nodes []PlanNode, err error) {
				require.NoError(t, err)
				require.Len(t, nodes, 4)
				require.Equal(t, []string{"1", "2", "3", "4"}, []string{nodes[0].ID, nodes[1].ID, nodes[2].ID, nodes[3].ID})
				require.Equal(t, []string{"sg", "web", "old_a", "old_b"}, []string{
					nodes[0].BlockID, nodes[1].BlockID, nodes[2].BlockID, nodes[3].BlockID,
				})
				require.Nil(t, nodes[2].Block)
				require.Nil(t, nodes[3].Block)
				require.Empty(t, nodes[2].DependOn)
				require.Empty(t, nodes[3].DependOn)
				require.Equal(t, []string{"1"}, nodes[1].DependOn)
				require.False(t, sg.Lifecycle.CreateBeforeDestroy)
				require.Equal(t, []string{"sg"}, web.DependsOn)
			},
		},
		{
			name: "import prior uses target address",
			blocks: []*iacparser.Block{{
				BlockID: "module.net.import.tencentcloud_vpc.v",
				Kind:    enumor.BlockKindImport,
			}},
			states: []*iacstate.StateRecord{
				{BlockID: "module.net.tencentcloud_vpc.v", Kind: enumor.IacStateKindResource, Current: current},
			},
			check: func(t *testing.T, nodes []PlanNode, err error) {
				require.NoError(t, err)
				require.Len(t, nodes, 1)
				require.Equal(t, "module.net.import.tencentcloud_vpc.v", nodes[0].BlockID)
				require.True(t, nodes[0].Prior == current)
			},
		},
		{
			name: "import and matching resource coexist and share target prior",
			blocks: []*iacparser.Block{
				{BlockID: "module.net.import.tencentcloud_vpc.v", Kind: enumor.BlockKindImport},
				{
					BlockID:   "module.net.tencentcloud_vpc.v",
					Kind:      enumor.BlockKindResource,
					DependsOn: []string{"module.net.import.tencentcloud_vpc.v"},
				},
			},
			states: []*iacstate.StateRecord{
				{BlockID: "module.net.tencentcloud_vpc.v", Kind: enumor.IacStateKindResource, Current: current},
			},
			check: func(t *testing.T, nodes []PlanNode, err error) {
				require.NoError(t, err)
				require.Len(t, nodes, 2)
				require.Equal(t, "module.net.import.tencentcloud_vpc.v", nodes[0].BlockID)
				require.Equal(t, "module.net.tencentcloud_vpc.v", nodes[1].BlockID)
				require.True(t, nodes[0].Prior == current)
				require.True(t, nodes[1].Prior == current)
				require.Equal(t, []string{nodes[0].ID}, nodes[1].DependOn)
			},
		},
		{
			name: "duplicate resource state address",
			blocks: []*iacparser.Block{
				{BlockID: "tencentcloud_vpc.v", Kind: enumor.BlockKindResource, Config: map[string]any{"password": secretValue}},
				{BlockID: "tencentcloud_vpc.v", Kind: enumor.BlockKindResource, Config: map[string]any{"password": secretValue}},
			},
			check: func(t *testing.T, nodes []PlanNode, err error) {
				require.Nil(t, nodes)
				require.ErrorContains(t, err, "tencentcloud_vpc.v")
				assertNoSecret(t, err)
			},
		},
		{
			name: "duplicate import and data state address",
			blocks: []*iacparser.Block{
				{BlockID: "data.bkcmdb_biz.target", Kind: enumor.BlockKindData, Config: map[string]any{"password": secretValue}},
				{BlockID: "import.data.bkcmdb_biz.target", Kind: enumor.BlockKindImport, Config: map[string]any{"password": secretValue}},
			},
			check: func(t *testing.T, nodes []PlanNode, err error) {
				require.Nil(t, nodes)
				require.ErrorContains(t, err, "data.bkcmdb_biz.target")
				assertNoSecret(t, err)
			},
		},
		{
			name: "deposed-only, staging, and unsupported kind state are not orphans",
			states: []*iacstate.StateRecord{
				{BlockID: "old_cvm", Kind: enumor.IacStateKindResource, Current: &iacstate.StateObject{State: map[string]any{}}},
				{BlockID: "old_zone", Kind: enumor.IacStateKindData, Current: &iacstate.StateObject{State: map[string]any{}}},
				{
					BlockID: "deposed_only",
					Kind:    enumor.IacStateKindResource,
					Deposed: map[string]*iacstate.StateObject{"d_00000100": {State: map[string]any{}}},
				},
				{BlockID: "import.tencentcloud_vpc.v", Kind: enumor.IacStateKind("import"), Current: current},
				{BlockID: "staging_cvm", Kind: enumor.IacStateKindResource, Current: current, ImportFromSpecID: "spec-1"},
			},
			check: func(t *testing.T, nodes []PlanNode, err error) {
				require.NoError(t, err)
				require.Len(t, nodes, 2)
				require.Equal(t, "old_cvm", nodes[0].BlockID)
				require.Equal(t, "old_zone", nodes[1].BlockID)
				require.Nil(t, nodes[0].Block)
				require.Empty(t, nodes[0].DependOn)
			},
		},
		{
			name: "empty blocks keep every current instance",
			states: []*iacstate.StateRecord{
				{BlockID: "old_b", Kind: enumor.IacStateKindResource, Current: &iacstate.StateObject{State: map[string]any{}}},
				{BlockID: "old_a", Kind: enumor.IacStateKindData, Current: &iacstate.StateObject{State: map[string]any{}}},
			},
			check: func(t *testing.T, nodes []PlanNode, err error) {
				require.NoError(t, err)
				require.Len(t, nodes, 2)
				require.Equal(t, "1", nodes[0].ID)
				require.Equal(t, "old_a", nodes[0].BlockID)
				require.Equal(t, enumor.BlockKindData, nodes[0].Kind)
				require.Equal(t, "2", nodes[1].ID)
				require.Equal(t, "old_b", nodes[1].BlockID)
				require.Empty(t, nodes[0].DependOn)
				require.Empty(t, nodes[1].DependOn)
			},
		},
		{
			name: "missing dependency",
			blocks: []*iacparser.Block{{
				BlockID: "web", Kind: enumor.BlockKindResource, DependsOn: []string{"vpc_missing"},
				Config: map[string]any{"password": secretValue},
			}},
			states: []*iacstate.StateRecord{
				{BlockID: "web", Kind: enumor.IacStateKindResource, Current: &iacstate.StateObject{
					State:   map[string]any{"password": secretValue},
					Private: secretValue,
				}},
			},
			check: func(t *testing.T, nodes []PlanNode, err error) {
				require.Nil(t, nodes)
				require.ErrorIs(t, err, common.ErrMissingDependency)
				require.ErrorContains(t, err, "vpc_missing")
				assertNoSecret(t, err)
			},
		},
		{
			name: "config depending on orphan returns missing dependency",
			blocks: []*iacparser.Block{{
				BlockID: "web", Kind: enumor.BlockKindResource, DependsOn: []string{"old_vpc"},
			}},
			states: []*iacstate.StateRecord{
				{BlockID: "old_vpc", Kind: enumor.IacStateKindResource, Current: current},
			},
			check: func(t *testing.T, nodes []PlanNode, err error) {
				require.Nil(t, nodes)
				require.ErrorIs(t, err, common.ErrMissingDependency)
				require.ErrorContains(t, err, "old_vpc")
			},
		},
		{
			name: "graph cycle",
			blocks: []*iacparser.Block{
				{BlockID: "A", Kind: enumor.BlockKindResource, DependsOn: []string{"B"}, Config: map[string]any{"password": secretValue}},
				{BlockID: "B", Kind: enumor.BlockKindResource, DependsOn: []string{"A"}, Config: map[string]any{"password": secretValue}},
			},
			states: []*iacstate.StateRecord{
				{BlockID: "A", Kind: enumor.IacStateKindResource, Current: &iacstate.StateObject{Private: secretValue}},
			},
			check: func(t *testing.T, nodes []PlanNode, err error) {
				require.Nil(t, nodes)
				require.ErrorIs(t, err, common.ErrGraphCycle)
				require.ErrorContains(t, err, "A")
				require.ErrorContains(t, err, "B")
				assertNoSecret(t, err)
			},
		},
		{
			name:   "cbd propagates along resources and keeps edge direction",
			blocks: []*iacparser.Block{sg, web},
			check: func(t *testing.T, nodes []PlanNode, err error) {
				require.NoError(t, err)
				require.True(t, nodes[0].EffectiveCBD)
				require.True(t, nodes[1].EffectiveCBD)
				require.Equal(t, []string{nodes[0].ID}, nodes[1].DependOn)
				require.NotContains(t, nodes[0].DependOn, nodes[1].ID)
				require.False(t, sg.Lifecycle.CreateBeforeDestroy)
			},
		},
		{
			name: "data and import stop cbd",
			blocks: []*iacparser.Block{
				{BlockID: "vpc", Kind: enumor.BlockKindResource},
				{BlockID: "zone", Kind: enumor.BlockKindData, DependsOn: []string{"vpc"}},
				{BlockID: "imp", Kind: enumor.BlockKindImport, DependsOn: []string{"vpc"}},
				{
					BlockID: "web", Kind: enumor.BlockKindResource, DependsOn: []string{"zone"},
					Lifecycle: &iacparser.Lifecycle{CreateBeforeDestroy: true},
				},
				{
					BlockID: "db", Kind: enumor.BlockKindResource, DependsOn: []string{"imp"},
					Lifecycle: &iacparser.Lifecycle{CreateBeforeDestroy: true},
				},
			},
			check: func(t *testing.T, nodes []PlanNode, err error) {
				require.NoError(t, err)
				byID := slice.FuncToMap(nodes, func(node PlanNode) (string, PlanNode) {
					return node.BlockID, node
				})
				require.False(t, byID["vpc"].EffectiveCBD)
				require.False(t, byID["zone"].EffectiveCBD)
				require.False(t, byID["imp"].EffectiveCBD)
				require.True(t, byID["web"].EffectiveCBD)
				require.True(t, byID["db"].EffectiveCBD)
				require.Equal(t, []string{byID["zone"].ID}, byID["web"].DependOn)
				require.Equal(t, []string{byID["vpc"].ID}, byID["zone"].DependOn)
				require.NotContains(t, byID["vpc"].DependOn, byID["zone"].ID)
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			nodes, err := BuildPlanGraph(kit.New(), tt.blocks, tt.states)
			tt.check(t, nodes, err)
		})
	}
}

func TestBuildPlanGraphStateKey(t *testing.T) {
	tests := []struct {
		blockID string
		kind    enumor.BlockKind
		want    string
	}{
		{blockID: "module.net.import.tencentcloud_vpc.v", kind: enumor.BlockKindImport, want: "module.net.tencentcloud_vpc.v"},
		{blockID: "import.tencentcloud_vpc.v", kind: enumor.BlockKindImport, want: "tencentcloud_vpc.v"},
		{blockID: "module.a.module.b.import.tencentcloud_vpc.v", kind: enumor.BlockKindImport, want: "module.a.module.b.tencentcloud_vpc.v"},
		{blockID: "module.import.import.tencentcloud_vpc.v", kind: enumor.BlockKindImport, want: "module.import.tencentcloud_vpc.v"},
		{blockID: "module.net.module.import.import.tencentcloud_vpc.v", kind: enumor.BlockKindImport, want: "module.net.module.import.tencentcloud_vpc.v"},
		{blockID: `module.net["a.import.b"].import.tencentcloud_vpc.v`, kind: enumor.BlockKindImport, want: `module.net["a.import.b"].tencentcloud_vpc.v`},
		{blockID: `import.tencentcloud_vpc.v["a.import.b"]`, kind: enumor.BlockKindImport, want: `tencentcloud_vpc.v["a.import.b"]`},
		{blockID: "module.module.import.tencentcloud_vpc.module", kind: enumor.BlockKindImport, want: "module.module.tencentcloud_vpc.module"},
		{blockID: "module.net.tencentcloud_vpc.v", kind: enumor.BlockKindResource, want: "module.net.tencentcloud_vpc.v"},
	}
	for _, tt := range tests {
		t.Run(tt.blockID, func(t *testing.T) {
			got := stateKey(&iacparser.Block{BlockID: tt.blockID, Kind: tt.kind})
			require.Equal(t, tt.want, got)
		})
	}
}

func TestBenchmarkBuildPlanGraphShape(t *testing.T) {
	blocks := benchPlanBlocks(t)
	nodes, err := BuildPlanGraph(kit.New(), blocks, nil)
	require.NoError(t, err)
	require.Len(t, nodes, 1000)
	edges := 0
	for _, node := range nodes {
		edges += len(node.DependOn)
	}
	require.Equal(t, 3000, edges)
}

func BenchmarkBuildPlanGraph(b *testing.B) {
	kt := kit.New()
	blocks := benchPlanBlocks(b)
	samples := make([]time.Duration, b.N)
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		start := time.Now()
		if _, err := BuildPlanGraph(kt, blocks, nil); err != nil {
			b.Fatal(err)
		}
		samples[i] = time.Since(start)
	}
	b.StopTimer()
	if len(samples) == 0 {
		return
	}
	sorted := append([]time.Duration(nil), samples...)
	sort.Slice(sorted, func(i, j int) bool { return sorted[i] < sorted[j] })
	var sum time.Duration
	for _, sample := range sorted {
		sum += sample
	}
	avg := sum / time.Duration(len(sorted))
	p99 := sorted[(len(sorted)-1)*99/100]
	limit := 15 * time.Millisecond
	if avg >= limit || p99 >= limit {
		b.Fatalf("plan graph latency avg=%s p99=%s, want < %s", avg, p99, limit)
	}
}

func benchPlanBlocks(tb testing.TB) []*iacparser.Block {
	tb.Helper()
	const n = 1000
	blocks := make([]*iacparser.Block, 0, n)
	edges := 0
	for i := 0; i < n; i++ {
		deps := make([]string, 0, 9)
		for k := 1; k <= 3 && i-k >= 0; k++ {
			deps = append(deps, fmt.Sprintf("n%d", i-k))
		}
		if i == n-1 {
			for k := 0; k < 6; k++ {
				deps = append(deps, fmt.Sprintf("n%d", k))
			}
		}
		edges += len(deps)
		blocks = append(blocks, &iacparser.Block{
			BlockID:   fmt.Sprintf("n%d", i),
			Kind:      enumor.BlockKindResource,
			DependsOn: deps,
		})
	}
	if edges != 3000 {
		tb.Fatalf("bench graph edges = %d, want 3000", edges)
	}
	return blocks
}

func assertNoSecret(t *testing.T, err error) {
	t.Helper()
	require.Error(t, err)
	require.NotContains(t, err.Error(), secretValue)
}
