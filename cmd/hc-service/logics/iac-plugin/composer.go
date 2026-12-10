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

// Package iacplugin 提供本地 tf_provider 与三方 http 插件共用的 Schema 校验与目标状态合成能力。
package iacplugin

import (
	"fmt"
	"strconv"
	"strings"

	pluginschema "hcm/cmd/hc-service/logics/iac-plugin/schema"
	"hcm/pkg/criteria/errf"

	tfjson "github.com/hashicorp/terraform-json"
	"github.com/zclconf/go-cty/cty"
)

type recomputeStepKind uint8

const (
	recomputeStepAttr recomputeStepKind = iota
	recomputeStepIndex
	recomputeStepMapKey
)

type recomputeStep struct {
	kind   recomputeStepKind
	attr   string
	index  int
	mapKey string
}

// ValidateConfigAndRecompute validates user config and recompute attributes against the resource SchemaBlock.
func ValidateConfigAndRecompute(block *tfjson.SchemaBlock, config map[string]any, recompute []string) error {
	if block == nil {
		return errf.New(errf.InvalidParameter, "resource schema block is nil")
	}
	if _, err := buildRecomputePatterns(block, recompute); err != nil {
		return err
	}
	if config == nil {
		return nil
	}
	return validateBlockConfig(block, config, "")
}

// ComposeProposedState validates config and recompute against block and synthesizes proposed_state.
// When config is nil (Delete), proposed_state is nil.
//
// 示例（更新场景，含顶层属性与 List 嵌套块 data_disks）：
//   - Schema:
//     instance_id (computed), instance_name (required),
//     data_disks (NestedBlock, list):
//     disk_size (required), disk_id (computed), kms_key_id (optional+computed)
//   - priorState:
//     {
//     "instance_id": "ins-1", "instance_name": "old",
//     "data_disks": [{"disk_id": "d-1", "disk_size": 50, "kms_key_id": "k-1"}]
//     }
//   - config:
//     {"instance_name": "new", "data_disks": [{"disk_size": 100}, {"disk_size": 200}]}
//   - recompute:
//     ["data_disks[0].kms_key_id"]
//   - 合成结果 proposed_state:
//     {
//     "instance_id":   "ins-1",   // 纯 computed：沿用 priorState
//     "instance_name": "new",     // required：取 config
//     "data_disks": [
//     {"disk_id": "d-1", "disk_size": 100, "kms_key_id": nil}, // [0] 对齐旧项：disk_id 沿用，kms_key_id 命中 recompute 置 nil
//     {"disk_id": nil,   "disk_size": 200, "kms_key_id": nil}, // [1] 新增元素：priorItem=nil，按创建规则置 nil
//     ]
//     }
func ComposeProposedState(block *tfjson.SchemaBlock, priorState, config map[string]any,
	recompute []string) (map[string]any, error) {

	if block == nil {
		return nil, errf.New(errf.InvalidParameter, "resource schema block is nil")
	}

	patterns, err := buildRecomputePatterns(block, recompute)
	if err != nil {
		return nil, err
	}

	if config == nil {
		return nil, nil
	}

	if err := validateBlockConfig(block, config, ""); err != nil {
		return nil, err
	}

	return composeBlockState(block, priorState, config, patterns, nil), nil
}

// buildRecomputePatterns validates each path in recompute against the SchemaBlock tree and
// compiles it into step patterns.
//
// 支持的 recompute 路径格式示例：
//   - 顶层属性：         "bk_module_id"
//   - Single 嵌套块属性： "system_disk.disk_type" 或 AttributeNestedType "network.private_ip"
//   - List 嵌套块属性：   "data_disks[0].kms_key_id"（指定下标）或 "data_disks.kms_key_id"（通配所有元素）
//   - Map 嵌套块属性：    `labels_map["env"].tag_id`、`labels_map["app.k8s.io/name"].tag_id`（指定动态 key，允许含 '.'）
//     或 "labels_map.tag_id"（省略动态 key，通配 labels_map 下所有字典项的 tag_id）
//   - 多层嵌套组合属性：  `data_disks[0].labels_map["env"].tag_id`、`data_disks.labels_map.tag_id`
func buildRecomputePatterns(block *tfjson.SchemaBlock, recompute []string) ([][]recomputeStep, error) {
	patterns := make([][]recomputeStep, 0, len(recompute))
	for _, field := range recompute {
		steps, ok := parseRecomputePath(field)
		if !ok {
			return nil, errf.Newf(errf.InvalidParameter, "invalid recompute attribute path %q", field)
		}
		attr, found := findAttributeBySteps(block, steps)
		if !found || attr == nil {
			return nil, errf.Newf(errf.InvalidParameter, "unknown attribute %q in recompute", field)
		}
		if !(attr.Optional && attr.Computed) {
			return nil, errf.Newf(errf.InvalidParameter,
				"recompute attribute %q must be an optional+computed attribute in schema", field)
		}
		patterns = append(patterns, steps)
	}
	return patterns, nil
}

