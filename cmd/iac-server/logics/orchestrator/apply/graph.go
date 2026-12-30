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
	"fmt"
	"sort"
	"strconv"

	"hcm/cmd/iac-server/logics/orchestrator/common"
	"hcm/cmd/iac-server/logics/orchestrator/plan"
	"hcm/pkg/criteria/enumor"
	"hcm/pkg/iac/iacstate"
	"hcm/pkg/iacparser"
	"hcm/pkg/kit"
	"hcm/pkg/logs"
	"hcm/pkg/tools/maps"
	"hcm/pkg/tools/slice"
)

// reversePriority defines the reversal priority of a destroy vertex when flipping
// cross-instance edges (destroy -> apply) to (apply -> destroy).
// Smaller values are attempted first; reversePriorityNone excludes the vertex from reversal.
type reversePriority int

const (
	// reversePriorityNone means the destroy vertex keeps its default destroy-before-apply direction.
	reversePriorityNone reversePriority = -1
	// reversePriorityCBDOrDeposed is the higher priority: current CBD replacements,
	// historical leftover Deposed objects, and cleanup successors reachable from them.
	reversePriorityCBDOrDeposed reversePriority = 0
	// reversePriorityUnbind is the lower priority: destroy vertices deferred only because
	// an Update instance removed them from its dependencies (and their cleanup successors).
	reversePriorityUnbind reversePriority = 1
)

// applyVertex represents an internal apply-graph node before short decimal IDs are assigned.
type applyVertex struct {
	blockID    string                // HCL instance address (e.g., tencentcloud_instance.web).
	kind       enumor.BlockKind      // Block kind: resource / data / import.
	op         enumor.ApplyOp        // Node operation: apply / destroy / forget.
	deposedKey string                // Empty targets Current; non-empty targets Deposed[deposedKey].
	historical bool                  // True for leftover Deposed destroys using their stored key instead of d_{run_id}.
	block      *iacparser.Block      // Target config block; nil for orphans and historical Deposed destroys.
	prior      *iacstate.StateObject // Pre-change object snapshot; historical Deposed reads stateByBlock[blockID].Deposed[deposedKey].
	oldDeps    []string              // Old upstream block IDs (from prior.DependsOn) for reverse cleanup edges.
}

// applyInstance aggregates all internal vertex indices and dependency sets for one block_id.
// A vertex index of -1 indicates that the instance has no node of that operation in this run.
type applyInstance struct {
	blockID          string             // HCL instance address.
	kind             enumor.BlockKind   // Block kind.
	action           enumor.ApplyAction // Current non-historical plan action (empty if only historical Deposed exists).
	bound            bool               // Guards against initializing dependency sets from PlanNode more than once.
	newDeps          []string           // New dependencies from Block.DependsOn (empty for orphans).
	oldDeps          []string           // Old dependencies from Prior.DependsOn (empty for newly created instances).
	applyDestroyDeps []string           // Dependencies used to order upstream #destroy against this #apply: oldDeps for existing resources; newDeps for new resources/data/import.
	apply            int                // Vertex index of the current #apply node, or -1 if absent.
	destroy          int                // Vertex index of the current non-historical #destroy node, or -1 if absent.
	forget           int                // Vertex index of the #forget node, or -1 if absent.
	historical       []int              // Vertex indices of all historical leftover Deposed #destroy nodes for this block_id.
}

// initFromPlan populates kind, action, and the three dependency sets (newDeps, oldDeps, applyDestroyDeps)
// from the matching PlanNode and PlanRecord.
func (inst *applyInstance) initFromPlan(pn *plan.PlanNode, rec plan.PlanRecord) {
	if inst.bound {
		return
	}
	inst.bound = true
	inst.kind = rec.Kind
	if inst.kind == "" {
		inst.kind = pn.Kind
	}
	inst.action = rec.Action
	if pn.Block != nil {
		inst.newDeps = pn.Block.DependsOn
	}
	if pn.Prior != nil {
		inst.oldDeps = pn.Prior.DependsOn
	}
	// Existing resources (with Prior) use OldDeps so upstream destroys coordinate with the
	// objects currently bound on the cloud; newly created resources, data, and import blocks use NewDeps.
	if pn.Prior != nil && inst.kind == enumor.BlockKindResource {
		inst.applyDestroyDeps = inst.oldDeps
		return
	}
	if pn.Prior == nil {
		inst.applyDestroyDeps = inst.newDeps
	}
}

