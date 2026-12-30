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
	"fmt"
	"reflect"
	"sort"

	"hcm/cmd/iac-server/logics/orchestrator/common"
	"hcm/pkg/criteria/enumor"
	"hcm/pkg/iac/iacstate"
	"hcm/pkg/iacparser"
	"hcm/pkg/kit"
	"hcm/pkg/logs"
	toolsjson "hcm/pkg/tools/json"
	"hcm/pkg/tools/slice"
)

// SynthesizePlan assigns one ApplyAction to each plan node by strict priority order,
// enforces lifecycle.prevent_destroy, and then appends a Delete record for every
// historical deposed object in states. Orphan nodes do not require a task result.
// results is keyed by PlanNode.ID, which is the async_flow_task action_id.
func SynthesizePlan(kt *kit.Kit, nodes []PlanNode, results map[string]PlanTaskResult,
	states []*iacstate.StateRecord) ([]PlanRecord, error) {

	nodesByID := slice.FuncToMap(nodes, func(node PlanNode) (string, PlanNode) {
		return node.ID, node
	})
	records := make([]PlanRecord, 0, len(nodes))
	for _, node := range nodes {
		result, err := requireTaskResult(kt, node, results)
		if err != nil {
			return nil, err
		}
		action, err := synthesizeAction(kt, node, result, nodesByID)
		if err != nil {
			return nil, err
		}
		if err := preventDestroyErrorIfAny(kt, node.BlockID, node.Block, action); err != nil {
			return nil, err
		}
		records = append(records, planRecord(node, result, action))
	}
	records = append(records, deposedDeletes(states)...)
	return records, nil
}

// requireTaskResult verifies that every non-orphan node (Block != nil) has a matching
// PlanTaskResult with Status == enumor.TaskSuccess. Orphan nodes have no plan task and skip lookup.
// The map key is PlanNode.ID because that value is written as async_flow_task.action_id.
func requireTaskResult(kt *kit.Kit, node PlanNode, results map[string]PlanTaskResult) (PlanTaskResult, error) {
	if node.Block == nil {
		return PlanTaskResult{}, nil
	}
	result, ok := results[node.ID]
	if !ok {
		err := fmt.Errorf("plan task result missing: node_id=%s block_id=%s", node.ID, node.BlockID)
		logs.Errorf("synthesize plan failed, err: %v, rid: %s", err, kt.Rid)
		return PlanTaskResult{}, err
	}
	// Callers must translate raw AsyncFlowTask rows via TranslateTaskResults before calling SynthesizePlan.
	if result.Status != enumor.TaskSuccess {
		err := fmt.Errorf("plan task result not succeeded: node_id=%s block_id=%s", node.ID, node.BlockID)
		logs.Errorf("synthesize plan failed, status: %s, err: %v, rid: %s", result.Status, err, kt.Rid)
		return PlanTaskResult{}, err
	}
	return result, nil
}

// synthesizeAction determines the ApplyAction for a single PlanNode in fixed priority order:
//  1. Orphan resource (Block == nil) -> Delete
//  2. Orphan data (Block == nil) -> Forget
//  3. Import already present in state (Prior != nil) -> NoOp
//  4. Import not yet in state (Prior == nil) -> Import
//  5. Declared data block -> Read
//  6. Resource paired with a same-target import on the initial run (Prior == nil) -> NoOp
//  7. Declared resource absent from state (Prior == nil) -> Create
//  8. ReplacePaths or TriggeredBy non-empty -> CreateThenDelete (if EffectiveCBD) or DeleteThenCreate
//  9. Explicit HasDiff != nil -> Update (true) or NoOp (false)
//  10. Fallback when HasDiff == nil -> Update if UnknownPaths non-empty or PlannedState != Prior.State, else NoOp
func synthesizeAction(kt *kit.Kit, node PlanNode, result PlanTaskResult, nodesByID map[string]PlanNode) (
	enumor.ApplyAction, error) {

	switch {
	case node.Block == nil && node.Kind == enumor.BlockKindResource:
		return enumor.ApplyActionDelete, nil
	case node.Block == nil && node.Kind == enumor.BlockKindData:
		return enumor.ApplyActionForget, nil
	case node.Kind == enumor.BlockKindImport && node.Prior != nil:
		return enumor.ApplyActionNoOp, nil
	case node.Kind == enumor.BlockKindImport:
		return enumor.ApplyActionImport, nil
	case node.Kind == enumor.BlockKindData && node.Block != nil:
		return enumor.ApplyActionRead, nil
	// On the initial import run (Prior == nil), the matching import node owns bringing the
	// resource into state, so the paired resource stays NoOp instead of issuing a Create;
	// subsequent runs see Prior != nil and fall through to normal Update/Replace/NoOp logic.
	case node.Kind == enumor.BlockKindResource && node.Block != nil && node.Prior == nil &&
		hasSameTargetImportDep(node, nodesByID):
		return enumor.ApplyActionNoOp, nil
	case node.Block != nil && node.Prior == nil:
		return enumor.ApplyActionCreate, nil
	case len(result.ReplacePaths) > 0 || len(result.TriggeredBy) > 0:
		if node.EffectiveCBD {
			return enumor.ApplyActionCreateThenDelete, nil
		}
		return enumor.ApplyActionDeleteThenCreate, nil
	case result.HasDiff != nil:
		if *result.HasDiff {
			return enumor.ApplyActionUpdate, nil
		}
		return enumor.ApplyActionNoOp, nil
	default:
		// TODO 临时逻辑，待 hc-service 层支持 hasDiff 字段后，可以直接简单判断
		differ, err := plannedStateDiffers(kt, node.BlockID, node.Prior, result.PlannedState, result.UnknownPaths)
		if err != nil {
			return "", err
		}
		if differ {
			return enumor.ApplyActionUpdate, nil
		}
		return enumor.ApplyActionNoOp, nil
	}
}

