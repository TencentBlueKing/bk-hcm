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

// Package instance 提供 hc-service 侧插件实例核心业务逻辑与属性拆分合并能力。
package instance

import (
	"fmt"

	pluginschema "hcm/cmd/hc-service/logics/iac-plugin/schema"
	"hcm/pkg/criteria/errf"
	"hcm/pkg/tools/maps"

	tfjson "github.com/hashicorp/terraform-json"
	"github.com/zclconf/go-cty/cty"
)

// MergeAndValidateProviderConfig 将北向传入的 providerConfig 按顶层键覆盖合并到实例属性，并按 Provider Schema 校验。
// 对齐 Terraform null 语义：providerConfig 中值为 nil 的键跳过不覆盖，沿用实例默认属性。
func MergeAndValidateProviderConfig(block *tfjson.SchemaBlock, baseProps, providerConfig map[string]any) (
	map[string]any, error) {

	if len(providerConfig) == 0 {
		return baseProps, nil
	}

	merged := maps.Clone(baseProps)
	if merged == nil {
		merged = make(map[string]any, len(providerConfig))
	}
	for k, v := range providerConfig {
		if v == nil {
			continue
		}
		merged[k] = v
	}

	if _, _, err := splitAndValidateProperties(block, merged); err != nil {
		return nil, err
	}
	return merged, nil
}

// splitAndValidateProperties 基于 Provider SchemaBlock 校验 properties，并按属性敏感标记同构拆分为 attrs 与 secretAttrs。
func splitAndValidateProperties(block *tfjson.SchemaBlock, properties map[string]any) (
	map[string]any, map[string]any, error) {

	if block == nil {
		return nil, nil, errf.New(errf.InvalidParameter, "provider schema block is nil")
	}
	return splitBlockProperties(block, properties, "")
}

// splitBlockProperties 递归校验当前 SchemaBlock 层级的属性与子块，并按敏感标记同构拆分为 attrs 与 secretAttrs。
func splitBlockProperties(block *tfjson.SchemaBlock, props map[string]any, prefix string) (map[string]any,
	map[string]any, error) {

	// 1. 校验当前 Block 层级声明的必填属性与最小数量大于 0 的嵌套子块是否缺失
	if err := validateRequiredBlockFields(block, props, prefix); err != nil {
		return nil, nil, err
	}

	// 2. 遍历调用方传入的属性键值，按 Attributes 或 NestedBlocks 递归校验并拆分
	attrs := make(map[string]any)
	secretAttrs := make(map[string]any)
	for key, val := range props {
		if val == nil {
			continue
		}
		fieldPath := pluginschema.JoinFieldPath(prefix, key)

		// 命中当前层的 Attributes（含标量、集合、cty.Object 以及 Plugin Framework 的 NestedAttribute）
		if attr, ok := block.Attributes[key]; ok && attr != nil {
			subAttrs, subSecrets, hasAttrs, hasSecrets, err := splitAndValidateAttribute(attr, val, fieldPath)
			if err != nil {
				return nil, nil, err
			}
			if hasAttrs {
				attrs[key] = subAttrs
			}
			if hasSecrets {
				secretAttrs[key] = subSecrets
			}
			continue
		}

		// 命中当前层的 NestedBlocks（传统 SDKv2 block_types 嵌套块）
		if blockType, ok := block.NestedBlocks[key]; ok && blockType != nil {
			subAttrs, subSecrets, hasAttrs, hasSecrets, err := splitNestedBlockValue(blockType, val, fieldPath)
			if err != nil {
				return nil, nil, err
			}
			if hasAttrs {
				attrs[key] = subAttrs
			}
			if hasSecrets {
				secretAttrs[key] = subSecrets
			}
			continue
		}

		return nil, nil, errf.Newf(errf.InvalidParameter,
			"unknown property %q is not defined in provider schema", fieldPath)
	}

	return attrs, secretAttrs, nil
}

// validateRequiredBlockFields 校验当前 SchemaBlock 层级下的必填属性（Required=true）与必传子块（MinItems>0）；
// 子块内部的必填项会在后续递归调用 splitBlockProperties 时逐层触发本函数完成校验。
func validateRequiredBlockFields(block *tfjson.SchemaBlock, props map[string]any, prefix string) error {
	for key, attr := range block.Attributes {
		if attr == nil || !attr.Required {
			continue
		}
		fieldPath := pluginschema.JoinFieldPath(prefix, key)
		val, exists := props[key]
		if !exists || val == nil {
			return errf.Newf(errf.InvalidParameter, "required property %q is missing", fieldPath)
		}
	}

	for key, blockType := range block.NestedBlocks {
		if blockType == nil || blockType.MinItems == 0 {
			continue
		}
		fieldPath := pluginschema.JoinFieldPath(prefix, key)
		val, exists := props[key]
		if !exists || val == nil {
			return errf.Newf(errf.InvalidParameter,
				"nested block %q requires at least %d items", fieldPath, blockType.MinItems)
		}
	}

	return nil
}