// applyNodeKey uniquely identifies a vertex during graph construction.
// One block_id can hold an apply node, a current destroy node, and multiple historical Deposed destroys.
type applyNodeKey struct {
	blockID    string
	op         enumor.ApplyOp
	deposedKey string
}

// reverseCrossEdge holds a detached cross-instance edge (from#destroy -> to#apply)
// waiting to be sorted by priority and reconnected without introducing cycles.
type reverseCrossEdge struct {
	from     int             // Destroy vertex index (edge tail).
	to       int             // Cross-instance apply vertex index (edge head).
	priority reversePriority // Reversal priority; smaller values are processed first.
}

// applyGraphBuilder holds mutable graph state for one BuildApplyGraph invocation.
// The input ApplyBuildInput is strictly read-only.
type applyGraphBuilder struct {
	kt           *kit.Kit
	in           ApplyBuildInput
	stateByBlock map[string]*iacstate.StateRecord // Effective state records indexed by block_id.

	vtx     []applyVertex             // All internal vertices; slice index is the vertex ID.
	index   map[applyNodeKey]int      // Maps (blockID, op, deposedKey) to vertex index for uniqueness checks.
	byBlock map[string]*applyInstance // Maps blockID to its aggregated instance view.
	adj     []map[int]struct{}        // Directed adjacency list: adj[u] contains v means u runs before v (u -> v).

	// Reusable traversal buffers to avoid per-query allocations on large graphs:
	seen  []int // Generation-stamped visited array: seen[v] == gen means visited in the current BFS.
	gen   int   // Current BFS generation counter, incremented on each reachable call.
	queue []int // Shared BFS queue / DFS stack buffer.
}

// BuildApplyGraph builds apply vertices from plan records and runs the 4-stage pipeline:
// build vertices -> link forward apply edges -> link unidirectional cleanup edges ->
// reverse deferred destroy edges with cycle protection -> cycle check, transitive reduction, and numbering.
// Input slices and maps are never modified. Returned ApplyNode.Block and ApplyNode.Prior reuse
// the input pointers directly (and are shared across paired replace nodes); callers MUST treat
// them as read-only. An all-NoOp plan returns an empty slice.
func BuildApplyGraph(kt *kit.Kit, in ApplyBuildInput) ([]ApplyNode, error) {
	b := newApplyGraphBuilder(kt, in)
	if err := b.buildVertices(); err != nil {
		logs.Errorf("build apply graph vertices failed, err: %v, rid: %s", err, kt.Rid)
		return nil, err
	}
	if len(b.vtx) == 0 {
		return []ApplyNode{}, nil
	}
	// 1. Link forward new-dependency edges: U#apply -> V#apply.
	b.linkNewDepApplyEdges()
	// 2. Link unidirectional cleanup and default destroy-before-apply edges.
	b.linkCleanupEdges()
	// 3. Reverse CBD, historical Deposed, and unbound destroy edges safely.
	b.reverseDeferredDestroyEdges()
	// 4. Detect cycles, prune transitive edges, and assign deterministic layer IDs.
	nodes, err := b.pruneAndBuildNodes()
	if err != nil {
		logs.Errorf("build apply graph prune failed, err: %v, rid: %s", err, kt.Rid)
		return nil, err
	}
	return nodes, nil
}

func newApplyGraphBuilder(kt *kit.Kit, in ApplyBuildInput) *applyGraphBuilder {
	effective := slice.Filter(in.States, func(rec *iacstate.StateRecord) bool {
		return rec != nil && rec.BlockID != "" && rec.ImportFromSpecID == ""
	})
	return &applyGraphBuilder{
		kt: kt,
		in: in,
		stateByBlock: slice.FuncToMap(effective, func(rec *iacstate.StateRecord) (string, *iacstate.StateRecord) {
			return rec.BlockID, rec
		}),
		index:   make(map[applyNodeKey]int),
		byBlock: make(map[string]*applyInstance),
	}
}

