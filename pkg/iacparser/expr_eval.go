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

package iacparser

import (
	"fmt"
	"sort"
	"strings"

	"hcm/pkg/tools/maps"

	"github.com/hashicorp/hcl/v2"
	"github.com/hashicorp/hcl/v2/hclsyntax"
	"github.com/zclconf/go-cty/cty"
	"github.com/zclconf/go-cty/cty/convert"
	"github.com/zclconf/go-cty/cty/function"
)

// evalValue 表示阶段一对一个 HCL 表达式求值后的结果，有两种情况：
//  1. 静态值（isPending == false）：阶段一就能直接算出具体值，结果存在 ctyVal 里。
//     比如 "127.0.0.1/16" 或 var.bk_biz_id（值为 213）。
//  2. 动态引用（isPending == true）：表达式直接或间接引用了其他资源的输出属性，需要留到阶段二再算。
//     比如在子模块 module.app 里引用 var.subnet_id（由父模块传入 module.network.subnet_id，底层指向 tencentcloud_subnet.app.id），
//     此时 exprStr 为 "module.network.tencentcloud_subnet.app.id"，deps 为 ["module.network.tencentcloud_subnet.app"]。
type evalValue struct {
	isPending bool
	ctyVal    cty.Value
	exprStr   string
	deps      []string
}

// evalExpr 在阶段一计算 HCL 表达式：
// 如果表达式只涉及字面量、静态 var/local、count.index、each.key 或内置函数，就直接算出 cty.Value；
// 如果表达式直接或通过 var/local/output 间接引用了其他资源的属性，就把其中已知的静态部分替换成字面量，
// 把引用路径改写成源头节点的完整 BlockID，并收集依赖的节点 ID。
//
// 举例：
//  1. 纯静态：upper(var.env)（当 var.env = "prod"） -> 直接算出 "PROD"
//  2. 跨模块引用：var.subnet_id（最终指向 module.network 下的 tencentcloud_subnet.app.id）
//     -> 改写为 "module.network.tencentcloud_subnet.app.id"，依赖为 ["module.network.tencentcloud_subnet.app"]
//  3. 静态与动态混合："${var.env}-${tencentcloud_vpc.main.id}"（当 var.env = "prod"）
//     -> 改写为 "\"prod-${tencentcloud_vpc.main.id}\""，依赖为 ["tencentcloud_vpc.main"]
func evalExpr(expr hclsyntax.Expression, ctx *moduleEvalCtx) (*evalValue, error) {
	// 先看是不是变量或资源引用（如 var.env、local.x、tencentcloud_vpc.main.id），不是再走下面的分支
	chainSegs, ok, err := tryParseRefChain(expr, ctx)
	if err != nil {
		return nil, err
	}
	if ok {
		return resolveRefChain(chainSegs, ctx)
	}

	switch e := expr.(type) {
	// 常量，如 "127.0.0.1/16"、213、true
	case *hclsyntax.LiteralValueExpr:
		return &evalValue{ctyVal: e.Val}, nil
	// 单个插值 "${var.env}"，直接算里面的 var.env
	case *hclsyntax.TemplateWrapExpr:
		return evalExpr(e.Wrapped, ctx)
	// 圆括号 (a + b)
	case *hclsyntax.ParenthesesExpr:
		inner, err := evalExpr(e.Expression, ctx)
		if err != nil || !inner.isPending {
			return inner, err
		}
		return &evalValue{isPending: true, exprStr: "(" + inner.exprStr + ")", deps: inner.deps}, nil
	// 字符串拼接，如 "${var.env}-${tencentcloud_vpc.main.id}"
	case *hclsyntax.TemplateExpr:
		return evalTemplateExpr(e, ctx)
	// 函数调用，如 join("-", ["a", "b"])、upper(var.env)
	case *hclsyntax.FunctionCallExpr:
		return evalFunctionCallExpr(e, ctx)
	// 列表，如 ["a", "b"]
	case *hclsyntax.TupleConsExpr:
		return evalTupleConsExpr(e, ctx)
	// 对象，如 { env = "prod", vpc_id = tencentcloud_vpc.main.id }
	case *hclsyntax.ObjectConsExpr:
		return evalObjectConsExpr(e, ctx)
	// [*] 表达式，如 tencentcloud_subnet.sub[*].id
	case *hclsyntax.SplatExpr:
		return evalSplatExpr(e, ctx)
	// for 表达式，如 [for inst in tencentcloud_instance.app : inst.instance_name]
	case *hclsyntax.ForExpr:
		return evalForExpr(e, ctx)
	// 二元运算，如 count.index + 1、a == b
	case *hclsyntax.BinaryOpExpr:
		return evalBinaryOpExpr(e, ctx)
	// 一元运算，如 -5、!var.disabled
	case *hclsyntax.UnaryOpExpr:
		return evalUnaryOpExpr(e, ctx)
	// 三元运算，如 var.enable ? "yes" : "no"
	case *hclsyntax.ConditionalExpr:
		return evalConditionalExpr(e, ctx)
	// 普通下标访问，如 ["sh", "gz"][0]、var.zone_map[d.zone]
	case *hclsyntax.IndexExpr:
		return evalGeneralIndexExpr(e, ctx)
	// 非引用链表达式后的点号/下标访问，如 [for x in list : x][0].name、var.zone_map[d.zone].name
	case *hclsyntax.RelativeTraversalExpr:
		return evalRelativeTraversalExpr(e, ctx)
	default:
		return nil, fmt.Errorf("unsupported HCL expression type %T", expr)
	}
}

