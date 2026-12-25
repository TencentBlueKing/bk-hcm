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
	"fmt"

	"hcm/pkg/criteria/constant"
	"hcm/pkg/iac/iacstate"
	"hcm/pkg/iacparser"
	cvt "hcm/pkg/tools/converter"
	toolsjson "hcm/pkg/tools/json"
	"hcm/pkg/tools/maps"
)

// applyIgnoreChanges 把 ignore_changes 指定的字段改回存量状态里的值，避免这些字段在 Plan/Apply 时被覆盖。
// 新建资源（prior == nil）直接跳过；返回新拷贝，不修改传入的 evalConfig。
func applyIgnoreChanges(prior *iacstate.StateObject, lifecycle *iacparser.Lifecycle,
	evalConfig map[string]any) (map[string]any, error) {

	copied := maps.DeepCopyMap(evalConfig)
	if prior == nil || lifecycle == nil || len(lifecycle.IgnoreChanges) == 0 {
		return copied, nil
	}
	// 配了 "all" 直接整份沿用旧状态
	for _, rawPath := range lifecycle.IgnoreChanges {
		if rawPath == constant.IaCIgnoreChangesAll {
			return maps.DeepCopyMap(prior.State), nil
		}
	}
	if copied == nil {
		copied = make(map[string]any)
	}
	for _, rawPath := range lifecycle.IgnoreChanges {
		steps, err := iacparser.ParseFieldPath(rawPath)
		if err != nil {
			return nil, fmt.Errorf("invalid ignore_changes path %q: %w", rawPath, err)
		}
		priorVal, exists, err := lookupPathValue(prior.State, steps)
		if err != nil {
			return nil, fmt.Errorf("lookup prior state for ignore_changes %q: %w", rawPath, err)
		}
		// 旧状态里有这个字段（含零值或 nil）就还原成旧值；旧状态里没有就把新配置里多出来的键删掉
		if exists {
			if err = setPathValue(copied, steps, maps.DeepCopyAny(priorVal)); err != nil {
				return nil, fmt.Errorf("restore ignore_changes %q: %w", rawPath, err)
			}
			continue
		}
		if err = deletePathValue(copied, steps); err != nil {
			return nil, fmt.Errorf("remove missing ignore_changes %q: %w", rawPath, err)
		}
	}
	return copied, nil
}

// evalReplaceTriggeredBy 在 Plan 阶段检查上游依赖是否变化，决定当前存量资源是否需要跟着重建。
// 新建资源（prior == nil）不需要判断，直接返回空；返回去重后的命中引用列表。
func evalReplaceTriggeredBy(prior *iacstate.StateObject, lifecycle *iacparser.Lifecycle,
	upstreamMap map[string]*UpstreamPlanInfo) ([]string, error) {

	if prior == nil || lifecycle == nil || len(lifecycle.ReplaceTriggeredBy) == 0 {
		return nil, nil
	}

	triggered := make([]string, 0)
	seen := make(map[string]struct{}, len(lifecycle.ReplaceTriggeredBy))
	for _, rawRef := range lifecycle.ReplaceTriggeredBy {
		parsed, err := iacparser.ParseAddress(rawRef)
		if err != nil {
			return nil, fmt.Errorf("invalid replace_triggered_by reference %q: %w", rawRef, err)
		}
		up, ok := upstreamMap[parsed.BlockID]
		if !ok || up == nil || up.Result == nil {
			return nil, fmt.Errorf("replace_triggered_by target %q (block %q) not found in upstream depend_on results",
				rawRef, parsed.BlockID)
		}
		hit, err := checkReplaceTriggerHit(up, parsed.AttrSteps)
		if err != nil {
			return nil, fmt.Errorf("evaluate replace_triggered_by %q: %w", rawRef, err)
		}
		if !hit {
			continue
		}
		if _, dup := seen[rawRef]; dup {
			continue
		}
		seen[rawRef] = struct{}{}
		triggered = append(triggered, rawRef)
	}
	return triggered, nil
}