func (b *applyGraphBuilder) instance(blockID string) *applyInstance {
	inst, ok := b.byBlock[blockID]
	if ok {
		return inst
	}
	inst = &applyInstance{blockID: blockID, apply: -1, destroy: -1, forget: -1}
	b.byBlock[blockID] = inst
	return inst
}

// isCurrentAction reports whether vtx is a non-historical vertex whose instance has the given plan action.
func (b *applyGraphBuilder) isCurrentAction(vtx applyVertex, action enumor.ApplyAction) bool {
	if vtx.historical {
		return false
	}
	inst := b.byBlock[vtx.blockID]
	return inst != nil && inst.action == action
}

// buildVertices expands PlanRecords into internal vertices and initializes the adjacency list.
func (b *applyGraphBuilder) buildVertices() error {
	plans := make(map[string]int, len(b.in.PlanNodes))
	for i := range b.in.PlanNodes {
		id := b.in.PlanNodes[i].BlockID
		if _, exists := plans[id]; !exists {
			plans[id] = i
		}
	}
	for _, rec := range b.in.PlanRecords {
		// Records carrying a DeposedKey represent leftover historical Deposed objects;
		// they are not present in PlanNodes and load Prior directly from State.
		if rec.DeposedKey != "" {
			if err := b.addHistoricalDeposed(rec); err != nil {
				return err
			}
			continue
		}
		if rec.Action == enumor.ApplyActionNoOp {
			continue
		}
		idx, ok := plans[rec.BlockID]
		if !ok {
			return fmt.Errorf("plan node not found: block_id=%s", rec.BlockID)
		}
		if err := b.addPlannedNodes(rec, &b.in.PlanNodes[idx]); err != nil {
			return err
		}
	}
	b.adj = make([]map[int]struct{}, len(b.vtx))
	for i := range b.adj {
		b.adj[i] = make(map[int]struct{})
	}
	return nil
}

// addHistoricalDeposed creates a standalone #destroy vertex for a leftover Deposed object,
// preserving its original DeposedKey and loading Prior from stateByBlock.
func (b *applyGraphBuilder) addHistoricalDeposed(rec plan.PlanRecord) error {
	if rec.Action != enumor.ApplyActionDelete {
		return fmt.Errorf("historical deposed must be delete: block_id=%s deposed_key=%s", rec.BlockID, rec.DeposedKey)
	}
	var obj *iacstate.StateObject
	if st, ok := b.stateByBlock[rec.BlockID]; ok && st.Deposed != nil {
		obj = st.Deposed[rec.DeposedKey]
	}
	if obj == nil {
		return fmt.Errorf("deposed object not found: block_id=%s deposed_key=%s", rec.BlockID, rec.DeposedKey)
	}
	inst := b.instance(rec.BlockID)
	vtx := applyVertex{
		blockID:    rec.BlockID,
		kind:       rec.Kind,
		op:         enumor.ApplyOpDestroy,
		deposedKey: rec.DeposedKey,
		historical: true,
		prior:      obj,
		oldDeps:    obj.DependsOn,
	}
	return b.pushVertex(inst, vtx, "hist")
}