// tryParseRefChain 尝试把链式属性访问表达式（含动态下标如 [count.index] 或 [each.key]）展平为 []addrSegment。
//
// 举例：
//
//	输入表达式：tencentcloud_subnet.sub[count.index].id（当前实例 count.index == 1）
//	先算出下标 count.index 为 1，再拼成 [tencentcloud_subnet, sub[1], id]。
func tryParseRefChain(expr hclsyntax.Expression, ctx *moduleEvalCtx) ([]addrSegment, bool, error) {
	switch e := expr.(type) {
	// tencentcloud_subnet.sub[*].id 里代表 [*] 本身的节点
	case *hclsyntax.AnonSymbolExpr:
		return nil, true, nil
	// 不带变量下标的普通路径（如 tencentcloud_subnet.sub[0].id）；
	// 或带变量下标时最左边的部分（如 tencentcloud_subnet.sub[count.index].id 里的 tencentcloud_subnet.sub）
	case *hclsyntax.ScopeTraversalExpr:
		segs, err := traversalToSegments(e.Traversal)
		return segs, true, err
	// 方括号里是变量（如 tencentcloud_subnet.sub[count.index]）：
	// e.Collection 是方括号左边的 tencentcloud_subnet.sub，e.Key 是方括号里的 count.index
	case *hclsyntax.IndexExpr:
		baseSegs, ok, err := tryParseRefChain(e.Collection, ctx)
		if err != nil || !ok || len(baseSegs) == 0 {
			return nil, false, err
		}
		keyVal, err := evalExpr(e.Key, ctx)
		if err != nil {
			return nil, false, err
		}
		if keyVal.isPending {
			return nil, false, nil
		}
		lastIdx := len(baseSegs) - 1
		indexedSeg, err := attachCtyIndexToSegment(baseSegs[lastIdx], keyVal.ctyVal)
		if err != nil {
			return nil, false, err
		}
		baseSegs[lastIdx] = indexedSeg
		return baseSegs, true, nil
	// 变量方括号后面又点了属性（如 tencentcloud_subnet.sub[count.index].id）：
	// e.Source 是点号左边的 tencentcloud_subnet.sub[count.index]，e.Traversal 是点号右边的 .id
	case *hclsyntax.RelativeTraversalExpr:
		baseSegs, ok, err := tryParseRefChain(e.Source, ctx)
		if err != nil || !ok {
			return nil, false, err
		}
		relSegs, err := traversalToSegments(e.Traversal)
		if err != nil {
			return nil, false, err
		}
		return append(baseSegs, relSegs...), true, nil
	default:
		return nil, false, nil
	}
}

// resolveRefChain 根据引用链第一段名字分发解析（先查 for 局部变量，再查 var/local/count/each/module/data/import 或资源名）。
func resolveRefChain(segs []addrSegment, ctx *moduleEvalCtx) (*evalValue, error) {
	if len(segs) == 0 {
		return nil, fmt.Errorf("empty reference chain")
	}
	root := segs[0].Name
	// 必须先查 forVars，避免循环变量叫 data、count 或带下划线（如 my_inst）时被下面误判成关键字或资源名
	if fv, ok := ctx.forVars[root]; ok {
		return applyRemainingSegments(fv, segs[0], segs[1:])
	}
	switch root {
	case "var":
		return resolveVarRef(segs, ctx)
	case "local":
		return resolveLocalRef(segs, ctx)
	case "count":
		return resolveCountRef(segs, ctx)
	case "each":
		return resolveEachRef(segs, ctx)
	case "module":
		return resolveModuleOutputRef(segs, ctx)
	case "data", "import":
		return resolveDataOrImportRef(segs, ctx)
	default:
		if strings.Contains(root, "_") {
			return resolveResourceRef(segs, ctx)
		}
		return nil, fmt.Errorf("undefined reference %q", formatSegments(segs))
	}
}

// resolveVarRef 解析 var.<变量名> 引用，支持继续访问变量内部的子属性或下标（比如 var.config.port）。
func resolveVarRef(segs []addrSegment, ctx *moduleEvalCtx) (*evalValue, error) {
	if len(segs) < 2 || segs[0].HasIndex() {
		return nil, fmt.Errorf("invalid var reference %q", formatSegments(segs))
	}
	varName := segs[1].Name
	val, ok := ctx.vars[varName]
	if !ok {
		return nil, fmt.Errorf("undefined variable \"var.%s\"", varName)
	}
	return applyRemainingSegments(val, segs[1], segs[2:])
}

// resolveLocalRef 解析 local.<名称> 引用。
func resolveLocalRef(segs []addrSegment, ctx *moduleEvalCtx) (*evalValue, error) {
	if len(segs) < 2 || segs[0].HasIndex() {
		return nil, fmt.Errorf("invalid local reference %q", formatSegments(segs))
	}
	localName := segs[1].Name
	var val *evalValue
	var err error
	val, ctx, err = getOrEvalLocal(localName, ctx)
	if err != nil {
		return nil, err
	}
	return applyRemainingSegments(val, segs[1], segs[2:])
}

// resolveCountRef 解析 count.index，返回当前实例的整数下标。
func resolveCountRef(segs []addrSegment, ctx *moduleEvalCtx) (*evalValue, error) {
	if len(segs) != 2 || segs[1].Name != "index" || !ctx.hasCount {
		return nil, fmt.Errorf("count.index is not available in this context")
	}
	return &evalValue{ctyVal: cty.NumberIntVal(int64(ctx.countIndex))}, nil
}

// resolveEachRef 解析 for_each 实例里的 each.key 或 each.value（支持继续访问子属性如 each.value.cidr）。
func resolveEachRef(segs []addrSegment, ctx *moduleEvalCtx) (*evalValue, error) {
	if len(segs) < 2 || !ctx.hasEach {
		return nil, fmt.Errorf("each.%s is not available in this context", formatSegments(segs[1:]))
	}
	if segs[1].Name == "key" && len(segs) == 2 && !segs[1].HasIndex() {
		return &evalValue{ctyVal: cty.StringVal(ctx.eachKey)}, nil
	}
	if segs[1].Name == "value" {
		base := &evalValue{ctyVal: ctx.eachVal}
		return applyRemainingSegments(base, segs[1], segs[2:])
	}
	return nil, fmt.Errorf("invalid each reference %q: must be each.key or each.value", formatSegments(segs))
}

// resolveModuleOutputRef 解析对子模块 output 的引用 module.<模块名>.<output名>（若目标子模块尚未展开则按需懒展开）。
// 比如子模块 module.network 里定义了 output "subnet_id" { value = tencentcloud_subnet.app.id }，
// 父模块引用 module.network.subnet_id 时，会直接拿到子模块里算好的 "module.network.tencentcloud_subnet.app.id"。
func resolveModuleOutputRef(segs []addrSegment, ctx *moduleEvalCtx) (*evalValue, error) {
	if len(segs) < 3 || segs[0].HasIndex() {
		return nil, fmt.Errorf("invalid module output reference %q", formatSegments(segs))
	}
	// 拦截子模块自己引用自己（例如 count = 2 的 module "vpc"，算第 1 个实例时去读刚算完的 module.vpc[0].out）
	if ctx != nil && ctx.visitingModules[segs[1].Name] {
		return nil, fmt.Errorf("cycle detected between module calls involving \"module.%s\"", segs[1].Name)
	}
	modKey := segs[1].String()
	outName := segs[2].Name
	outs, ok := ctx.childOutputs[modKey]
	if !ok {
		if err := getOrExpandChildModule(segs[1].Name, ctx); err != nil {
			return nil, err
		}
		outs, ok = ctx.childOutputs[modKey]
		if !ok {
			return nil, fmt.Errorf("undefined module reference \"module.%s\"", modKey)
		}
	}
	outVal, ok := outs[outName]
	if !ok {
		return nil, fmt.Errorf("undefined output %q on module %q", outName, modKey)
	}
	return applyRemainingSegments(outVal, segs[2], segs[3:])
}

