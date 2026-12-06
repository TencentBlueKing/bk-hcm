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
	"strconv"

	"hcm/cmd/iac-server/logics/orchestrator/common"
	"hcm/pkg/criteria/enumor"
	"hcm/pkg/iac/iacstate"
	"hcm/pkg/iacparser"
	"hcm/pkg/kit"
	"hcm/pkg/logs"
	"hcm/pkg/tools/slice"
)

// stateClaim tracks which block kinds occupy a normalized state address.
// It enforces address uniqueness (allowing one import block to coexist with its matching
// resource block) and lets addOrphanNodes identify state entries no longer declared in config.
type stateClaim struct {
	hasImport   bool
	hasResource bool
	hasOther    bool
}

// planGraphBuilder encapsulates the mutable state of building one plan graph so each
// build stage operates on explicit builder state rather than mutating a bare node slice.
type planGraphBuilder struct {
	kt     *kit.Kit
	blocks []*iacparser.Block
	state  map[string]*iacstate.StateRecord

	nodes []PlanNode
	// configIndex maps config block_id to its index in nodes.
	// Orphan nodes are intentionally excluded: config depends_on must not resolve to an orphan
	// that is absent from config and scheduled for deletion or forget.
	configIndex map[string]int
	// claimed records normalized state addresses occupied by config blocks for collision checks and orphan detection.
	claimed map[string]stateClaim
	// indexByID maps PlanNode.ID (action_id) to its index in nodes for cycle detection and CBD propagation.
	indexByID map[string]int
}

// BuildPlanGraph maps config blocks and managed repository states (typically returned by
// iacstate.StateManager.GetRepositoryStates) into a numbered, acyclic plan graph and propagates
// create_before_destroy upstream through resource nodes.
// The input slices and state records are not modified.
func BuildPlanGraph(kt *kit.Kit, blocks []*iacparser.Block, states []*iacstate.StateRecord) ([]PlanNode, error) {
	b := newPlanGraphBuilder(kt, blocks, states)
	if err := b.addConfigNodes(); err != nil {
		return nil, err
	}
	b.addOrphanNodes()
	if err := b.linkDependencies(); err != nil {
		return nil, err
	}
	if err := b.validateAcyclic(); err != nil {
		return nil, err
	}
	b.propagateCBD()
	return b.nodes, nil
}

func newPlanGraphBuilder(kt *kit.Kit, blocks []*iacparser.Block,
	states []*iacstate.StateRecord) *planGraphBuilder {

	effective := slice.Filter(states, func(rec *iacstate.StateRecord) bool {
		return rec != nil && rec.BlockID != "" && rec.ImportFromSpecID == ""
	})
	return &planGraphBuilder{
		kt:     kt,
		blocks: blocks,
		state: slice.FuncToMap(effective, func(rec *iacstate.StateRecord) (string, *iacstate.StateRecord) {
			return rec.BlockID, rec
		}),
		nodes:       make([]PlanNode, 0, len(blocks)),
		configIndex: make(map[string]int, len(blocks)),
		claimed:     make(map[string]stateClaim, len(blocks)),
		indexByID:   make(map[string]int, len(blocks)),
	}
}

// addConfigNodes converts each parsed HCL block into a numbered PlanNode in input order,
// validating address uniqueness and attaching the matching Current object from state.
func (b *planGraphBuilder) addConfigNodes() error {
	for _, block := range b.blocks {
		if block == nil {
			err := fmt.Errorf("nil block")
			logs.Errorf("build plan graph failed, err: %v, rid: %s", err, b.kt.Rid)
			return err
		}
		key, err := b.claimStateAddress(block)
		if err != nil {
			logs.Errorf("claim state address failed, block_id: %s, err: %v, rid: %s",
				block.BlockID, err, b.kt.Rid)
			return err
		}
		if _, exists := b.configIndex[block.BlockID]; exists {
			err := fmt.Errorf("duplicate block_id: %s", block.BlockID)
			logs.Errorf("build plan graph failed, err: %v, rid: %s", err, b.kt.Rid)
			return err
		}

		var prior *iacstate.StateObject
		if rec, ok := b.state[key]; ok {
			prior = rec.CurrentOrNil()
		}

		idx := len(b.nodes)
		node := PlanNode{
			ID:      strconv.Itoa(idx + 1),
			BlockID: block.BlockID,
			Kind:    block.Kind,
			Block:   block,
			Prior:   prior,
		}
		b.configIndex[block.BlockID] = idx
		b.indexByID[node.ID] = idx
		b.nodes = append(b.nodes, node)
	}
	return nil
}