// addPlannedNodes expands a non-historical PlanRecord into one or two vertices based on its action.
func (b *applyGraphBuilder) addPlannedNodes(rec plan.PlanRecord, pn *plan.PlanNode) error {
	inst := b.instance(rec.BlockID)
	inst.initFromPlan(pn, rec)

	base := applyVertex{
		blockID: rec.BlockID,
		kind:    inst.kind,
		block:   pn.Block,
		prior:   pn.Prior,
		oldDeps: inst.oldDeps,
	}
	switch rec.Action {
	case enumor.ApplyActionCreate, enumor.ApplyActionUpdate, enumor.ApplyActionRead, enumor.ApplyActionImport:
		base.op = enumor.ApplyOpApply
		return b.pushVertex(inst, base, "apply")
	case enumor.ApplyActionDelete:
		base.op = enumor.ApplyOpDestroy
		return b.pushVertex(inst, base, "destroy")
	case enumor.ApplyActionForget:
		base.op = enumor.ApplyOpForget
		base.block = nil
		return b.pushVertex(inst, base, "forget")
	case enumor.ApplyActionDeleteThenCreate:
		// Shallow copy of base: destroyNode and applyNode intentionally share the same read-only
		// pn.Block, pn.Prior, and oldDeps references without deep copying. Callers MUST treat
		// ApplyNode.Block and ApplyNode.Prior as immutable; mutating them affects both nodes and the input.
		destroyNode := base
		destroyNode.op = enumor.ApplyOpDestroy
		if err := b.pushVertex(inst, destroyNode, "destroy"); err != nil {
			return err
		}
		applyNode := base
		applyNode.op = enumor.ApplyOpApply
		return b.pushVertex(inst, applyNode, "apply")
	case enumor.ApplyActionCreateThenDelete:
		if b.in.RunID == "" {
			return fmt.Errorf("run id is required for create-before-destroy deposed key")
		}
		// Both CBD nodes share "d_" + RunID within this block_id's own iac_state.deposed map
		// (isolated per block_id in DB/memory): the #apply executor calls
		// iacstate.StateManager.UpsertAppliedState to write the new object into current and move
		// the previous current into deposed[deposedKey]; the paired #destroy executor later calls
		// iacstate.StateManager.RemoveDestroyedState to delete deposed[deposedKey].
		// Reject reuse of an existing deposed key early to match StateManager's uniqueness invariant.
		// Like DeleteThenCreate above, applyNode and destroyNode shallow-copy base and share
		// read-only Block/Prior pointers; callers MUST NOT mutate them.
		deposedKey := "d_" + b.in.RunID
		if st, ok := b.stateByBlock[rec.BlockID]; ok && st.Deposed != nil {
			if _, exists := st.Deposed[deposedKey]; exists {
				return fmt.Errorf("cbd deposed key already exists in state: block_id=%s deposed_key=%s",
					rec.BlockID, deposedKey)
			}
		}
		applyNode := base
		applyNode.op = enumor.ApplyOpApply
		applyNode.deposedKey = deposedKey
		if err := b.pushVertex(inst, applyNode, "apply"); err != nil {
			return err
		}
		destroyNode := base
		destroyNode.op = enumor.ApplyOpDestroy
		destroyNode.deposedKey = deposedKey
		return b.pushVertex(inst, destroyNode, "destroy")
	default:
		return fmt.Errorf("unsupported apply action: block_id=%s action=%s", rec.BlockID, rec.Action)
	}
}

func (b *applyGraphBuilder) pushVertex(inst *applyInstance, vtx applyVertex, slot string) error {
	key := applyNodeKey{blockID: vtx.blockID, op: vtx.op, deposedKey: vtx.deposedKey}
	if _, exists := b.index[key]; exists {
		return fmt.Errorf("duplicate apply node: block_id=%s op=%s deposed_key=%s", vtx.blockID, vtx.op, vtx.deposedKey)
	}
	idx := len(b.vtx)
	b.vtx = append(b.vtx, vtx)
	b.index[key] = idx
	switch slot {
	case "apply":
		inst.apply = idx
	case "destroy":
		inst.destroy = idx
	case "forget":
		inst.forget = idx
	default:
		inst.historical = append(inst.historical, idx)
	}
	return nil
}

// addEdge inserts directed edge from -> to, ignoring self-loops and duplicate parallel edges.
func (b *applyGraphBuilder) addEdge(from, to int) {
	if from < 0 || to < 0 || from == to {
		return
	}
	if _, ok := b.adj[from][to]; ok {
		return
	}
	b.adj[from][to] = struct{}{}
}

func (b *applyGraphBuilder) removeEdge(from, to int) {
	delete(b.adj[from], to)
}