// resolveDataOrImportRef 解析当前模块内对 data.<type>.<name>.<attr> 或 import.<type>.<name>.<attr> 的引用，
// 并加上当前模块的 modulePrefix 拼成完整 BlockID。
func resolveDataOrImportRef(segs []addrSegment, ctx *moduleEvalCtx) (*evalValue, error) {
	if len(segs) < 3 {
		return nil, fmt.Errorf("incomplete %s reference %q", segs[0].Name, formatSegments(segs))
	}
	baseKey := segs[0].Name + "." + segs[1].Name + "." + segs[2].Name
	resolvedLocalID, err := lookupModuleNodeInstance(baseKey, segs[2], ctx)
	if err != nil {
		// 按单实例没找到，但节点本身存在且只写到 data.<type>.<name>（没带下标也没点属性），按多实例集合展开
		if _, ok := ctx.nodeInstances[baseKey]; ok && len(segs) == 3 && !segs[2].HasIndex() {
			return evalMultiInstanceCollection(baseKey, ctx)
		}
		return nil, err
	}
	fullBlockID := joinModulePrefix(ctx.modulePrefix, resolvedLocalID)
	exprStr := fullBlockID + formatAttrSuffix(segs[3:])
	return &evalValue{isPending: true, exprStr: exprStr, deps: []string{fullBlockID}}, nil
}

// resolveResourceRef 解析当前模块内对普通资源 <type>.<name>.<attr> 的引用。
// 比如在子模块 module.network 里写 tencentcloud_vpc.main.id，
// 会改写成 "module.network.tencentcloud_vpc.main.id"，并记录依赖 "module.network.tencentcloud_vpc.main"。
func resolveResourceRef(segs []addrSegment, ctx *moduleEvalCtx) (*evalValue, error) {
	if len(segs) < 2 {
		return nil, fmt.Errorf("incomplete resource reference %q", formatSegments(segs))
	}
	baseKey := segs[0].Name + "." + segs[1].Name
	resolvedLocalID, err := lookupModuleNodeInstance(baseKey, segs[1], ctx)
	if err != nil {
		// 按单实例没找到，但资源本身存在且只写到 <type>.<name>（如 length(aws_instance.a) 里的 aws_instance.a，没带下标也没点属性），按多实例集合展开
		if _, ok := ctx.nodeInstances[baseKey]; ok && len(segs) == 2 && !segs[1].HasIndex() {
			return evalMultiInstanceCollection(baseKey, ctx)
		}
		return nil, err
	}
	fullBlockID := joinModulePrefix(ctx.modulePrefix, resolvedLocalID)
	exprStr := fullBlockID + formatAttrSuffix(segs[2:])
	return &evalValue{isPending: true, exprStr: exprStr, deps: []string{fullBlockID}}, nil
}

// lookupModuleNodeInstance 检查当前模块里是否存在被引用的节点实例。
// 如果模块里只写了 import { to = tencentcloud_vpc.legacy } 而没有写对应的 resource 块，
// 引用 tencentcloud_vpc.legacy.id 时会自动指向 "import.tencentcloud_vpc.legacy"。
func lookupModuleNodeInstance(baseKey string, nameSeg addrSegment, ctx *moduleEvalCtx) (string, error) {
	wantSuffix := ""
	if nameSeg.HasIndex() {
		wantSuffix = strings.TrimPrefix(nameSeg.String(), nameSeg.Name)
	}
	insts, ok, err := getOrExpandNodeInstances(baseKey, ctx)
	if err != nil {
		return "", err
	}
	if ok {
		for _, inst := range insts {
			if inst.suffix == wantSuffix {
				return baseKey + wantSuffix, nil
			}
		}
		return "", fmt.Errorf("instance %q not found for %q", baseKey+wantSuffix, baseKey)
	}
	if _, hasImport := ctx.nodeInstances["import."+baseKey]; hasImport && wantSuffix == "" {
		return "import." + baseKey, nil
	}
	return "", fmt.Errorf("undefined resource or data reference %q", baseKey+wantSuffix)
}

// applyRemainingSegments 拿到 var、local、each.value、for 循环变量或子模块 output 的值 base 后，接着处理后面剩下的下标和属性。
// 比如算 var.subnets[0].cidr 时，前面只用 "subnets" 查出了列表 base，这里接着处理 [0] 和 .cidr。
func applyRemainingSegments(base *evalValue, headSeg addrSegment, tail []addrSegment) (*evalValue, error) {
	if !headSeg.HasIndex() && len(tail) == 0 {
		return base, nil
	}

	// base 是其他资源的引用（如 "tencentcloud_vpc.main.subnet_list"），阶段一还没真实数据，直接把 [0].cidr 拼到字符串后面
	if base.isPending {
		indexSuffix := strings.TrimPrefix(headSeg.String(), headSeg.Name)
		exprStr := base.exprStr + indexSuffix + formatAttrSuffix(tail)
		return &evalValue{isPending: true, exprStr: exprStr, deps: base.deps}, nil
	}

	// base 是已知的具体值（如 [{"cidr": "127.0.0.1/24"}]），直接按 [0] 和 .cidr 一层层把值取出来
	cur, err := stepCtyIndices(base.ctyVal, headSeg.Name, headSeg.Indices)
	if err != nil {
		return nil, err
	}
	for _, seg := range tail {
		cur, err = stepCtyAttrAndIndices(cur, seg)
		if err != nil {
			return nil, err
		}
	}
	return &evalValue{ctyVal: cur}, nil
}