// checkReplaceTriggerHit 判断单个上游目标是否触发重建：
//   - 上游本身是新建或发生替换（ReplacePaths / TriggeredBy 非空）：直接触发；
//   - 引用整实例（如 tencentcloud_vpc.main）：看上游 HasDiff 是否为 true；
//   - 引用具体属性（如 tencentcloud_vpc.main.id）：属性在 UnknownPaths 中，或新旧状态值不同时触发。
func checkReplaceTriggerHit(up *UpstreamPlanInfo, attrSteps []iacparser.FieldPathStep) (bool, error) {
	if up.Prior == nil || len(up.Result.ReplacePaths) > 0 || len(up.Result.TriggeredBy) > 0 {
		return true, nil
	}
	if len(attrSteps) == 0 {
		return up.Result.HasDiff != nil && cvt.PtrToVal(up.Result.HasDiff), nil
	}
	if matchesUnknownPath(attrSteps, up.Result.UnknownPaths) {
		return true, nil
	}
	plannedVal, plannedOK, err := lookupPathValue(up.Result.PlannedState, attrSteps)
	if err != nil {
		return false, err
	}
	priorVal, priorOK, err := lookupPathValue(up.Prior.State, attrSteps)
	if err != nil {
		return false, err
	}
	if plannedOK != priorOK {
		return true, nil
	}
	if !plannedOK && !priorOK {
		return false, nil
	}
	return !toolsjson.DeepEqual(plannedVal, priorVal), nil
}

// matchesUnknownPath 按结构化路径步骤判断属性是否命中 unknown 列表（支持精确匹配和父子前缀匹配，如 tags 命中 tags[0].value）。
func matchesUnknownPath(attrSteps []iacparser.FieldPathStep, unknownPaths []string) bool {
	for _, u := range unknownPaths {
		if u == "" {
			continue
		}
		uSteps, err := iacparser.ParseFieldPath(u)
		if err != nil {
			continue
		}
		if hasFieldPathPrefix(attrSteps, uSteps) || hasFieldPathPrefix(uSteps, attrSteps) {
			return true
		}
	}
	return false
}

// hasFieldPathPrefix 判断 steps 是否以 prefix 开头（步骤类型与值均严格相等）。
func hasFieldPathPrefix(steps, prefix []iacparser.FieldPathStep) bool {
	if len(prefix) == 0 || len(prefix) > len(steps) {
		return false
	}
	for i := range prefix {
		if steps[i] != prefix[i] {
			return false
		}
	}
	return true
}

// lookupPathValue 按结构化路径步骤从嵌套的 map/slice 中取值，第二个返回值用来区分“键不存在”和“键存在但值为 nil”。
func lookupPathValue(root map[string]any, steps []iacparser.FieldPathStep) (any, bool, error) {
	if root == nil || len(steps) == 0 {
		return nil, false, nil
	}
	var cur any = root
	for _, step := range steps {
		if cur == nil {
			return nil, false, nil
		}
		next, exists, err := stepLookup(cur, step)
		if err != nil {
			return nil, false, err
		}
		if !exists {
			return nil, false, nil
		}
		cur = next
	}
	return cur, true, nil
}

// stepLookup 在当前容器里走一步：Index 按切片下标取（越界视为不存在），Attr/MapKey 按 map key 取。
func stepLookup(cur any, step iacparser.FieldPathStep) (any, bool, error) {
	if step.Kind == iacparser.FieldPathStepIndex {
		return stepLookupSlice(cur, step.Index)
	}
	key := step.Key()
	c, ok := cur.(map[string]any)
	if !ok {
		return nil, false, fmt.Errorf("expected map for key %q, got %T", key, cur)
	}
	val, exists := c[key]
	return val, exists, nil
}

// stepLookupSlice 按下标从切片容器取值，下标越界返回不存在，容器不是切片时报错。
func stepLookupSlice(cur any, idx int) (any, bool, error) {
	switch c := cur.(type) {
	case []any:
		if idx < 0 || idx >= len(c) {
			return nil, false, nil
		}
		return c[idx], true, nil
	case []map[string]any:
		if idx < 0 || idx >= len(c) {
			return nil, false, nil
		}
		return c[idx], true, nil
	default:
		return nil, false, fmt.Errorf("expected slice for index [%d], got %T", idx, cur)
	}
}