func (b *applyGraphBuilder) sortedBlockIDs() []string {
	ids := maps.Keys(b.byBlock)
	sort.Strings(ids)
	return ids
}

// linkNewDepApplyEdges adds forward apply edges: when U is in NewDeps(V) and both
// U#apply and V#apply exist, connect U#apply -> V#apply.
func (b *applyGraphBuilder) linkNewDepApplyEdges() {
	for _, id := range b.sortedBlockIDs() {
		inst := b.byBlock[id]
		if inst.apply < 0 {
			continue
		}
		for _, up := range inst.newDeps {
			src := b.byBlock[up]
			if src == nil || src.apply < 0 {
				continue
			}
			b.addEdge(src.apply, inst.apply)
		}
	}
}

// linkCleanupEdges adds only unidirectional cleanup edges whose tail is destroy or forget.
// No apply -> destroy edge is added here so middle-layer deletion / rebind cannot form
// an immediate cycle; deferred reversals are handled centrally in reverseDeferredDestroyEdges.
func (b *applyGraphBuilder) linkCleanupEdges() {
	b.linkSameInstanceReplaceEdges()
	b.linkApplyDestroyDepEdges()
	b.linkOldDepCleanupEdges()
	b.linkOldDepDestroyToUpdateEdges()
}

// linkSameInstanceReplaceEdges connects U#destroy -> U#apply for both DBC and CBD replacements.
// CBD pairs are flipped to U#apply -> U#destroy in reverseDeferredDestroyEdges.
func (b *applyGraphBuilder) linkSameInstanceReplaceEdges() {
	for _, id := range b.sortedBlockIDs() {
		inst := b.byBlock[id]
		if inst.destroy >= 0 && inst.apply >= 0 {
			b.addEdge(inst.destroy, inst.apply)
		}
	}
}

// linkApplyDestroyDepEdges connects U#destroy -> V#apply when U is in V.applyDestroyDeps,
// defaulting to destroying old upstream U before applying downstream V.
func (b *applyGraphBuilder) linkApplyDestroyDepEdges() {
	for _, id := range b.sortedBlockIDs() {
		inst := b.byBlock[id]
		if inst.apply < 0 {
			continue
		}
		for _, up := range inst.applyDestroyDeps {
			src := b.byBlock[up]
			if src == nil {
				continue
			}
			if src.destroy >= 0 {
				b.addEdge(src.destroy, inst.apply)
			}
			// Historical Deposed destroys only connect to an in-place Update downstream
			// that still lists U in OldDeps, so reversal can flip them to V#apply -> U_hist#destroy.
			if inst.action == enumor.ApplyActionUpdate && slice.IsItemInSlice(inst.oldDeps, up) {
				for _, h := range src.historical {
					b.addEdge(h, inst.apply)
				}
			}
		}
	}
}

// linkOldDepCleanupEdges connects downstream cleanup nodes to old upstream cleanup nodes
// (V#destroy -> U#destroy/U#forget/U_hist#destroy, V#forget -> U#forget) so downstream
// references are released before destroying upstream objects.
func (b *applyGraphBuilder) linkOldDepCleanupEdges() {
	for i := range b.vtx {
		vtx := b.vtx[i]
		if vtx.op != enumor.ApplyOpDestroy && vtx.op != enumor.ApplyOpForget {
			continue
		}
		for _, up := range vtx.oldDeps {
			src := b.byBlock[up]
			if src == nil {
				continue
			}
			// Orphan data Forget nodes only order against other Forget nodes and never block resource destroys.
			if vtx.op == enumor.ApplyOpForget {
				if src.forget >= 0 {
					b.addEdge(i, src.forget)
				}
				continue
			}
			if src.destroy >= 0 && !b.exemptCBDToDBC(vtx, b.vtx[src.destroy]) {
				b.addEdge(i, src.destroy)
			}
			if src.forget >= 0 {
				b.addEdge(i, src.forget)
			}
			for _, h := range src.historical {
				b.addEdge(i, h)
			}
		}
	}
}