// stepCtyAttrAndIndices 从 val 里先取字段 seg.Name，再取它后面的下标 seg.Indices。
func stepCtyAttrAndIndices(val cty.Value, seg addrSegment) (cty.Value, error) {
	// TraverseAttr 对应点号属性访问 .<字段名>
	next, diags := (hcl.TraverseAttr{Name: seg.Name}).TraversalStep(val)
	if diags.HasErrors() {
		return cty.NilVal, fmt.Errorf("access attribute %q: %s", seg.Name, diags.Error())
	}
	return stepCtyIndices(next, seg.Name, seg.Indices)
}

// stepCtyIndices 从 val 里依次按方括号下标（如 [0] 或 ["gz"]）取值。
func stepCtyIndices(val cty.Value, name string, indices []segmentIndex) (cty.Value, error) {
	cur := val
	for _, idx := range indices {
		key := cty.StringVal(idx.StrVal)
		if idx.IsInt {
			key = cty.NumberIntVal(int64(idx.IntVal))
		}
		// TraverseIndex 对应方括号下标访问 [0] 或 ["gz"]
		next, diags := (hcl.TraverseIndex{Key: key}).TraversalStep(cur)
		if diags.HasErrors() {
			return cty.NilVal, fmt.Errorf("access index on %q: %s", name, diags.Error())
		}
		cur = next
	}
	return cur, nil
}

// evalSplatExpr 把 tencentcloud_subnet.sub[*].id 这种通配写法展开成所有实例的列表，并把每个实例都加进依赖列表。
//
// 举例：
//
//	假设子模块 module.network 里的 tencentcloud_subnet.sub 配置了 count = 2，
//	引用 tencentcloud_subnet.sub[*].id 会展开成：
//	exprStr: "[module.network.tencentcloud_subnet.sub[0].id, module.network.tencentcloud_subnet.sub[1].id]"
//	deps:    ["module.network.tencentcloud_subnet.sub[0]", "module.network.tencentcloud_subnet.sub[1]"]
func evalSplatExpr(expr *hclsyntax.SplatExpr, ctx *moduleEvalCtx) (*evalValue, error) {
	// expr.Source 是 [*] 左边的部分，如 tencentcloud_subnet.sub[*].id 里的 tencentcloud_subnet.sub
	srcSegs, ok, err := tryParseRefChain(expr.Source, ctx)
	if err != nil {
		return nil, err
	}
	if !ok || len(srcSegs) < 2 {
		return nil, fmt.Errorf("invalid splat source expression")
	}
	// expr.Each 是 [*] 右边的部分，如 tencentcloud_subnet.sub[*].id 里的 .id
	eachSegs, ok, err := tryParseRefChain(expr.Each, ctx)
	if err != nil {
		return nil, err
	}
	if !ok {
		return nil, fmt.Errorf("unsupported splat each expression %T", expr.Each)
	}
	return evalMultiInstanceSlice(formatSegments(srcSegs), formatAttrSuffix(eachSegs), ctx)
}

// evalMultiInstanceSlice 把多实例节点（如 aws_instance.a 或 sub[*].id）展开成实例列表，
// 同时在 ctyVal 里放一个等长的 Tuple（元素填未知值 cty.DynamicVal），这样 length(aws_instance.a) 在阶段一就能直接算出实例个数。
func evalMultiInstanceSlice(baseKey, attrSuffix string, ctx *moduleEvalCtx) (*evalValue, error) {
	insts, exists, err := getOrExpandNodeInstances(baseKey, ctx)
	if err != nil {
		return nil, err
	}
	if !exists {
		return nil, fmt.Errorf("undefined multi-instance resource or data %q in splat expression", baseKey)
	}
	if len(insts) == 0 {
		return &evalValue{ctyVal: cty.EmptyTupleVal}, nil
	}
	elems := make([]cty.Value, len(insts))
	itemExprs := make([]string, len(insts))
	deps := make([]string, len(insts))
	for i, inst := range insts {
		fullBlockID := joinModulePrefix(ctx.modulePrefix, baseKey+inst.suffix)
		elems[i] = cty.DynamicVal
		deps[i] = fullBlockID
		itemExprs[i] = fullBlockID + attrSuffix
	}
	return &evalValue{
		isPending: true,
		ctyVal:    cty.TupleVal(elems),
		exprStr:   "[" + strings.Join(itemExprs, ", ") + "]",
		deps:      deps,
	}, nil
}

// evalMultiInstanceCollection 把多实例资源/数据源的裸引用（不带下标）转成阶段二可遍历或可下标访问的集合：
//   - count = 2        -> "[app[0], app[1]]"（ctyVal 为等长占位 Tuple）
//   - for_each = gz,sh -> "{\"gz\" = named[\"gz\"], \"sh\" = named[\"sh\"]}"（ctyVal 为占位 Object）
//   - 0 实例           -> for_each 返回空 Object，count 返回空 Tuple
func evalMultiInstanceCollection(baseKey string, ctx *moduleEvalCtx) (*evalValue, error) {
	insts, exists, err := getOrExpandNodeInstances(baseKey, ctx)
	if err != nil {
		return nil, err
	}
	if !exists {
		return nil, fmt.Errorf("undefined multi-instance resource or data %q", baseKey)
	}
	if len(insts) == 0 {
		blk := findRawNodeBlock(ctx.rawMod, baseKey)
		if blk != nil && blk.Body.Attributes["for_each"] != nil {
			return &evalValue{ctyVal: cty.EmptyObjectVal}, nil
		}
		return &evalValue{ctyVal: cty.EmptyTupleVal}, nil
	}
	if !insts[0].isForEach {
		return evalMultiInstanceSlice(baseKey, "", ctx)
	}
	ctyObj := make(map[string]cty.Value, len(insts))
	parts := make([]string, 0, len(insts))
	deps := make([]string, 0, len(insts))
	for _, inst := range insts {
		fullBlockID := joinModulePrefix(ctx.modulePrefix, baseKey+inst.suffix)
		ctyObj[inst.eachKey] = cty.DynamicVal
		parts = append(parts, fmt.Sprintf("%s = %s", quoteHCLString(inst.eachKey), fullBlockID))
		deps = append(deps, fullBlockID)
	}
	return &evalValue{
		isPending: true,
		ctyVal:    cty.ObjectVal(ctyObj),
		exprStr:   "{" + strings.Join(parts, ", ") + "}",
		deps:      deps,
	}, nil
}