// claimStateAddress registers a block's state address.
// An import block and its matching resource block may share the same target address;
// any other collision on the same state address is rejected.
func (b *planGraphBuilder) claimStateAddress(block *iacparser.Block) (string, error) {
	key := stateKey(block)
	cur := b.claimed[key]
	switch block.Kind {
	case enumor.BlockKindImport:
		if cur.hasImport || cur.hasOther {
			return "", fmt.Errorf("duplicate state address: %s", key)
		}
		cur.hasImport = true
	case enumor.BlockKindResource:
		if cur.hasResource || cur.hasOther {
			return "", fmt.Errorf("duplicate state address: %s", key)
		}
		cur.hasResource = true
	default:
		if cur.hasImport || cur.hasResource || cur.hasOther {
			return "", fmt.Errorf("duplicate state address: %s", key)
		}
		cur.hasOther = true
	}
	b.claimed[key] = cur
	return key, nil
}

// addOrphanNodes appends plan nodes (with Block == nil and empty DependOn) in lexicographical
// block_id order for state entries that have a live Current object not claimed by any config block.
// State records with only Deposed objects or unsupported Kind are skipped.
func (b *planGraphBuilder) addOrphanNodes() {
	keys := make([]string, 0)
	for key, rec := range b.state {
		if rec.CurrentOrNil() == nil {
			continue
		}
		if _, ok := rec.Kind.ToBlockKind(); !ok {
			continue
		}
		if _, ok := b.claimed[key]; ok {
			continue
		}
		keys = append(keys, key)
	}
	sort.Strings(keys)

	for _, key := range keys {
		rec := b.state[key]
		kind, _ := rec.Kind.ToBlockKind()
		idx := len(b.nodes)
		node := PlanNode{
			ID:      strconv.Itoa(idx + 1),
			BlockID: key,
			Kind:    kind,
			Prior:   rec.CurrentOrNil(),
		}
		b.indexByID[node.ID] = idx
		b.nodes = append(b.nodes, node)
	}
}

// linkDependencies resolves each config block's DependsOn block_ids against configIndex
// and records the predecessor PlanNode IDs on DependOn.
// Orphan nodes are excluded from configIndex, so referencing an orphan returns ErrMissingDependency.
func (b *planGraphBuilder) linkDependencies() error {
	for i := 0; i < len(b.blocks); i++ {
		block := b.nodes[i].Block
		if len(block.DependsOn) == 0 {
			continue
		}
		deps := make([]string, 0, len(block.DependsOn))
		for _, upstream := range block.DependsOn {
			idx, ok := b.configIndex[upstream]
			if !ok {
				err := common.MissingDependencyError(upstream)
				logs.Errorf("resolve plan dependency failed, block_id: %s, err: %v, rid: %s",
					block.BlockID, err, b.kt.Rid)
				return err
			}
			deps = append(deps, b.nodes[idx].ID)
		}
		b.nodes[i].DependOn = deps
	}
	return nil
}