// linkOldDepDestroyToUpdateEdges connects non-historical V#destroy -> U#apply when U is in OldDeps(V)
// and U only performs an in-place Update (e.g., delete subnet before shrinking VPC CIDR).
func (b *applyGraphBuilder) linkOldDepDestroyToUpdateEdges() {
	for _, id := range b.sortedBlockIDs() {
		inst := b.byBlock[id]
		if inst.destroy < 0 {
			continue
		}
		for _, up := range inst.oldDeps {
			src := b.byBlock[up]
			if src == nil || src.action != enumor.ApplyActionUpdate || src.apply < 0 {
				continue
			}
			b.addEdge(inst.destroy, src.apply)
		}
	}
}

// exemptCBDToDBC skips V#destroy -> U#destroy when V is CBD and U is DBC.
// Because U#destroy -> V#apply already exists and reversal flips V to V#apply -> V#destroy,
// adding V#destroy -> U#destroy would form an unbreakable cycle V#apply -> V#destroy -> U#destroy -> V#apply.
func (b *applyGraphBuilder) exemptCBDToDBC(src, dst applyVertex) bool {
	return b.isCurrentAction(src, enumor.ApplyActionCreateThenDelete) &&
		b.isCurrentAction(dst, enumor.ApplyActionDeleteThenCreate)
}

// reverseDeferredDestroyEdges flips eligible destroy-before-apply edges to apply-before-destroy:
//  1. Collect reversal seeds (current CBD, historical Deposed, and Update-unbound destroys)
//     and propagate their priority along destroy -> destroy cleanup edges;
//  2. Flip same-instance CBD edges from U#destroy -> U#apply to U#apply -> U#destroy;
//  3. Detach all cross-instance destroy -> apply edges of deferred vertices at once
//     (so un-detached edges cannot create false reachability), sort by priority and key,
//     and reconnect each edge in reverse (c -> d) unless d can already reach c (fallback d -> c).
func (b *applyGraphBuilder) reverseDeferredDestroyEdges() {
	priorities := b.collectReversePriorities()

	// Same-instance reversal applies only to current CreateThenDelete pairs;
	// a DeleteThenCreate destroy pulled in via cleanup propagation keeps U#destroy -> U#apply.
	for i, p := range priorities {
		if p == reversePriorityNone {
			continue
		}
		vtx := b.vtx[i]
		if !b.isCurrentAction(vtx, enumor.ApplyActionCreateThenDelete) {
			continue
		}
		inst := b.byBlock[vtx.blockID]
		if inst.apply < 0 {
			continue
		}
		b.removeEdge(i, inst.apply)
		b.addEdge(inst.apply, i)
	}

	// Detach all cross-instance d -> c edges first, then reconnect in a deterministic order.
	pending := b.detachReverseCrossEdges(priorities)
	sort.Slice(pending, func(i, j int) bool {
		a, c := pending[i], pending[j]
		if a.priority != c.priority {
			return a.priority < c.priority
		}
		av, cv := b.vtx[a.from], b.vtx[c.from]
		if av.blockID != cv.blockID {
			return av.blockID < cv.blockID
		}
		if av.deposedKey != cv.deposedKey {
			return av.deposedKey < cv.deposedKey
		}
		return b.vtx[a.to].blockID < b.vtx[c.to].blockID
	})
	for _, edge := range pending {
		// If a directed path d(from) -> ... -> c(to) already exists, adding c -> d would
		// close a cycle, so fall back to restoring the original edge d -> c.
		if b.reachable(edge.from, edge.to) {
			b.addEdge(edge.from, edge.to)
			continue
		}
		b.addEdge(edge.to, edge.from)
	}
}