// evalForExpr 计算 HCL for 表达式（支持 [for ...]、{for ... => ...}、if 过滤与 ... 分组）：
//  1. 先改写：把表达式里的 var/local 替换成具体值、引用的资源补全模块前缀并记入 deps，循环变量名保持不变；
//  2. 若改写后没有任何运行期资源依赖（且不在嵌套 for 内层），直接调 hcl/v2 原生求值器算出静态 cty.Value；
//  3. 否则把改写后的 for 表达式原样留到阶段二，由 EvalBlock 结合上游 state 原生求值。
//
// 举例：
//   - 纯静态：[for s in var.names : upper(s)] -> 改写为 [for s in ["a", "b"] : upper(s)] -> 阶段一直接算出 ["A", "B"]
//   - 含动态：[for inst in tencentcloud_instance.app : inst.instance_name]
//     -> "[for inst in [tencentcloud_instance.app[0], tencentcloud_instance.app[1]] : inst.instance_name]"
func evalForExpr(expr *hclsyntax.ForExpr, ctx *moduleEvalCtx) (*evalValue, error) {
	if err := validatePendingExprAST(expr); err != nil {
		return nil, err
	}
	rewritten, err := rewriteForExpr(expr, ctx)
	if err != nil {
		return nil, err
	}
	if len(rewritten.deps) > 0 || len(ctx.forVars) > 0 {
		return rewritten, nil
	}
	parsed, diags := hclsyntax.ParseExpression([]byte(rewritten.exprStr), "for_expr", hcl.Pos{Line: 1, Column: 1})
	if diags.HasErrors() {
		return nil, fmt.Errorf("parse rewritten for expression (%s): %s", rewritten.exprStr, diags.Error())
	}
	val, evalDiags := parsed.Value(&hcl.EvalContext{Functions: safeFunctions})
	if evalDiags.HasErrors() {
		return nil, fmt.Errorf("evaluate for expression: %s", evalDiags.Error())
	}
	return &evalValue{ctyVal: val}, nil
}

// rewriteForExpr 改写 for 表达式：把里面的 var/local 替换成具体值、引用的资源补全模块前缀并记入 deps，循环变量名保持不变。
// 比如在子模块 module.app 里（var.prefix = "disk"）：
//
//	输入：[for d in tencentcloud_instance.single.data_disks : "${var.prefix}-${d.id}"]
//	输出："[for d in module.app.tencentcloud_instance.single.data_disks : \"disk-${d.id}\"]"
//	deps：["module.app.tencentcloud_instance.single"]
func rewriteForExpr(expr *hclsyntax.ForExpr, ctx *moduleEvalCtx) (*evalValue, error) {
	collVal, err := evalExpr(expr.CollExpr, ctx)
	if err != nil {
		return nil, err
	}
	collStr, err := evalValToExprStr(collVal)
	if err != nil {
		return nil, err
	}
	deps := append([]string{}, collVal.deps...)

	var keyBind *evalValue
	if expr.KeyVar != "" {
		keyBind = &evalValue{isPending: true, exprStr: expr.KeyVar}
	}
	valBind := &evalValue{isPending: true, exprStr: expr.ValVar}
	iterCtx := ctx.withForVars(expr.KeyVar, keyBind, expr.ValVar, valBind)

	var keyStr string
	if expr.KeyExpr != nil {
		keyEv, err := evalExpr(expr.KeyExpr, iterCtx)
		if err != nil {
			return nil, err
		}
		keyStr, err = evalValToExprStr(keyEv)
		if err != nil {
			return nil, err
		}
		deps = append(deps, keyEv.deps...)
	}

	valEv, err := evalExpr(expr.ValExpr, iterCtx)
	if err != nil {
		return nil, err
	}
	valStr, err := evalValToExprStr(valEv)
	if err != nil {
		return nil, err
	}
	deps = append(deps, valEv.deps...)

	condClause := ""
	if expr.CondExpr != nil {
		condEv, err := evalExpr(expr.CondExpr, iterCtx)
		if err != nil {
			return nil, err
		}
		cStr, err := evalValToExprStr(condEv)
		if err != nil {
			return nil, err
		}
		condClause = " if " + cStr
		deps = append(deps, condEv.deps...)
	}

	header := fmt.Sprintf("for %s in %s", expr.ValVar, collStr)
	if expr.KeyVar != "" {
		header = fmt.Sprintf("for %s, %s in %s", expr.KeyVar, expr.ValVar, collStr)
	}
	if expr.KeyExpr == nil {
		return &evalValue{
			isPending: true,
			exprStr:   fmt.Sprintf("[%s : %s%s]", header, valStr, condClause),
			deps:      deps,
		}, nil
	}
	groupSuffix := ""
	if expr.Group {
		groupSuffix = "..."
	}
	return &evalValue{
		isPending: true,
		exprStr:   fmt.Sprintf("{%s : %s => %s%s%s}", header, keyStr, valStr, groupSuffix, condClause),
		deps:      deps,
	}, nil
}

// evalTemplateExpr 处理字符串插值模板，比如 "${var.env}-${tencentcloud_vpc.main.id}"。
// 如果模板里全是静态值，直接拼成最终字符串；如果包含动态引用，就把已知的静态部分先替换进去，生成 "\"prod-${tencentcloud_vpc.main.id}\""。
func evalTemplateExpr(expr *hclsyntax.TemplateExpr, ctx *moduleEvalCtx) (*evalValue, error) {
	parts := make([]*evalValue, 0, len(expr.Parts))
	anyPending := false
	for _, p := range expr.Parts {
		ev, err := evalExpr(p, ctx)
		if err != nil {
			return nil, err
		}
		if ev.isPending {
			anyPending = true
		}
		parts = append(parts, ev)
	}
	if !anyPending {
		var sb strings.Builder
		for _, p := range parts {
			strVal, err := convert.Convert(p.ctyVal, cty.String)
			if err != nil {
				return nil, err
			}
			if !isKnownNonNull(strVal) {
				return nil, fmt.Errorf("template interpolation value cannot be null or unknown")
			}
			sb.WriteString(strVal.AsString())
		}
		return &evalValue{ctyVal: cty.StringVal(sb.String())}, nil
	}

	var raw strings.Builder
	var deps []string
	for _, p := range parts {
		if p.isPending {
			raw.WriteString("${")
			raw.WriteString(p.exprStr)
			raw.WriteString("}")
			deps = append(deps, p.deps...)
			continue
		}
		strVal, err := convert.Convert(p.ctyVal, cty.String)
		if err != nil {
			return nil, err
		}
		if !isKnownNonNull(strVal) {
			return nil, fmt.Errorf("template interpolation value cannot be null or unknown")
		}
		raw.WriteString(escapeHCLTemplateLiteral(strVal.AsString()))
	}
	return &evalValue{isPending: true, exprStr: "\"" + raw.String() + "\"", deps: deps}, nil
}