// findAttributeBySteps 沿解析后的路径步骤在 SchemaBlock 树中递归查找目标 SchemaAttribute。
func findAttributeBySteps(curr *tfjson.SchemaBlock, steps []recomputeStep) (*tfjson.SchemaAttribute, bool) {
	if curr == nil || len(steps) == 0 || steps[0].kind != recomputeStepAttr {
		return nil, false
	}
	key := steps[0].attr
	if len(steps) == 1 {
		attr, ok := curr.Attributes[key]
		return attr, ok && attr != nil
	}

	bt := lookupChildBlockType(curr, key)
	if bt == nil || bt.Block == nil {
		return nil, false
	}

	switch steps[1].kind {
	case recomputeStepIndex:
		if !isSliceNestingMode(bt.NestingMode) || len(steps) < 3 {
			return nil, false
		}
		return findAttributeBySteps(bt.Block, steps[2:])
	case recomputeStepMapKey:
		if bt.NestingMode != tfjson.SchemaNestingModeMap || len(steps) < 3 {
			return nil, false
		}
		return findAttributeBySteps(bt.Block, steps[2:])
	default:
		return findAttributeBySteps(bt.Block, steps[1:])
	}
}

// lookupChildBlockType 统一从当前 SchemaBlock 的 NestedBlocks（SDKv2 block_types）
// 或 Attributes[key].AttributeNestedType（Plugin Framework nested_type）中获取子块定义。
func lookupChildBlockType(curr *tfjson.SchemaBlock, key string) *tfjson.SchemaBlockType {
	if bt, ok := curr.NestedBlocks[key]; ok && bt != nil {
		return bt
	}
	if attr, ok := curr.Attributes[key]; ok && attr != nil && attr.AttributeNestedType != nil {
		return pluginschema.ToSyntheticBlockType(attr.AttributeNestedType)
	}
	return nil
}

// validateBlockConfig 递归校验当前 SchemaBlock 层级下的用户 config：
//  1. 拦截既不在 Attributes 也不在 NestedBlocks 中的未知字段；
//  2. 拦截非 nil 的纯 computed 属性（computed=true, required=false, optional=false）；
//  3. 若普通属性声明了 AttributeType，提前调用 ValidateCtyType 校验值类型；
//  4. 若属性为 AttributeNestedType 或属于 NestedBlocks，继续向下递归校验子块内容。
func validateBlockConfig(block *tfjson.SchemaBlock, config map[string]any, prefix string) error {
	for k, v := range config {
		fieldPath := pluginschema.JoinFieldPath(prefix, k)
		attr, isAttr := block.Attributes[k]
		bt, isBlock := block.NestedBlocks[k]
		if !isAttr && !isBlock {
			return errf.Newf(errf.InvalidParameter, "unknown attribute %q in config", fieldPath)
		}
		if isAttr && attr != nil && v != nil {
			if pluginschema.IsComputedOnly(attr) {
				return errf.Newf(errf.InvalidParameter, "computed-only attribute %q cannot be set in config", fieldPath)
			}
			if attr.AttributeNestedType != nil {
				bt = pluginschema.ToSyntheticBlockType(attr.AttributeNestedType)
				isBlock = true
			}
			if attr.AttributeNestedType == nil && attr.AttributeType != cty.NilType {
				if err := pluginschema.ValidateCtyType(attr.AttributeType, v, fieldPath); err != nil {
					return err
				}
			}
		}
		if isBlock && bt != nil && v != nil {
			if err := validateNestedBlockConfig(bt, v, fieldPath); err != nil {
				return err
			}
		}
	}
	return nil
}