// splitAndValidateAttribute 校验单个 SchemaAttribute 并按 Sensitive 标记拆分返回值：
// - 若为 Plugin Framework 的 AttributeNestedType（nested_type），将其适配为虚拟 SchemaBlockType 复用嵌套块递归校验与拆分；
// - 若为常规 AttributeType（cty.Type），校验标量/集合/对象/元组类型后按外层 Sensitive 归入 attrs 或 secretAttrs。
func splitAndValidateAttribute(attr *tfjson.SchemaAttribute, val any, fieldPath string) (any, any, bool, bool, error) {
	if pluginschema.IsComputedOnly(attr) {
		return nil, nil, false, false, errf.Newf(errf.InvalidParameter,
			"property %q is computed read-only and cannot be set", fieldPath)
	}

	// 将 Plugin Framework 的 AttributeNestedType 包装为等价的 SchemaBlockType 复用嵌套块递归校验与拆分逻辑。
	if attr.AttributeNestedType != nil {
		syntheticBlockType := pluginschema.ToSyntheticBlockType(attr.AttributeNestedType)
		subAttrs, subSecrets, hasAttrs, hasSecrets, err := splitNestedBlockValue(syntheticBlockType, val, fieldPath)
		if err != nil {
			return nil, nil, false, false, err
		}
		// 若父属性自身标记了 Sensitive=true，则整棵子树统一归入 secretAttrs
		if attr.Sensitive {
			return nil, val, false, true, nil
		}
		return subAttrs, subSecrets, hasAttrs, hasSecrets, nil
	}

	// 常规属性（非 nested_type）：通过 cty.Type 声明值类型（标量 string/number/bool，或复合类型 list/set/map/object/tuple）。
	// 由于 cty.Type 仅描述数据结构与元素类型，不包含子字段级的 Sensitive 元数据，
	// 因此完成递归类型校验后，直接按当前属性外层的 Sensitive 标记将整个属性值归入 attrs 或 secretAttrs。
	if attr.AttributeType != cty.NilType {
		if err := pluginschema.ValidateCtyType(attr.AttributeType, val, fieldPath); err != nil {
			return nil, nil, false, false, err
		}
	}

	if attr.Sensitive {
		return nil, val, false, true, nil
	}
	return val, nil, true, false, nil
}

// splitNestedBlockValue 按嵌套模式（single/group、map、list/set）分发嵌套块或嵌套属性的递归校验与拆分。
func splitNestedBlockValue(blockType *tfjson.SchemaBlockType, val any, fieldPath string) (any, any, bool, bool, error) {
	if blockType.Block == nil {
		return nil, nil, false, false, errf.Newf(errf.InvalidParameter,
			"nested block %q schema block definition is nil", fieldPath)
	}

	switch blockType.NestingMode {
	case tfjson.SchemaNestingModeSingle, tfjson.SchemaNestingModeGroup:
		subMap, ok := val.(map[string]any)
		if !ok {
			return nil, nil, false, false, errf.Newf(errf.InvalidParameter,
				"nested block %q expects object value", fieldPath)
		}
		subAttrs, subSecrets, err := splitBlockProperties(blockType.Block, subMap, fieldPath)
		if err != nil {
			return nil, nil, false, false, err
		}
		// 显式传入的嵌套块骨架始终由 attrs 保留，即使内部无非敏感字段；secretAttrs 仅在存在敏感字段时写入。
		return subAttrs, subSecrets, true, len(subSecrets) > 0, nil
	case tfjson.SchemaNestingModeMap:
		return splitMapNestedBlock(blockType, val, fieldPath)
	default:
		return splitSliceNestedBlock(blockType, val, fieldPath)
	}
}