// evalFunctionCallExpr 处理内置函数调用。
// 先检查函数名是否在黑名单或未注册；如果所有参数都是静态值就当场算出结果；
// 如果参数里有动态引用（比如 join("-", [var.env, tencentcloud_vpc.main.id])），
// 就把静态参数转成字面量，拼成 "join(\"-\", [\"prod\", tencentcloud_vpc.main.id])" 留到阶段二再算。
func evalFunctionCallExpr(expr *hclsyntax.FunctionCallExpr, ctx *moduleEvalCtx) (*evalValue, error) {
	if isForbiddenFunction(expr.Name) {
		return nil, fmt.Errorf("forbidden host/template function %q is not allowed", expr.Name)
	}
	fn, ok := safeFunctions[expr.Name]
	if !ok {
		return nil, fmt.Errorf("unknown or unsupported function %q", expr.Name)
	}
	if expr.Name == "try" {
		return evalTryCallExpr(expr, ctx)
	}
	if expr.Name == "can" {
		return evalCanCallExpr(expr, ctx)
	}
	evalArgs := make([]*evalValue, 0, len(expr.Args))
	anyPending := false
	for _, argExpr := range expr.Args {
		ev, err := evalExpr(argExpr, ctx)
		if err != nil {
			return nil, err
		}
		if ev.isPending {
			anyPending = true
		}
		evalArgs = append(evalArgs, ev)
	}
	if !anyPending {
		return callStaticFunction(expr, fn, evalArgs)
	}
	// 像 length(aws_instance.a) 这种参数带了外层占位 Tuple 的情况，先试算一次；
	// IsWhollyKnown 为 true 说明算出的结果（包括内部所有子元素）已经完全确定、不含未知的 DynamicVal，阶段一直接返回
	if res, err := callStaticFunction(expr, fn, evalArgs); err == nil && res.ctyVal.IsWhollyKnown() {
		return res, nil
	}
	argStrs := make([]string, 0, len(evalArgs))
	var deps []string
	for i, ev := range evalArgs {
		suffix := ""
		// 最后一个参数如果带了 ...（如 max(list...)），拼字符串时补回 "..."
		if expr.ExpandFinal && i == len(evalArgs)-1 {
			suffix = "..."
		}
		if ev.isPending {
			argStrs = append(argStrs, ev.exprStr+suffix)
			deps = append(deps, ev.deps...)
			continue
		}
		lit, err := ctyValueToHCLString(ev.ctyVal)
		if err != nil {
			return nil, err
		}
		argStrs = append(argStrs, lit+suffix)
	}
	return &evalValue{
		isPending: true,
		exprStr:   fmt.Sprintf("%s(%s)", expr.Name, strings.Join(argStrs, ", ")),
		deps:      deps,
	}, nil
}

// evalTryCallExpr 处理 try(expr1, expr2, ...) 调用：
// 按顺序逐个求值并忽略报错参数；遇到首个静态成功值时短路返回，
// 若前面出现待决的动态参数则保留这些候选参数（直到首个静态兜底值为止）拼成 try(...) 留给阶段二求值。
func evalTryCallExpr(expr *hclsyntax.FunctionCallExpr, ctx *moduleEvalCtx) (*evalValue, error) {
	if len(expr.Args) == 0 {
		return nil, fmt.Errorf("try requires at least one argument")
	}
	if expr.ExpandFinal {
		return nil, fmt.Errorf("try does not support argument expansion (...)")
	}
	var pendingArgs []string
	var deps []string
	var lastErr error
	for _, argExpr := range expr.Args {
		ev, err := evalExpr(argExpr, ctx)
		if err != nil {
			lastErr = err
			continue
		}
		if !ev.isPending {
			if len(pendingArgs) == 0 {
				return ev, nil
			}
			lit, err := ctyValueToHCLString(ev.ctyVal)
			if err != nil {
				return nil, err
			}
			pendingArgs = append(pendingArgs, lit)
			break
		}
		pendingArgs = append(pendingArgs, ev.exprStr)
		deps = append(deps, ev.deps...)
	}
	if len(pendingArgs) == 0 {
		return nil, fmt.Errorf("no expression succeeded in try(): %w", lastErr)
	}
	return &evalValue{
		isPending: true,
		exprStr:   fmt.Sprintf("try(%s)", strings.Join(pendingArgs, ", ")),
		deps:      deps,
	}, nil
}

// evalCanCallExpr 处理 can(expr) 调用：
// 参数报错时返回静态 false，静态求值成功时返回静态 true，包含动态引用时保留为 can(...) 留给阶段二判断。
func evalCanCallExpr(expr *hclsyntax.FunctionCallExpr, ctx *moduleEvalCtx) (*evalValue, error) {
	if len(expr.Args) != 1 || expr.ExpandFinal {
		return nil, fmt.Errorf("can requires exactly one argument")
	}
	ev, err := evalExpr(expr.Args[0], ctx)
	if err != nil {
		return &evalValue{ctyVal: cty.False}, nil
	}
	if !ev.isPending {
		return &evalValue{ctyVal: cty.True}, nil
	}
	return &evalValue{
		isPending: true,
		exprStr:   fmt.Sprintf("can(%s)", ev.exprStr),
		deps:      ev.deps,
	}, nil
}

// callStaticFunction 在所有参数都是静态值时，处理可变参数展开（...）和类型转换并直接调用函数。
func callStaticFunction(expr *hclsyntax.FunctionCallExpr, fn function.Function, evalArgs []*evalValue) (
	*evalValue, error) {

	var rawArgs []cty.Value
	for i, ev := range evalArgs {
		if ev.ctyVal == cty.NilVal {
			return nil, fmt.Errorf("argument %d has no static cty value", i)
		}
		if expr.ExpandFinal && i == len(evalArgs)-1 {
			if !isKnownNonNull(ev.ctyVal) ||
				(!ev.ctyVal.Type().IsTupleType() && !ev.ctyVal.Type().IsListType() && !ev.ctyVal.Type().IsSetType()) {
				return nil, fmt.Errorf("expanded argument %d must be a known non-null list, tuple, or set", i)
			}
			it := ev.ctyVal.ElementIterator()
			for it.Next() {
				_, elem := it.Element()
				rawArgs = append(rawArgs, elem)
			}
			continue
		}
		rawArgs = append(rawArgs, ev.ctyVal)
	}
	params := fn.Params()
	varParam := fn.VarParam()
	ctyArgs := make([]cty.Value, len(rawArgs))
	for i, arg := range rawArgs {
		ctyArgs[i] = arg
		var targetType cty.Type
		if i < len(params) {
			targetType = params[i].Type
		}
		if i >= len(params) && varParam != nil {
			targetType = varParam.Type
		}
		if targetType != cty.NilType && targetType != cty.DynamicPseudoType && !arg.IsNull() {
			if convArg, err := convert.Convert(arg, targetType); err == nil {
				ctyArgs[i] = convArg
			}
		}
	}
	res, err := fn.Call(ctyArgs)
	if err != nil {
		return nil, fmt.Errorf("function %q evaluation failed: %w", expr.Name, err)
	}
	return &evalValue{ctyVal: res}, nil
}