// validateNestedBlockConfig 按嵌套块的 NestingMode 校验 config 值的容器类型并剥壳递归：
//   - Single / Group 模式：要求 val 为 map[string]any，例如 {"system_disk": {"disk_size": 100}}
//   - Map 模式：           要求 val 为 map[string]map[string]any，例如 {"labels_map": {"env": {"value": "prod"}}}
//   - List / Set 模式：    要求 val 为 []map[string]any，例如 {"data_disks": [{"disk_size": 100}]}
func validateNestedBlockConfig(bt *tfjson.SchemaBlockType, val any, fieldPath string) error {
	if bt.Block == nil {
		return nil
	}
	switch bt.NestingMode {
	case tfjson.SchemaNestingModeSingle, tfjson.SchemaNestingModeGroup:
		subMap, ok := val.(map[string]any)
		if !ok {
			return errf.Newf(errf.InvalidParameter, "nested block %q expects object value", fieldPath)
		}
		return validateBlockConfig(bt.Block, subMap, fieldPath)
	case tfjson.SchemaNestingModeMap:
		return validateMapNestedBlock(bt.Block, val, fieldPath)
	default:
		return validateSliceNestedBlock(bt.Block, val, fieldPath)
	}
}

func validateMapNestedBlock(block *tfjson.SchemaBlock, val any, fieldPath string) error {
	outerMap, ok := val.(map[string]any)
	if !ok {
		return errf.Newf(errf.InvalidParameter, "nested block %q expects map of objects", fieldPath)
	}
	for k, item := range outerMap {
		itemPath := fmt.Sprintf("%s[%q]", fieldPath, k)
		itemMap, ok := item.(map[string]any)
		if !ok {
			return errf.Newf(errf.InvalidParameter, "nested block element %q expects object value", itemPath)
		}
		if err := validateBlockConfig(block, itemMap, itemPath); err != nil {
			return err
		}
	}
	return nil
}

func validateSliceNestedBlock(block *tfjson.SchemaBlock, val any, fieldPath string) error {
	sliceVal, ok := val.([]any)
	if !ok {
		return errf.Newf(errf.InvalidParameter, "nested block %q expects array of objects", fieldPath)
	}
	for i, item := range sliceVal {
		itemPath := fmt.Sprintf("%s[%d]", fieldPath, i)
		itemMap, ok := item.(map[string]any)
		if !ok {
			return errf.Newf(errf.InvalidParameter, "nested block element %q expects object value", itemPath)
		}
		if err := validateBlockConfig(block, itemMap, itemPath); err != nil {
			return err
		}
	}
	return nil
}

// composeBlockState 递归合成单个 SchemaBlock 层级的 proposed_state：
//  1. 遍历 Attributes：普通属性按 4 类属性规则合成；AttributeNestedType 递归合成子属性；
//  2. 遍历 NestedBlocks：当 config 中存在该子块时，取出 priorState 同名子块对齐并递归合成。
func composeBlockState(block *tfjson.SchemaBlock, priorState, config map[string]any,
	patterns [][]recomputeStep, prefix []recomputeStep) map[string]any {

	proposed := make(map[string]any, len(block.Attributes)+len(block.NestedBlocks))
	for name, attr := range block.Attributes {
		if attr == nil {
			continue
		}
		fieldPath := appendStep(prefix, recomputeStep{kind: recomputeStepAttr, attr: name})
		if attr.AttributeNestedType != nil {
			proposed[name] = composeNestedAttrValue(name, fieldPath, attr, priorState, config, patterns)
			continue
		}
		proposed[name] = composeAttributeValue(name, fieldPath, attr, priorState, config, patterns)
	}

	for name, bt := range block.NestedBlocks {
		val, ok := config[name]
		if !ok {
			continue
		}
		if val == nil || bt == nil || bt.Block == nil {
			proposed[name] = val
			continue
		}
		var rawPrior any
		if priorState != nil {
			rawPrior = priorState[name]
		}
		fieldPath := appendStep(prefix, recomputeStep{kind: recomputeStepAttr, attr: name})
		proposed[name] = composeNestedBlockValue(bt, rawPrior, val, patterns, fieldPath)
	}

	return proposed
}

// composeNestedAttrValue 处理 Plugin Framework 风格的嵌套属性（AttributeNestedType）：
//   - 若用户在 config 中未传该外层属性（或传 nil）：退化为按外层 attr 自身的 Optional/Computed 规则处理；
//   - 若用户在 config 中传入了非 nil 的子对象：将其与 priorState[name] 对齐递归合成。
func composeNestedAttrValue(name string, fieldPath []recomputeStep, attr *tfjson.SchemaAttribute,
	priorState, config map[string]any, patterns [][]recomputeStep) any {

	rawCfg, hasCfg := config[name]
	if !hasCfg || rawCfg == nil {
		return composeAttributeValue(name, fieldPath, attr, priorState, config, patterns)
	}
	var rawPrior any
	if priorState != nil {
		rawPrior = priorState[name]
	}
	bt := pluginschema.ToSyntheticBlockType(attr.AttributeNestedType)
	return composeNestedBlockValue(bt, rawPrior, rawCfg, patterns, fieldPath)
}