// hasSameTargetImportDep reports whether node depends on an import node targeting the same state address.
func hasSameTargetImportDep(node PlanNode, nodesByID map[string]PlanNode) bool {
	for _, depID := range node.DependOn {
		dep, ok := nodesByID[depID]
		if !ok || dep.Kind != enumor.BlockKindImport || dep.Block == nil {
			continue
		}
		if importTargetAddress(dep.BlockID) == node.BlockID {
			return true
		}
	}
	return false
}

// planRecord builds the synthesized PlanRecord for one PlanNode, copying ReplacePaths
// and TriggeredBy onto replace actions so downstream apply planning preserves replacement causes.
func planRecord(node PlanNode, result PlanTaskResult, action enumor.ApplyAction) PlanRecord {
	rec := PlanRecord{
		BlockID: node.BlockID,
		Kind:    node.Kind,
		Action:  action,
	}
	if action == enumor.ApplyActionCreateThenDelete || action == enumor.ApplyActionDeleteThenCreate {
		rec.ReplacePaths = append([]string(nil), result.ReplacePaths...)
		rec.TriggeredBy = append([]string(nil), result.TriggeredBy...)
	}
	return rec
}

// plannedStateDiffers implements the HasDiff == nil fallback: any unknown computed attribute
// triggers Update; otherwise Prior.State and PlannedState are normalized through JSON round-tripping
// and compared with reflect.DeepEqual without leaking sensitive state values on errors.
func plannedStateDiffers(kt *kit.Kit, blockID string, prior *iacstate.StateObject, planned map[string]any,
	unknown []string) (bool, error) {

	if len(unknown) > 0 {
		return true, nil
	}
	var priorState map[string]any
	if prior != nil {
		priorState = prior.State
	}
	priorVal, err := canonicalJSON(priorState)
	if err != nil {
		// Omit the underlying encoder error so sensitive attribute values are never exposed.
		err = fmt.Errorf("decode prior state failed: block_id=%s", blockID)
		logs.Errorf("decode prior state failed, block_id: %s, rid: %s", blockID, kt.Rid)
		return false, err
	}
	plannedVal, err := canonicalJSON(planned)
	if err != nil {
		err = fmt.Errorf("decode planned state failed: block_id=%s", blockID)
		logs.Errorf("decode planned state failed, block_id: %s, rid: %s", blockID, kt.Rid)
		return false, err
	}
	return !reflect.DeepEqual(priorVal, plannedVal), nil
}

// canonicalJSON round-trips a Go value through JSON so numeric types match json.Unmarshal
// output (float64) and empty/null values normalize to {} before comparison.
func canonicalJSON(v any) (any, error) {
	raw, err := json.Marshal(v)
	if err != nil {
		return nil, err
	}
	if toolsjson.IsNullOrEmpty(raw) {
		return map[string]any{}, nil
	}
	var out any
	if err := json.Unmarshal(raw, &out); err != nil {
		return nil, err
	}
	return out, nil
}

type deposedItem struct {
	blockID string
	key     string
	kind    enumor.BlockKind
}

// deposedDeletes scans every historical Deposed object across effective state records and
// returns Delete PlanRecords ordered deterministically by (block_id, deposed_key).
func deposedDeletes(states []*iacstate.StateRecord) []PlanRecord {
	items := make([]deposedItem, 0)
	for _, rec := range states {
		if rec == nil || rec.BlockID == "" || rec.ImportFromSpecID != "" {
			continue
		}
		kind, ok := rec.Kind.ToBlockKind()
		if !ok {
			continue
		}
		for key, obj := range rec.Deposed {
			if obj == nil {
				continue
			}
			items = append(items, deposedItem{blockID: rec.BlockID, key: key, kind: kind})
		}
	}
	sort.Slice(items, func(i, j int) bool {
		if items[i].blockID != items[j].blockID {
			return items[i].blockID < items[j].blockID
		}
		return items[i].key < items[j].key
	})
	records := make([]PlanRecord, 0, len(items))
	for _, item := range items {
		records = append(records, PlanRecord{
			BlockID:    item.blockID,
			Kind:       item.kind,
			Action:     enumor.ApplyActionDelete,
			DeposedKey: item.key,
		})
	}
	return records
}

// preventDestroyErrorIfAny blocks Delete, CreateThenDelete, and DeleteThenCreate when
// the declared block enables lifecycle.prevent_destroy, returning ErrPreventDestroy.
func preventDestroyErrorIfAny(kt *kit.Kit, blockID string, block *iacparser.Block,
	action enumor.ApplyAction) error {

	if block == nil || block.Lifecycle == nil || !block.Lifecycle.PreventDestroy {
		return nil
	}
	switch action {
	case enumor.ApplyActionDelete, enumor.ApplyActionCreateThenDelete, enumor.ApplyActionDeleteThenCreate:
		err := common.PreventDestroyError(blockID, action)
		logs.Errorf("plan action blocked by prevent_destroy, err: %v, rid: %s", err, kt.Rid)
		return err
	default:
		return nil
	}
}