// collectReversePriorities computes each vertex's reversal priority.
// It seeds CBD/historical Deposed vertices at high priority and Update-unbound vertices at lower
// priority, then propagates forward along destroy -> destroy cleanup edges via BFS so downstream
// orphan destroys also flip their cross-instance edges and avoid colliding into cycles.
func (b *applyGraphBuilder) collectReversePriorities() []reversePriority {
	priorities := make([]reversePriority, len(b.vtx))
	for i := range priorities {
		priorities[i] = reversePriorityNone
	}
	// High-priority seeds: current CreateThenDelete destroys and historical Deposed destroys.
	for i, vtx := range b.vtx {
		if vtx.op != enumor.ApplyOpDestroy {
			continue
		}
		if vtx.historical || b.isCurrentAction(vtx, enumor.ApplyActionCreateThenDelete) {
			priorities[i] = reversePriorityCBDOrDeposed
		}
	}
	// Lower-priority seeds: destroys unbound by an in-place Update instance (in OldDeps, not in NewDeps).
	for i, vtx := range b.vtx {
		if vtx.op != enumor.ApplyOpDestroy || priorities[i] != reversePriorityNone {
			continue
		}
		if b.unboundByUpdate(vtx.blockID) {
			priorities[i] = reversePriorityUnbind
		}
	}
	// Propagate along destroy -> destroy edges; upgrade priority if reachable from a higher-priority seed.
	queue := make([]int, 0)
	for i, p := range priorities {
		if p != reversePriorityNone {
			queue = append(queue, i)
		}
	}
	for head := 0; head < len(queue); head++ {
		from := queue[head]
		for to := range b.adj[from] {
			if b.vtx[to].op != enumor.ApplyOpDestroy {
				continue
			}
			if priorities[to] != reversePriorityNone && priorities[to] <= priorities[from] {
				continue
			}
			priorities[to] = priorities[from]
			queue = append(queue, to)
		}
	}
	return priorities
}

// unboundByUpdate reports whether any Update instance removed blockID from its dependencies.
func (b *applyGraphBuilder) unboundByUpdate(blockID string) bool {
	for _, inst := range b.byBlock {
		if inst.action != enumor.ApplyActionUpdate {
			continue
		}
		if slice.IsItemInSlice(inst.oldDeps, blockID) && !slice.IsItemInSlice(inst.newDeps, blockID) {
			return true
		}
	}
	return false
}

// detachReverseCrossEdges removes all cross-instance destroy -> apply edges leaving
// deferred destroy vertices and returns them for ordered cycle-safe reconnection.
func (b *applyGraphBuilder) detachReverseCrossEdges(priorities []reversePriority) []reverseCrossEdge {
	pending := make([]reverseCrossEdge, 0)
	for from, p := range priorities {
		if p == reversePriorityNone {
			continue
		}
		for to := range b.adj[from] {
			dst := b.vtx[to]
			if dst.op != enumor.ApplyOpApply || dst.blockID == b.vtx[from].blockID {
				continue
			}
			pending = append(pending, reverseCrossEdge{from: from, to: to, priority: p})
		}
	}
	for _, edge := range pending {
		b.removeEdge(edge.from, edge.to)
	}
	return pending
}

// reachable runs a generation-stamped BFS to check whether a directed path from -> ... -> to exists.
func (b *applyGraphBuilder) reachable(from, to int) bool {
	if from == to {
		return true
	}
	if cap(b.seen) < len(b.vtx) {
		b.seen = make([]int, len(b.vtx))
	}
	b.gen++
	if b.gen == 0 {
		clear(b.seen)
		b.gen = 1
	}
	b.seen[from] = b.gen
	b.queue = b.queue[:0]
	b.queue = append(b.queue, from)
	for head := 0; head < len(b.queue); head++ {
		cur := b.queue[head]
		for next := range b.adj[cur] {
			if next == to {
				return true
			}
			if b.seen[next] == b.gen {
				continue
			}
			b.seen[next] = b.gen
			b.queue = append(b.queue, next)
		}
	}
	return false
}