// composeNestedBlockValue 按 NestingMode 将嵌套块的旧状态 rawPrior 与新配置 rawCfg 对齐并递归合成：
//   - Single / Group：priorMap 与 cfgMap 一对一对齐；
//   - Map：           按字典 key 对齐 priorOuter[k] 与 cfgOuter[k]，追加 MapKey(k) 步骤；
//   - List / Set：    按下标 i 对齐 priorSlice[i] 与 cfgSlice[i]，追加 Index(i) 步骤。
func composeNestedBlockValue(bt *tfjson.SchemaBlockType, rawPrior, rawCfg any,
	patterns [][]recomputeStep, fieldPath []recomputeStep) any {

	switch bt.NestingMode {
	case tfjson.SchemaNestingModeSingle, tfjson.SchemaNestingModeGroup:
		cfgMap, _ := rawCfg.(map[string]any)
		priorMap, _ := rawPrior.(map[string]any)
		return composeBlockState(bt.Block, priorMap, cfgMap, patterns, fieldPath)
	case tfjson.SchemaNestingModeMap:
		cfgOuter, _ := rawCfg.(map[string]any)
		priorOuter, _ := rawPrior.(map[string]any)
		out := make(map[string]any, len(cfgOuter))
		for k, item := range cfgOuter {
			cfgItem, _ := item.(map[string]any)
			var priorItem map[string]any
			if priorOuter != nil {
				priorItem, _ = priorOuter[k].(map[string]any)
			}
			itemPath := appendStep(fieldPath, recomputeStep{kind: recomputeStepMapKey, mapKey: k})
			out[k] = composeBlockState(bt.Block, priorItem, cfgItem, patterns, itemPath)
		}
		return out
	default:
		cfgSlice, _ := rawCfg.([]any)
		priorSlice, _ := rawPrior.([]any)
		out := make([]any, len(cfgSlice))
		for i, item := range cfgSlice {
			cfgItem, _ := item.(map[string]any)
			var priorItem map[string]any
			if i < len(priorSlice) {
				priorItem, _ = priorSlice[i].(map[string]any)
			}
			itemPath := appendStep(fieldPath, recomputeStep{kind: recomputeStepIndex, index: i})
			out[i] = composeBlockState(bt.Block, priorItem, cfgItem, patterns, itemPath)
		}
		return out
	}
}

// composeAttributeValue 按 Schema 属性的 4 类规则合成单个叶子属性的值：
//  1. 纯 computed（computed=true, required=false, optional=false，如 bk_host_id）：
//     创建时（priorState==nil）置 nil；更新时沿用 priorState[name]。
//  2. optional + computed（optional=true, computed=true，如 bk_module_id）：
//     - config 显式传了非 nil 值 -> 取 config[name]；
//     - config 未传或为 nil：创建时置 nil；更新时若命中 recompute 则显式置 nil 触发重算，否则沿用 priorState[name]。
//  3. required 或纯 optional（computed=false，如 bk_biz_id、operator）：
//     取 config[name]（未传则为 nil）。
func composeAttributeValue(name string, fieldPath []recomputeStep, attr *tfjson.SchemaAttribute,
	priorState, config map[string]any, patterns [][]recomputeStep) any {

	if pluginschema.IsComputedOnly(attr) {
		if priorState == nil {
			return nil
		}
		return priorState[name]
	}

	if attr.Optional && attr.Computed {
		if val, ok := config[name]; ok && val != nil {
			return val
		}
		if priorState == nil {
			return nil
		}
		if shouldRecomputePath(fieldPath, patterns) {
			return nil
		}
		return priorState[name]
	}

	if val, ok := config[name]; ok {
		return val
	}
	return nil
}

func shouldRecomputePath(actual []recomputeStep, patterns [][]recomputeStep) bool {
	for _, pattern := range patterns {
		if matchRecomputeSteps(actual, pattern) {
			return true
		}
	}
	return false
}

// matchRecomputeSteps 判断实际属性路径是否命中某条 recompute 模式路径。
// 当 pattern 在 List/Set 或 Map 块后未指定具体下标/key（即省略 [...]）时，通配跳过 actual 中的对应 Index/MapKey 步骤。
func matchRecomputeSteps(actual, pattern []recomputeStep) bool {
	ai, pi := 0, 0
	for pi < len(pattern) && ai < len(actual) {
		pStep := pattern[pi]
		aStep := actual[ai]
		if pStep.kind == recomputeStepAttr {
			if aStep.kind != recomputeStepAttr || aStep.attr != pStep.attr {
				return false
			}
			ai++
			pi++
			// 若 actual 下一步为下标/mapKey，而 pattern 下一步不是下标/mapKey，视为该层通配跳过。
			if ai < len(actual) && actual[ai].kind != recomputeStepAttr &&
				(pi >= len(pattern) || pattern[pi].kind == recomputeStepAttr) {
				ai++
			}
			continue
		}
		if aStep != pStep {
			return false
		}
		ai++
		pi++
	}
	return ai == len(actual) && pi == len(pattern)
}