// evalTupleConsExpr 处理列表构造表达式 [elem1, elem2, ...]。
// 比如 [var.env, tencentcloud_subnet.app.id] 会改写成 "[\"prod\", tencentcloud_subnet.app.id]"。
func evalTupleConsExpr(expr *hclsyntax.TupleConsExpr, ctx *moduleEvalCtx) (*evalValue, error) {
	items := make([]*evalValue, 0, len(expr.Exprs))
	anyPending := false
	for _, sub := range expr.Exprs {
		ev, err := evalExpr(sub, ctx)
		if err != nil {
			return nil, err
		}
		if ev.isPending {
			anyPending = true
		}
		items = append(items, ev)
	}
	if !anyPending {
		vals := make([]cty.Value, len(items))
		for i, it := range items {
			vals[i] = it.ctyVal
		}
		return &evalValue{ctyVal: cty.TupleVal(vals)}, nil
	}
	parts := make([]string, 0, len(items))
	var deps []string
	for _, it := range items {
		if it.isPending {
			parts = append(parts, it.exprStr)
			deps = append(deps, it.deps...)
			continue
		}
		lit, err := ctyValueToHCLString(it.ctyVal)
		if err != nil {
			return nil, err
		}
		parts = append(parts, lit)
	}
	return &evalValue{isPending: true, exprStr: "[" + strings.Join(parts, ", ") + "]", deps: deps}, nil
}

// evalObjectConsExpr 处理对象构造表达式 { k1 = v1, k2 = v2 }。
func evalObjectConsExpr(expr *hclsyntax.ObjectConsExpr, ctx *moduleEvalCtx) (*evalValue, error) {
	valMap := make(map[string]*evalValue, len(expr.Items))
	anyPending := false
	for _, item := range expr.Items {
		keyStr, err := evalObjectItemKey(item.KeyExpr, ctx)
		if err != nil {
			return nil, err
		}
		ev, err := evalExpr(item.ValueExpr, ctx)
		if err != nil {
			return nil, err
		}
		if ev.isPending {
			anyPending = true
		}
		valMap[keyStr] = ev
	}
	if !anyPending {
		ctyMap := make(map[string]cty.Value, len(valMap))
		for k, v := range valMap {
			ctyMap[k] = v.ctyVal
		}
		return &evalValue{ctyVal: cty.ObjectVal(ctyMap)}, nil
	}
	keys := maps.Keys(valMap)
	sort.Strings(keys)
	parts := make([]string, 0, len(keys))
	var deps []string
	for _, k := range keys {
		ev := valMap[k]
		if ev.isPending {
			parts = append(parts, fmt.Sprintf("%s = %s", quoteHCLString(k), ev.exprStr))
			deps = append(deps, ev.deps...)
			continue
		}
		lit, err := ctyValueToHCLString(ev.ctyVal)
		if err != nil {
			return nil, err
		}
		parts = append(parts, fmt.Sprintf("%s = %s", quoteHCLString(k), lit))
	}
	return &evalValue{isPending: true, exprStr: "{" + strings.Join(parts, ", ") + "}", deps: deps}, nil
}

// evalObjectItemKey 解析对象字面量里的 key（支持裸标识符 { env = "prod" } 和括号动态 key { (var.k) = "prod" }）。
func evalObjectItemKey(keyExpr hclsyntax.Expression, ctx *moduleEvalCtx) (string, error) {
	// ObjectConsKeyExpr 是花括号对象 { k = v } 左边 key 的外层包装节点
	if okExpr, ok := keyExpr.(*hclsyntax.ObjectConsKeyExpr); ok {
		// key 没套圆括号时（如 { env = "prod" }），ForceNonLiteral 为 false，
		// 里面的 ScopeTraversalExpr 就是裸写的标识符 env，直接取 "env" 当 key；
		// 套了圆括号（如 { (var.k) = "prod" }）再往下算变量的值
		if !okExpr.ForceNonLiteral {
			if st, isTrav := okExpr.Wrapped.(*hclsyntax.ScopeTraversalExpr); isTrav && len(st.Traversal) == 1 {
				return st.Traversal.RootName(), nil
			}
		}
		keyExpr = okExpr.Wrapped
	}
	kv, err := evalExpr(keyExpr, ctx)
	if err != nil || kv.isPending || !isKnownNonNull(kv.ctyVal) || kv.ctyVal.Type() != cty.String {
		return "", fmt.Errorf("object key must evaluate to a static string")
	}
	return kv.ctyVal.AsString(), nil
}

// evalBinaryOpExpr 处理二元运算表达式（如加减乘除、比较、逻辑与或），比如 count.index + 1。
func evalBinaryOpExpr(expr *hclsyntax.BinaryOpExpr, ctx *moduleEvalCtx) (*evalValue, error) {
	lhs, err := evalExpr(expr.LHS, ctx)
	if err != nil {
		return nil, err
	}
	rhs, err := evalExpr(expr.RHS, ctx)
	if err != nil {
		return nil, err
	}
	if !lhs.isPending && !rhs.isPending {
		res, err := expr.Op.Impl.Call([]cty.Value{lhs.ctyVal, rhs.ctyVal})
		if err != nil {
			return nil, err
		}
		return &evalValue{ctyVal: res}, nil
	}
	lStr, err := evalValToExprStr(lhs)
	if err != nil {
		return nil, err
	}
	rStr, err := evalValToExprStr(rhs)
	if err != nil {
		return nil, err
	}
	opSym := binaryOpSymbol(expr.Op)
	deps := append(append([]string{}, lhs.deps...), rhs.deps...)
	return &evalValue{isPending: true, exprStr: fmt.Sprintf("(%s %s %s)", lStr, opSym, rStr), deps: deps}, nil
}