// validateAcyclic checks that the plan dependency graph is a DAG using Kahn's topological sort (O(V + E)):
//  1. Build forward adjacency list (upstream -> downstream) and indegree count for every node.
//  2. Enqueue all zero-indegree nodes (nodes with no unsatisfied predecessors).
//  3. Pop nodes in BFS order, decrement each downstream node's indegree, and enqueue it once it hits zero.
//  4. Any node left unvisited after the queue drains is either on a cycle or blocked by one,
//     which fails with ErrGraphCycle containing the affected block_ids.
func (b *planGraphBuilder) validateAcyclic() error {
	nodeCount := len(b.nodes)
	indegree := make([]int, nodeCount)
	next := make([][]int, nodeCount)

	for i := range b.nodes {
		for _, depID := range b.nodes[i].DependOn {
			up, ok := b.indexByID[depID]
			if !ok {
				err := fmt.Errorf("unknown plan node id %s", depID)
				logs.Errorf("validate plan graph failed, block_id: %s, err: %v, rid: %s",
					b.nodes[i].BlockID, err, b.kt.Rid)
				return err
			}
			next[up] = append(next[up], i)
			indegree[i]++
		}
	}

	queue := make([]int, 0, nodeCount)
	for i := range b.nodes {
		if indegree[i] == 0 {
			queue = append(queue, i)
		}
	}

	visited := make([]bool, nodeCount)
	for len(queue) > 0 {
		cur := queue[0]
		queue = queue[1:]
		visited[cur] = true
		for _, down := range next[cur] {
			indegree[down]--
			if indegree[down] == 0 {
				queue = append(queue, down)
			}
		}
	}

	ids := make([]string, 0)
	for i := range b.nodes {
		if !visited[i] {
			ids = append(ids, b.nodes[i].BlockID)
		}
	}
	ids = slice.Unique(ids)
	if len(ids) == 0 {
		return nil
	}

	err := common.GraphCycleError(ids)
	logs.Errorf("plan graph cycle detected, err: %v, rid: %s", err, b.kt.Rid)
	return err
}

// propagateCBD propagates lifecycle.create_before_destroy upstream along resource dependency chains
// via reverse DFS from every resource node with CreateBeforeDestroy == true.
// Propagation stops without marking when reaching a data or import node, and never adds or reverses edges.
func (b *planGraphBuilder) propagateCBD() {
	walked := make([]bool, len(b.nodes))
	var walk func(int)
	walk = func(i int) {
		if walked[i] || b.nodes[i].Kind != enumor.BlockKindResource {
			return
		}
		walked[i] = true
		b.nodes[i].EffectiveCBD = true
		for _, depID := range b.nodes[i].DependOn {
			if j, ok := b.indexByID[depID]; ok {
				walk(j)
			}
		}
	}

	for i := range b.nodes {
		block := b.nodes[i].Block
		if b.nodes[i].Kind != enumor.BlockKindResource || block == nil || block.Lifecycle == nil {
			continue
		}
		if block.Lifecycle.CreateBeforeDestroy {
			walk(i)
		}
	}
}

// stateKey returns the state address of a config block.
// An import block drops the import segment that sits after the module prefix and before the type name,
// so module.net.import.tencentcloud_vpc.v maps to module.net.tencentcloud_vpc.v.
func stateKey(block *iacparser.Block) string {
	if block.Kind != enumor.BlockKindImport {
		return block.BlockID
	}
	return importTargetAddress(block.BlockID)
}

// importTargetAddress strips the node-level "import." prefix that immediately follows any
// leading "module.<name>." hops, while leaving module names named "import" or ".import." inside
// quoted bracket keys (e.g. module.import.import.tencentcloud_vpc.v,
// module.net["a.import.b"].import.tencentcloud_vpc.v) untouched.
func importTargetAddress(blockID string) string {
	pos := 0
	for pos < len(blockID) {
		seg, nextPos := nextAddrSegment(blockID, pos)
		if seg == "module" && nextPos < len(blockID) {
			_, afterMod := nextAddrSegment(blockID, nextPos)
			pos = afterMod
			continue
		}
		if seg == "import" && nextPos < len(blockID) {
			return blockID[:pos] + blockID[nextPos:]
		}
		break
	}
	return blockID
}

// nextAddrSegment reads one dot-separated address segment starting at pos, ignoring dots
// inside bracket indices ("[...]") and quoted string keys ("\"...\"").
// nextPos is the index immediately after the delimiter dot, or len(addr) if at the end.
func nextAddrSegment(addr string, pos int) (seg string, nextPos int) {
	bracketDepth := 0
	inQuote := false
	escaped := false

	for i := pos; i < len(addr); i++ {
		ch := addr[i]
		if inQuote {
			if escaped {
				escaped = false
				continue
			}
			if ch == '\\' {
				escaped = true
			} else if ch == '"' {
				inQuote = false
			}
			continue
		}
		switch ch {
		case '"':
			inQuote = true
		case '[':
			bracketDepth++
		case ']':
			if bracketDepth > 0 {
				bracketDepth--
			}
		case '.':
			if bracketDepth == 0 {
				return addr[pos:i], i + 1
			}
		}
	}
	return addr[pos:], len(addr)
}