func appendStep(prefix []recomputeStep, step recomputeStep) []recomputeStep {
	next := make([]recomputeStep, len(prefix)+1)
	copy(next, prefix)
	next[len(prefix)] = step
	return next
}
func isSliceNestingMode(mode tfjson.SchemaNestingMode) bool {
	return mode == tfjson.SchemaNestingModeList || mode == tfjson.SchemaNestingModeSet
}

// parseRecomputePath 解析 recompute 路径为结构化步骤序列：
//   - "system_disk.disk_type"                 -> [Attr("system_disk"), Attr("disk_type")]
//   - "data_disks[0].kms_key_id"              -> [Attr("data_disks"), Index(0), Attr("kms_key_id")]
//   - `labels_map["app.k8s.io/name"].tag_id`  -> [Attr("labels_map"), MapKey("app.k8s.io/name"), Attr("tag_id")]
//   - "data_disks.labels_map.tag_id"          -> [Attr("data_disks"), Attr("labels_map"), Attr("tag_id")]
func parseRecomputePath(path string) ([]recomputeStep, bool) {
	if path == "" {
		return nil, false
	}

	var steps []recomputeStep
	i := 0
	for i < len(path) {
		nameStart := i
		for i < len(path) && path[i] != '.' && path[i] != '[' {
			if path[i] == ']' || path[i] == '"' {
				return nil, false
			}
			i++
		}
		if i == nameStart {
			return nil, false
		}
		steps = append(steps, recomputeStep{kind: recomputeStepAttr, attr: path[nameStart:i]})

		if i < len(path) && path[i] == '[' {
			step, nextIdx, ok := parseBracketStep(path, i)
			if !ok {
				return nil, false
			}
			steps = append(steps, step)
			i = nextIdx
		}

		if i == len(path) {
			break
		}
		if path[i] != '.' || i+1 == len(path) {
			return nil, false
		}
		i++
	}
	return steps, len(steps) > 0
}

func parseBracketStep(path string, openIdx int) (recomputeStep, int, bool) {
	if openIdx+1 >= len(path) {
		return recomputeStep{}, 0, false
	}
	if path[openIdx+1] == '"' {
		key, nextIdx, ok := parseQuotedMapKey(path, openIdx+2)
		if !ok {
			return recomputeStep{}, 0, false
		}
		return recomputeStep{kind: recomputeStepMapKey, mapKey: key}, nextIdx, true
	}
	idx, nextIdx, ok := parseSliceIndex(path, openIdx+1)
	if !ok {
		return recomputeStep{}, 0, false
	}
	return recomputeStep{kind: recomputeStepIndex, index: idx}, nextIdx, true
}

// parseQuotedMapKey 解析 ["..."] 中引号内的 map key（支持 \" 与 \\ 转义），返回 key 与 ']' 之后的下标。
func parseQuotedMapKey(path string, startIdx int) (string, int, bool) {
	var buf strings.Builder
	i := startIdx
	for i < len(path) {
		ch := path[i]
		if ch == '\\' {
			if i+1 >= len(path) || (path[i+1] != '"' && path[i+1] != '\\') {
				return "", 0, false
			}
			buf.WriteByte(path[i+1])
			i += 2
			continue
		}
		if ch == '"' {
			if i+1 >= len(path) || path[i+1] != ']' {
				return "", 0, false
			}
			return buf.String(), i + 2, true
		}
		buf.WriteByte(ch)
		i++
	}
	return "", 0, false
}

// parseSliceIndex 解析 [0] 中的非负整数下标，返回整数值与 ']' 之后的下标。
func parseSliceIndex(path string, startIdx int) (int, int, bool) {
	i := startIdx
	for i < len(path) && path[i] != ']' {
		if path[i] < '0' || path[i] > '9' {
			return 0, 0, false
		}
		i++
	}
	if i == startIdx || i >= len(path) {
		return 0, 0, false
	}
	idx, err := strconv.Atoi(path[startIdx:i])
	if err != nil {
		return 0, 0, false
	}
	return idx, i + 1, true
}