// splitSliceNestedBlock 处理 list/set 模式的嵌套块数组，校验 MinItems/MaxItems，
// 并使用空对象 {} 占位保持 attrs 与 secretAttrs 数组下标对齐。
func splitSliceNestedBlock(blockType *tfjson.SchemaBlockType, val any, fieldPath string) (any, any, bool, bool, error) {
	sliceVal, ok := val.([]any)
	if !ok {
		return nil, nil, false, false, errf.Newf(errf.InvalidParameter,
			"nested block %q expects array of objects", fieldPath)
	}
	if blockType.MinItems > 0 && uint64(len(sliceVal)) < blockType.MinItems {
		return nil, nil, false, false, errf.Newf(errf.InvalidParameter,
			"nested block %q requires at least %d items", fieldPath, blockType.MinItems)
	}
	if blockType.MaxItems > 0 && uint64(len(sliceVal)) > blockType.MaxItems {
		return nil, nil, false, false, errf.Newf(errf.InvalidParameter,
			"nested block %q allows at most %d items", fieldPath, blockType.MaxItems)
	}

	attrsSlice := make([]any, len(sliceVal))
	secretSlice := make([]any, len(sliceVal))
	hasAnySecrets := false
	for i, item := range sliceVal {
		itemPath := fmt.Sprintf("%s[%d]", fieldPath, i)
		itemMap, ok := item.(map[string]any)
		if !ok {
			return nil, nil, false, false, errf.Newf(errf.InvalidParameter,
				"nested block element %q expects object value", itemPath)
		}
		subAttrs, subSecrets, err := splitBlockProperties(blockType.Block, itemMap, itemPath)
		if err != nil {
			return nil, nil, false, false, err
		}
		attrsSlice[i] = subAttrs
		if len(subSecrets) > 0 {
			hasAnySecrets = true
			secretSlice[i] = subSecrets
		} else {
			secretSlice[i] = map[string]any{}
		}
	}

	return attrsSlice, secretSlice, true, hasAnySecrets, nil
}

// splitMapNestedBlock 处理 map 模式的嵌套块字典，校验 MinItems/MaxItems 并按 key 递归校验拆分。
func splitMapNestedBlock(blockType *tfjson.SchemaBlockType, val any, fieldPath string) (any, any, bool, bool, error) {
	outerMap, ok := val.(map[string]any)
	if !ok {
		return nil, nil, false, false, errf.Newf(errf.InvalidParameter,
			"nested block %q expects map of objects", fieldPath)
	}
	if blockType.MinItems > 0 && uint64(len(outerMap)) < blockType.MinItems {
		return nil, nil, false, false, errf.Newf(errf.InvalidParameter,
			"nested block %q requires at least %d items", fieldPath, blockType.MinItems)
	}
	if blockType.MaxItems > 0 && uint64(len(outerMap)) > blockType.MaxItems {
		return nil, nil, false, false, errf.Newf(errf.InvalidParameter,
			"nested block %q allows at most %d items", fieldPath, blockType.MaxItems)
	}

	attrsMap := make(map[string]any)
	secretMap := make(map[string]any)
	for k, item := range outerMap {
		itemPath := pluginschema.JoinFieldPath(fieldPath, k)
		itemMap, ok := item.(map[string]any)
		if !ok {
			return nil, nil, false, false, errf.Newf(errf.InvalidParameter,
				"nested block element %q expects object value", itemPath)
		}
		subAttrs, subSecrets, err := splitBlockProperties(blockType.Block, itemMap, itemPath)
		if err != nil {
			return nil, nil, false, false, err
		}
		attrsMap[k] = subAttrs
		if len(subSecrets) > 0 {
			secretMap[k] = subSecrets
		}
	}

	return attrsMap, secretMap, true, len(secretMap) > 0, nil
}

// mergeInstanceProperties 将同构拆分的 attrs 与解密后的 secretAttrs 深度合并为完整 properties。
func mergeInstanceProperties(attrs, secretAttrs map[string]any) map[string]any {
	merged := make(map[string]any)
	for k, v := range attrs {
		merged[k] = v
	}
	for k, secretVal := range secretAttrs {
		existing, exists := merged[k]
		if !exists {
			merged[k] = secretVal
			continue
		}
		merged[k] = mergeJSONNode(existing, secretVal)
	}
	return merged
}

// mergeJSONNode 按节点类型递归合并普通属性节点与敏感属性节点。
func mergeJSONNode(attrNode, secretNode any) any {
	// 1. 若两侧均为对象（map），按字段键递归深度合并
	attrMap, attrIsMap := attrNode.(map[string]any)
	secretMap, secretIsMap := secretNode.(map[string]any)
	if attrIsMap && secretIsMap {
		return mergeInstanceProperties(attrMap, secretMap)
	}

	// 2. 若两侧均为数组（slice），按下标对齐逐项合并（拆分时曾用空对象占位以保持下标对齐）
	attrSlice, attrIsSlice := attrNode.([]any)
	secretSlice, secretIsSlice := secretNode.([]any)
	if attrIsSlice && secretIsSlice {
		maxLen := len(attrSlice)
		if len(secretSlice) > maxLen {
			maxLen = len(secretSlice)
		}
		res := make([]any, maxLen)
		for i := 0; i < maxLen; i++ {
			switch {
			case i < len(attrSlice) && i < len(secretSlice):
				res[i] = mergeJSONNode(attrSlice[i], secretSlice[i])
			case i < len(attrSlice):
				res[i] = attrSlice[i]
			default:
				res[i] = secretSlice[i]
			}
		}
		return res
	}

	// 3. 标量叶子节点或类型不一致时，以敏感属性节点值覆盖
	return secretNode
}