// pruneAndBuildNodes validates acyclicity with Kahn's algorithm, removes redundant transitive
// edges via two-hop DFS, and assigns deterministic short decimal IDs ("1", "2", ...) by layer.
func (b *applyGraphBuilder) pruneAndBuildNodes() ([]ApplyNode, error) {
	if _, err := b.kahnLayers(); err != nil {
		return nil, err
	}
	b.transitiveReduce()
	order, err := b.kahnLayers()
	if err != nil {
		return nil, err
	}
	idOf := make([]string, len(b.vtx))
	for i, idx := range order {
		idOf[idx] = strconv.Itoa(i + 1)
	}
	// Invert the pruned outgoing adjacency list to collect direct predecessors for each node.
	incoming := make([][]int, len(b.vtx))
	for from := range b.adj {
		for to := range b.adj[from] {
			incoming[to] = append(incoming[to], from)
		}
	}
	nodes := make([]ApplyNode, len(order))
	for pos, idx := range order {
		vtx := b.vtx[idx]
		var deps []string
		if len(incoming[idx]) > 0 {
			deps = make([]string, len(incoming[idx]))
			for i, from := range incoming[idx] {
				deps[i] = idOf[from]
			}
			sort.Slice(deps, func(i, j int) bool {
				ai, _ := strconv.Atoi(deps[i])
				aj, _ := strconv.Atoi(deps[j])
				return ai < aj
			})
		}
		nodes[pos] = ApplyNode{
			ID:         idOf[idx],
			BlockID:    vtx.blockID,
			Kind:       vtx.kind,
			Op:         vtx.op,
			DependOn:   deps,
			DeposedKey: vtx.deposedKey,
			Block:      vtx.block,
			Prior:      vtx.prior,
		}
	}
	return nodes, nil
}

// transitiveReduce performs two-hop reachability DFS transitive reduction:
// for each vertex u, DFS starts from every second-hop neighbor w of u (u -> v -> w);
// any direct edge u -> t whose target t is reached via a path of length >= 2 is redundant and removed.
func (b *applyGraphBuilder) transitiveReduce() {
	n := len(b.vtx)
	seen := make([]bool, n)
	for from := 0; from < n; from++ {
		direct := maps.Keys(b.adj[from])
		clear(seen)
		for _, mid := range direct {
			for next := range b.adj[mid] {
				b.markReachableDFS(next, seen)
			}
		}
		for _, to := range direct {
			if seen[to] {
				delete(b.adj[from], to)
			}
		}
	}
}

func (b *applyGraphBuilder) markReachableDFS(start int, seen []bool) {
	stack := b.queue[:0]
	stack = append(stack, start)
	for len(stack) > 0 {
		cur := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		if seen[cur] {
			continue
		}
		seen[cur] = true
		for next := range b.adj[cur] {
			if !seen[next] {
				stack = append(stack, next)
			}
		}
	}
	b.queue = stack
}

// kahnLayers runs layer-by-layer Kahn topological sort.
// If unremoved vertices remain when a layer is empty, a directed cycle exists and GraphCycleError is returned.
// Each layer is sorted by (blockID, op, deposedKey) so identical inputs always yield identical node IDs.
func (b *applyGraphBuilder) kahnLayers() ([]int, error) {
	n := len(b.vtx)
	indeg := make([]int, n)
	for from := range b.adj {
		for to := range b.adj[from] {
			indeg[to]++
		}
	}
	remaining := n
	removed := make([]bool, n)
	order := make([]int, 0, n)
	for remaining > 0 {
		layer := make([]int, 0)
		for i := 0; i < n; i++ {
			if !removed[i] && indeg[i] == 0 {
				layer = append(layer, i)
			}
		}
		if len(layer) == 0 {
			ids := make([]string, 0)
			for i := 0; i < n; i++ {
				if removed[i] {
					continue
				}
				ids = append(ids, b.vtx[i].blockID+"#"+string(b.vtx[i].op))
			}
			return nil, common.GraphCycleError(ids)
		}
		sort.Slice(layer, func(i, j int) bool {
			return vertexLess(b.vtx[layer[i]], b.vtx[layer[j]])
		})
		for _, idx := range layer {
			removed[idx] = true
			remaining--
			order = append(order, idx)
			for to := range b.adj[idx] {
				indeg[to]--
			}
		}
	}
	return order, nil
}

func vertexLess(a, c applyVertex) bool {
	if a.blockID != c.blockID {
		return a.blockID < c.blockID
	}
	if a.op.Order() != c.op.Order() {
		return a.op.Order() < c.op.Order()
	}
	return a.deposedKey < c.deposedKey
}