// evalUnaryOpExpr 处理一元运算表达式（如取负 -x 或取反 !flag）。
func evalUnaryOpExpr(expr *hclsyntax.UnaryOpExpr, ctx *moduleEvalCtx) (*evalValue, error) {
	val, err := evalExpr(expr.Val, ctx)
	if err != nil {
		return nil, err
	}
	if !val.isPending {
		res, err := expr.Op.Impl.Call([]cty.Value{val.ctyVal})
		if err != nil {
			return nil, err
		}
		return &evalValue{ctyVal: res}, nil
	}
	// HCL 的一元运算符只有取负（-）和取反（!）两种，把符号拼回表达式前面留给阶段二计算
	sym := "-"
	if expr.Op == hclsyntax.OpLogicalNot {
		sym = "!"
	}
	return &evalValue{isPending: true, exprStr: fmt.Sprintf("(%s%s)", sym, val.exprStr), deps: val.deps}, nil
}

// evalConditionalExpr 处理三元表达式 cond ? trueExpr : falseExpr。
// 如果 cond 在阶段一就能算出 true/false，只计算命中的那个分支（没命中的分支不会产生多余依赖）；
// 如果 cond 本身依赖其他资源属性，就把三个分支都改写并合并依赖。
func evalConditionalExpr(expr *hclsyntax.ConditionalExpr, ctx *moduleEvalCtx) (*evalValue, error) {
	cond, err := evalExpr(expr.Condition, ctx)
	if err != nil {
		return nil, err
	}
	if !cond.isPending {
		if !isKnownNonNull(cond.ctyVal) || cond.ctyVal.Type() != cty.Bool {
			return nil, fmt.Errorf("condition must evaluate to a known non-null boolean")
		}
		if cond.ctyVal.True() {
			return evalExpr(expr.TrueResult, ctx)
		}
		return evalExpr(expr.FalseResult, ctx)
	}
	tVal, err := evalExpr(expr.TrueResult, ctx)
	if err != nil {
		return nil, err
	}
	fVal, err := evalExpr(expr.FalseResult, ctx)
	if err != nil {
		return nil, err
	}
	cStr, err := evalValToExprStr(cond)
	if err != nil {
		return nil, err
	}
	tStr, err := evalValToExprStr(tVal)
	if err != nil {
		return nil, err
	}
	fStr, err := evalValToExprStr(fVal)
	if err != nil {
		return nil, err
	}
	var deps []string
	deps = append(deps, cond.deps...)
	deps = append(deps, tVal.deps...)
	deps = append(deps, fVal.deps...)
	return &evalValue{isPending: true, exprStr: fmt.Sprintf("(%s ? %s : %s)", cStr, tStr, fStr), deps: deps}, nil
}

// evalGeneralIndexExpr 处理非引用链形式的下标访问，比如 ["a", "b"][0]。
func evalGeneralIndexExpr(expr *hclsyntax.IndexExpr, ctx *moduleEvalCtx) (*evalValue, error) {
	coll, err := evalExpr(expr.Collection, ctx)
	if err != nil {
		return nil, err
	}
	key, err := evalExpr(expr.Key, ctx)
	if err != nil {
		return nil, err
	}
	if !coll.isPending && !key.isPending {
		if !isKnownNonNull(coll.ctyVal) || !isKnownNonNull(key.ctyVal) {
			return nil, fmt.Errorf("index collection and key cannot be null or unknown")
		}
		next, diags := (hcl.TraverseIndex{Key: key.ctyVal}).TraversalStep(coll.ctyVal)
		if diags.HasErrors() {
			return nil, fmt.Errorf("index expression failed: %s", diags.Error())
		}
		return &evalValue{ctyVal: next}, nil
	}
	cStr, err := evalValToExprStr(coll)
	if err != nil {
		return nil, err
	}
	kStr, err := evalValToExprStr(key)
	if err != nil {
		return nil, err
	}
	deps := append(append([]string{}, coll.deps...), key.deps...)
	return &evalValue{isPending: true, exprStr: fmt.Sprintf("%s[%s]", cStr, kStr), deps: deps}, nil
}

// evalRelativeTraversalExpr 计算任意表达式后面的点号或字面量下标访问，
// 比如 [for it in var.items : it][2].name 或 var.zone_map[d.zone].name。
func evalRelativeTraversalExpr(expr *hclsyntax.RelativeTraversalExpr, ctx *moduleEvalCtx) (*evalValue, error) {
	src, err := evalExpr(expr.Source, ctx)
	if err != nil {
		return nil, err
	}
	headSeg := addrSegment{}
	idx := 0
	for idx < len(expr.Traversal) {
		step, ok := expr.Traversal[idx].(hcl.TraverseIndex)
		if !ok {
			break
		}
		headSeg, err = attachCtyIndexToSegment(headSeg, step.Key)
		if err != nil {
			return nil, err
		}
		idx++
	}
	relSegs, err := traversalToSegments(expr.Traversal[idx:])
	if err != nil {
		return nil, err
	}
	return applyRemainingSegments(src, headSeg, relSegs)
}

// evalValToExprStr 把 evalValue 转成 HCL 表达式字符串（动态引用直接取 exprStr，静态值转成字面量）。
func evalValToExprStr(ev *evalValue) (string, error) {
	if ev.isPending {
		return ev.exprStr, nil
	}
	return ctyValueToHCLString(ev.ctyVal)
}

// binaryOpSymbol 返回二元操作符对应的运算符字符串。
func binaryOpSymbol(op *hclsyntax.Operation) string {
	switch op {
	case hclsyntax.OpAdd:
		return "+"
	case hclsyntax.OpSubtract:
		return "-"
	case hclsyntax.OpMultiply:
		return "*"
	case hclsyntax.OpDivide:
		return "/"
	case hclsyntax.OpModulo:
		return "%"
	case hclsyntax.OpEqual:
		return "=="
	case hclsyntax.OpNotEqual:
		return "!="
	case hclsyntax.OpGreaterThan:
		return ">"
	case hclsyntax.OpGreaterThanOrEqual:
		return ">="
	case hclsyntax.OpLessThan:
		return "<"
	case hclsyntax.OpLessThanOrEqual:
		return "<="
	case hclsyntax.OpLogicalAnd:
		return "&&"
	default:
		return "||"
	}
}