// setPathValue 按结构化路径步骤往嵌套 map/slice 写值，中间缺失的 map 层级会自动补建。
func setPathValue(root map[string]any, steps []iacparser.FieldPathStep, val any) error {
	var cur any = root
	for i := 0; i < len(steps)-1; i++ {
		next, err := stepOrCreateContainer(cur, steps[i], steps[i+1])
		if err != nil {
			return err
		}
		cur = next
	}
	last := steps[len(steps)-1]
	if last.Kind == iacparser.FieldPathStepIndex {
		c, ok := cur.([]any)
		if !ok {
			return fmt.Errorf("expected []any for leaf index [%d], got %T", last.Index, cur)
		}
		if last.Index < 0 || last.Index >= len(c) {
			return fmt.Errorf("slice index [%d] out of bounds (len %d)", last.Index, len(c))
		}
		c[last.Index] = val
		return nil
	}
	key := last.Key()
	c, ok := cur.(map[string]any)
	if !ok {
		return fmt.Errorf("expected map for leaf key %q, got %T", key, cur)
	}
	c[key] = val
	return nil
}

// stepOrCreateContainer 定位下一层容器；当前是 map 且下一层缺失或为 nil 时，若下一步为 map 访问则自动补建子 map。
func stepOrCreateContainer(cur any, step, nextStep iacparser.FieldPathStep) (any, error) {
	if step.Kind == iacparser.FieldPathStepIndex {
		return stepExistingSlice(cur, step.Index)
	}
	key := step.Key()
	c, ok := cur.(map[string]any)
	if !ok {
		return nil, fmt.Errorf("expected map at key %q, got %T", key, cur)
	}
	next, exists := c[key]
	if !exists || next == nil {
		if nextStep.Kind == iacparser.FieldPathStepIndex {
			return nil, fmt.Errorf("missing slice container at key %q for index [%d]", key, nextStep.Index)
		}
		child := make(map[string]any)
		c[key] = child
		return child, nil
	}
	return next, nil
}

// stepExistingSlice 定位切片容器中已存在的下标元素，容器非切片或越界时报错。
func stepExistingSlice(cur any, idx int) (any, error) {
	switch c := cur.(type) {
	case []any:
		if idx < 0 || idx >= len(c) {
			return nil, fmt.Errorf("slice index [%d] out of bounds (len %d)", idx, len(c))
		}
		return c[idx], nil
	case []map[string]any:
		if idx < 0 || idx >= len(c) {
			return nil, fmt.Errorf("slice index [%d] out of bounds (len %d)", idx, len(c))
		}
		return c[idx], nil
	default:
		return nil, fmt.Errorf("expected slice for index [%d], got %T", idx, cur)
	}
}

// deletePathValue 按结构化路径步骤删除目标键；中间路径不存在时直接返回，slice 节点不改变切片长度。
func deletePathValue(root map[string]any, steps []iacparser.FieldPathStep) error {
	if root == nil || len(steps) == 0 {
		return nil
	}
	var cur any = root
	for i := 0; i < len(steps)-1; i++ {
		next, exists, err := stepLookup(cur, steps[i])
		if err != nil {
			return err
		}
		if !exists || next == nil {
			return nil
		}
		cur = next
	}
	last := steps[len(steps)-1]
	if last.Kind == iacparser.FieldPathStepIndex {
		switch cur.(type) {
		case []any, []map[string]any:
			return nil
		default:
			return fmt.Errorf("expected slice for delete index [%d], got %T", last.Index, cur)
		}
	}
	key := last.Key()
	c, ok := cur.(map[string]any)
	if !ok {
		return fmt.Errorf("expected map for delete key %q, got %T", key, cur)
	}
	delete(c, key)
	return nil
}
