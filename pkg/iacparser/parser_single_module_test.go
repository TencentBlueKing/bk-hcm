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
	"encoding/json"
	"math"
	"testing"

	"hcm/pkg/criteria/enumor"
	cvt "hcm/pkg/tools/converter"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/zclconf/go-cty/cty"
)

// buildSingleModule8BlockTypesReq 构造包含 variable、locals、provider、import、data、resource、output 的单模块测试请求。
func buildSingleModule8BlockTypesReq() *ParseReq {
	varsTF := `
variable "subnet_cidr" { type = string }
variable "zone" {
  type    = string
  default = "ap-guangzhou-3"
}
locals { subnet_name = upper("app-subnet") }
`
	mainTF := `
provider "tencentcloud" { plugin_instance_id = "00000009" }
provider "bkcmdb"       { plugin_instance_id = "00000002" }
import {
  to = tencentcloud_vpc.existing
  id = "vpc-existing-001"
}
data "bkcmdb_biz" "target" { bk_biz_name = "hcm" }
resource "tencentcloud_subnet" "app" {
  vpc_id            = tencentcloud_vpc.existing.id
  name              = local.subnet_name
  cidr_block        = var.subnet_cidr
  availability_zone = var.zone
}
output "out_subnet_id" { value = tencentcloud_subnet.app.id }
`
	return &ParseReq{
		Vars: map[string]any{"subnet_cidr": "127.0.0.1/24"},
		Modules: map[string]map[string][]byte{
			".": {"variables.tf": []byte(varsTF), "main.tf": []byte(mainTF)},
		},
	}
}

// TestParser_Parse_SingleModuleBlocks 测试单模块下各类顶层块的解析，以及同时定义 import 和同名 resource 时自动建立依赖。
func TestParser_Parse_SingleModuleBlocks(t *testing.T) {
	importAndResourceTF := `
provider "tencentcloud" { plugin_instance_id = "00000001" }
import {
  to = tencentcloud_vpc.legacy
  id = "vpc-legacy-001"
}
resource "tencentcloud_vpc" "legacy" { name = "corp-vpc" }
`
	testCases := []struct {
		name      string
		req       *ParseReq
		wantCount int
		checkFn   func(t *testing.T, res *ParseResult)
	}{
		{
			name:      "single module with variable, locals, provider, output, import, data, and resource",
			req:       buildSingleModule8BlockTypesReq(),
			wantCount: 3,
			checkFn:   assertSingleModuleThreeBlocks,
		},
		{
			name: "import and resource both defined for same target automatically links dependency",
			req: &ParseReq{
				Modules: map[string]map[string][]byte{".": {"main.tf": []byte(importAndResourceTF)}},
			},
			wantCount: 2,
			checkFn: func(t *testing.T, res *ParseResult) {
				// 同时定义了 import 和同名 resource 时，import 排在前面，且 resource 自动依赖该 import
				assert.Equal(t, "import.tencentcloud_vpc.legacy", res.Blocks[0].BlockID)
				assert.Equal(t, "tencentcloud_vpc.legacy", res.Blocks[1].BlockID)
				assert.Equal(t, []string{"import.tencentcloud_vpc.legacy"}, res.Blocks[1].DependsOn)
				assert.Nil(t, res.Blocks[1].Lifecycle)
				assert.Nil(t, res.Blocks[1].PendingExprs)
			},
		},
	}

	parser := NewParser()
	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			res, err := parser.Parse(tc.req)
			assert.NoError(t, err)
			assert.NotNil(t, res)
			assert.Len(t, res.Blocks, tc.wantCount)
			tc.checkFn(t, res)
		})
	}
}

// assertSingleModuleThreeBlocks 检查单模块解析出的 import、data 和 resource 三个节点。
func assertSingleModuleThreeBlocks(t *testing.T, res *ParseResult) {
	// 检查 import 节点的字段和 import_id 配置
	assert.Equal(t, "import.tencentcloud_vpc.existing", res.Blocks[0].BlockID)
	assert.Equal(t, enumor.BlockKindImport, res.Blocks[0].Kind)
	assert.NoError(t, res.Blocks[0].Kind.Validate())
	assert.Error(t, enumor.BlockKind("invalid").Validate())
	assert.Equal(t, "tencentcloud", res.Blocks[0].Plugin)
	assert.Equal(t, "00000009", res.Blocks[0].PluginInstanceID)
	assert.Equal(t, "tencentcloud_vpc", res.Blocks[0].TypeName)
	assert.Equal(t, []string{}, res.Blocks[0].DependsOn)
	assert.Equal(t, map[string]any{"import_id": "vpc-existing-001"}, res.Blocks[0].Config)

	// 检查 data 节点的 provider 绑定和查询参数
	assert.Equal(t, "data.bkcmdb_biz.target", res.Blocks[1].BlockID)
	assert.Equal(t, enumor.BlockKindData, res.Blocks[1].Kind)
	assert.Equal(t, "bkcmdb", res.Blocks[1].Plugin)
	assert.Equal(t, "00000002", res.Blocks[1].PluginInstanceID)
	assert.Equal(t, map[string]any{"bk_biz_name": "hcm"}, res.Blocks[1].Config)

	// 模块里只写了 import 没写同名 resource 时，引用 tencentcloud_vpc.existing.id 会自动指向 import 节点
	assert.Equal(t, "tencentcloud_subnet.app", res.Blocks[2].BlockID)
	assert.Equal(t, enumor.BlockKindResource, res.Blocks[2].Kind)
	assert.Equal(t, []string{"import.tencentcloud_vpc.existing"}, res.Blocks[2].DependsOn)
	assert.Equal(t, map[string]any{
		"name":              "APP-SUBNET",
		"cidr_block":        "127.0.0.1/24",
		"availability_zone": "ap-guangzhou-3",
	}, res.Blocks[2].Config)
	assert.Equal(t, map[string]string{
		"vpc_id": "import.tencentcloud_vpc.existing.id",
	}, res.Blocks[2].PendingExprs)
}

// TestParser_Parse_AttrDecompositionAndLifecycle 测试静态属性与运行时引用的拆分、"${var.env}-..." 混合插值处理，以及 lifecycle 提取。
func TestParser_Parse_AttrDecompositionAndLifecycle(t *testing.T) {
	decompTF := `
variable "env" { type = string }
provider "tencentcloud" { plugin_instance_id = "00000009" }
provider "bkcmdb"       { plugin_instance_id = "00000002" }
data "bkcmdb_biz" "target" { bk_biz_name = "hcm" }
resource "tencentcloud_subnet" "app" { name = "sub" }
resource "tencentcloud_instance" "web" { image_id = "img-01" }
resource "bkcmdb_host" "web" {
  operator        = "user"
  host_tag        = "${var.env}-${tencentcloud_instance.web.id}"
  bk_host_innerip = tencentcloud_instance.web.private_ip
  bk_biz_id       = data.bkcmdb_biz.target.bk_biz_id
  tags {
    key   = "subnet_id"
    value = tencentcloud_subnet.app.id
  }
  lifecycle {
    create_before_destroy = true
    prevent_destroy       = true
    ignore_changes        = [operator, tags[0].value]
    replace_triggered_by  = [tencentcloud_instance.web.image_id]
    recompute             = ["bk_module_id"]
  }
}
`
	parser := NewParser()
	res, err := parser.Parse(&ParseReq{
		Vars:    map[string]any{"env": "prod"},
		Modules: map[string]map[string][]byte{".": {"main.tf": []byte(decompTF)}},
	})
	assert.NoError(t, err)
	assertDecomposedHostBlock(t, res)
}

// TestParser_Parse_BuiltinFunctionsAndOperators 测试内置函数、算术/逻辑/三元运算符，以及内联 map/slice 里的运行时引用拆分。
func TestParser_Parse_BuiltinFunctionsAndOperators(t *testing.T) {
	fnTF := `
provider "tencentcloud" { plugin_instance_id = "00000001" }
locals {
  az_map = {
    "gz" = ["ap-guangzhou-3", "ap-guangzhou-4"]
  }
  tag_key = "env"
}
resource "tencentcloud_vpc" "base" { name = "vpc" }
resource "tencentcloud_subnet" "sub" {
  name       = join("-", [lower("PROD"), tostring(10), lookup({a = "x"}, "a", "y")])
  az         = local.az_map["gz"][1]
  matrix_ref = tencentcloud_vpc.base.matrix[0][1]
  splat_dyn  = tencentcloud_vpc.base[*].tags[local.tag_key].value
  tags_set   = tolist(toset(["b", "a", "a"]))
  mapped     = tomap({k = tobool("true")})
  num_val    = tonumber("42") + (10 - 2) * 1
  neg_val    = -5
  not_val    = !false
  cond_val   = true ? "yes" : "no"
  cond_pend  = (tencentcloud_vpc.base.enable ? tencentcloud_vpc.base.id : "none")
  bin_pend   = tencentcloud_vpc.base.count + 1
  un_pend    = !tencentcloud_vpc.base.disabled
  inline_obj = { static_k = "v", dyn_k = tencentcloud_vpc.base.id }
  inline_arr = [{ k = "s", v = tencentcloud_vpc.base.id }]
  try_val    = try("ok")
  can_val    = can("ok")
  idx_val    = index(["x", "y"], "y")
  b64_val    = base64decode(base64encode("hello"))
  hash_len   = length(md5("a")) + length(sha1("a")) + length(sha256("a")) + length(urlencode("a b"))
  depends_on = [tencentcloud_vpc.base]
  lifecycle { ignore_changes = all }
}
`
	res, err := NewParser().Parse(&ParseReq{
		Modules: map[string]map[string][]byte{".": {"main.tf": []byte(fnTF)}},
	})
	assert.NoError(t, err)
	sub := res.Blocks[1]
	// 静态表达式和内置函数在 Parse 阶段直接算出结果放入 Config
	assert.Equal(t, "prod-10-x", sub.Config["name"])
	assert.Equal(t, "ap-guangzhou-4", sub.Config["az"])
	assert.Equal(t, "tencentcloud_vpc.base.matrix[0][1]", sub.PendingExprs["matrix_ref"])
	assert.Equal(t, "[tencentcloud_vpc.base.tags[\"env\"].value]", sub.PendingExprs["splat_dyn"])
	assert.Equal(t, []any{"a", "b"}, sub.Config["tags_set"])
	assert.Equal(t, map[string]any{"k": true}, sub.Config["mapped"])
	assert.Equal(t, int64(50), sub.Config["num_val"])
	assert.Equal(t, int64(-5), sub.Config["neg_val"])
	assert.Equal(t, true, sub.Config["not_val"])
	assert.Equal(t, "yes", sub.Config["cond_val"])
	assert.Equal(t, "hello", sub.Config["b64_val"])
	// 内联 map 和 slice 里的动态字段在 Config 中填 nil 占位，表达式以 ["key"] / [0] 路径放到 PendingExprs
	assert.Equal(t, map[string]any{"static_k": "v", "dyn_k": nil}, sub.Config["inline_obj"])
	assert.Equal(t, "tencentcloud_vpc.base.id", sub.PendingExprs[`inline_obj["dyn_k"]`])
	assert.Equal(t, "tencentcloud_vpc.base.id", sub.PendingExprs[`inline_arr[0]["v"]`])
	assert.Equal(t, []string{"tencentcloud_vpc.base"}, sub.DependsOn)
	assert.Equal(t, []string{"all"}, sub.Lifecycle.IgnoreChanges)
}

// buildMapPathsParseReq 构造含 '.'/纯数字/转义字符 Map key、嵌套 Map 对象及 lifecycle map 路径的测试请求。
func buildMapPathsParseReq() *ParseReq {
	tf := `
provider "tencentcloud" { plugin_instance_id = "00000001" }
resource "tencentcloud_vpc" "main" { name = "vpc" }
resource "tencentcloud_instance" "web" {
  tags = {
    "app.k8s.io/name" = tencentcloud_vpc.main.id
    "8080"            = tencentcloud_vpc.main.id
    "a\"b\\c"         = tencentcloud_vpc.main.id
    "static"          = "ok"
  }
  labels_map = {
    "app.k8s.io/instance" = {
      env   = "prod"
      value = tencentcloud_vpc.main.id
    }
    "中文.标签" = {
      value = tencentcloud_vpc.main.id
    }
  }
  lifecycle {
    ignore_changes = [
      tags["app.k8s.io/name"],
      labels_map["app.k8s.io/instance"].tag_id,
      labels_map["中文.标签"].tag_id,
      data_disks[0].kms_key_id,
      "labels_map[\"raw.key\"].tag_id",
    ]
    recompute = [
      "bk_module_id",
      "data_disks[0].kms_key_id",
      "labels_map[\"app.k8s.io/instance\"].tag_id",
      "labels_map.tag_id",
    ]
  }
}
`
	return &ParseReq{
		Modules: map[string]map[string][]byte{".": {"main.tf": []byte(tf)}},
	}
}

// TestParser_Parse_MapPathsAndLifecycle 测试含 '.'/纯数字/转义字符的 Map key 拆解、嵌套 Map 对象以及 lifecycle map 路径透传/规范化。
func TestParser_Parse_MapPathsAndLifecycle(t *testing.T) {
	parser := NewParser()
	res, err := parser.Parse(buildMapPathsParseReq())
	assert.NoError(t, err)
	assert.Len(t, res.Blocks, 2)

	web := res.Blocks[1]
	assert.Equal(t, map[string]any{
		"tags": map[string]any{
			"app.k8s.io/name": nil, "8080": nil, `a"b\c`: nil, "static": "ok",
		},
		"labels_map": map[string]any{
			"app.k8s.io/instance": map[string]any{"env": "prod", "value": nil},
			"中文.标签":               map[string]any{"value": nil},
		},
	}, web.Config)
	assert.Equal(t, map[string]string{
		`tags["app.k8s.io/name"]`:                    "tencentcloud_vpc.main.id",
		`tags["8080"]`:                               "tencentcloud_vpc.main.id",
		`tags["a\"b\\c"]`:                            "tencentcloud_vpc.main.id",
		`labels_map["app.k8s.io/instance"]["value"]`: "tencentcloud_vpc.main.id",
		`labels_map["中文.标签"]["value"]`:               "tencentcloud_vpc.main.id",
	}, web.PendingExprs)
	assert.Equal(t, []string{
		`tags["app.k8s.io/name"]`,
		`labels_map["app.k8s.io/instance"].tag_id`,
		`labels_map["中文.标签"].tag_id`,
		`data_disks[0].kms_key_id`,
		`labels_map["raw.key"].tag_id`,
	}, web.Lifecycle.IgnoreChanges)
	assert.Equal(t, []string{
		"bk_module_id",
		"data_disks[0].kms_key_id",
		`labels_map["app.k8s.io/instance"].tag_id`,
		"labels_map.tag_id",
	}, web.Lifecycle.Recompute)

	// 端到端串联阶段二 EvalBlock，确认含 '.'、纯数字、转义字符与中文的 Map key 均可准确回填
	evaluated, err := parser.EvalBlock(&EvalReq{
		Config:           web.Config,
		PendingExprs:     web.PendingExprs,
		DependencyStates: map[string]map[string]any{"tencentcloud_vpc.main": {"id": "vpc-123"}},
	})
	assert.NoError(t, err)
	assert.Equal(t, map[string]any{
		"tags": map[string]any{
			"app.k8s.io/name": "vpc-123", "8080": "vpc-123", `a"b\c`: "vpc-123", "static": "ok",
		},
		"labels_map": map[string]any{
			"app.k8s.io/instance": map[string]any{"env": "prod", "value": "vpc-123"},
			"中文.标签":               map[string]any{"value": "vpc-123"},
		},
	}, evaluated)
}

// assertDecomposedHostBlock 检查 bkcmdb_host.web 节点的 Config、PendingExprs、DependsOn 和 Lifecycle。
func assertDecomposedHostBlock(t *testing.T, res *ParseResult) {
	var host *Block
	for _, b := range res.Blocks {
		if b.BlockID == "bkcmdb_host.web" {
			host = b
		}
	}
	assert.NotNil(t, host)
	// lifecycle 单独提取到 Block.Lifecycle，不放进 Config
	_, hasLifecycleInConfig := host.Config["lifecycle"]
	assert.False(t, hasLifecycleInConfig)
	// 嵌套块里的动态字段在 Config 中留 nil 占位
	assert.Equal(t, map[string]any{
		"operator": "user",
		"tags": []any{
			map[string]any{"key": "subnet_id", "value": nil},
		},
	}, host.Config)
	// "${var.env}-${tencentcloud_instance.web.id}" 里的 var.env 在阶段一直接替换成 "prod"
	assert.Equal(t, map[string]string{
		"bk_biz_id":       "data.bkcmdb_biz.target.bk_biz_id",
		"bk_host_innerip": "tencentcloud_instance.web.private_ip",
		"host_tag":        `"prod-${tencentcloud_instance.web.id}"`,
		"tags[0].value":   "tencentcloud_subnet.app.id",
	}, host.PendingExprs)
	assert.Equal(t, []string{
		"data.bkcmdb_biz.target",
		"tencentcloud_instance.web",
		"tencentcloud_subnet.app",
	}, host.DependsOn)
	assert.Equal(t, &Lifecycle{
		CreateBeforeDestroy: true,
		PreventDestroy:      true,
		IgnoreChanges:       []string{"operator", "tags[0].value"},
		ReplaceTriggeredBy:  []string{"tencentcloud_instance.web.image_id"},
		Recompute:           []string{"bk_module_id"},
	}, host.Lifecycle)
}

// TestParser_Parse_ValidationErrors 测试空请求、HCL 语法错误、缺少必填 variable、非法资源类型名和未配置 provider 等报错场景。
func TestParser_Parse_ValidationErrors(t *testing.T) {
	testCases := []struct {
		name        string
		req         *ParseReq
		errContains string
	}{
		{name: "nil ParseReq rejected", req: nil, errContains: "nil"},
		{name: "empty Modules rejected", req: &ParseReq{Modules: map[string]map[string][]byte{}}, errContains: "empty"},
		{
			name:        "missing root module rejected",
			req:         &ParseReq{Modules: map[string]map[string][]byte{"./sub": {"main.tf": []byte("")}}},
			errContains: "root module",
		},
		{
			name: "unclosed brace syntax error",
			req: &ParseReq{Modules: map[string]map[string][]byte{
				".": {"main.tf": []byte(`resource "tencentcloud_vpc" "main" { name = "x"`)},
			}},
			errContains: "syntax error",
		},
		{
			name: "missing required variable subnet_cidr",
			req: &ParseReq{Modules: map[string]map[string][]byte{
				".": {"main.tf": []byte(`variable "subnet_cidr" { type = string }`)},
			}},
			errContains: "subnet_cidr",
		},
		{
			name: "invalid resource type_name without underscore",
			req: &ParseReq{Modules: map[string]map[string][]byte{
				".": {"main.tf": []byte(`resource "invalidtype" "main" {}`)},
			}},
			errContains: "underscore",
		},
		{
			name: "unbound provider for resource plugin",
			req: &ParseReq{Modules: map[string]map[string][]byte{
				".": {"main.tf": []byte(`resource "aws_instance" "web" { name = "a" }`)},
			}},
			errContains: "provider",
		},
	}

	parser := NewParser()
	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			res, err := parser.Parse(tc.req)
			assert.Error(t, err)
			assert.Nil(t, res)
			assert.Contains(t, err.Error(), tc.errContains)
		})
	}
}

// TestParser_Parse_ReferenceErrors 测试引用不存在的 resource/local、非法 lifecycle 字段、locals 循环依赖和无效 depends_on 的报错。
func TestParser_Parse_ReferenceErrors(t *testing.T) {
	testCases := []struct {
		name        string
		tf          string
		errContains string
	}{
		{
			name:        "undefined resource reference",
			tf:          "provider \"tencentcloud\" { plugin_instance_id = \"001\" }\nresource \"tencentcloud_subnet\" \"app\" { vpc_id = tencentcloud_vpc.not_exist.id }",
			errContains: "tencentcloud_vpc.not_exist",
		},
		{
			name:        "undefined local reference",
			tf:          "provider \"tencentcloud\" { plugin_instance_id = \"001\" }\nresource \"tencentcloud_subnet\" \"app\" { name = local.unknown_val }",
			errContains: "local.unknown_val",
		},
		{
			name:        "unsupported lifecycle attribute",
			tf:          "provider \"tencentcloud\" { plugin_instance_id = \"001\" }\nresource \"tencentcloud_subnet\" \"app\" {\n  lifecycle {\n    unknown_opt = true\n  }\n}",
			errContains: "unknown_opt",
		},
		{
			name:        "replace_triggered_by references non-existent resource",
			tf:          "provider \"tencentcloud\" { plugin_instance_id = \"001\" }\nresource \"tencentcloud_subnet\" \"app\" {\n  lifecycle {\n    replace_triggered_by = [tencentcloud_instance.none.id]\n  }\n}",
			errContains: "tencentcloud_instance.none",
		},
		{
			name:        "cycle in locals rejected",
			tf:          "locals {\n  a = local.b\n  b = local.a\n}",
			errContains: "cycle",
		},
		{
			name:        "depends_on references static variable without resource dependencies",
			tf:          "provider \"tencentcloud\" { plugin_instance_id = \"001\" }\nvariable \"region\" { default = \"ap-guangzhou\" }\nresource \"tencentcloud_subnet\" \"app\" {\n  depends_on = [var.region]\n}",
			errContains: "does not reference any resource or data block",
		},
	}

	parser := NewParser()
	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			req := &ParseReq{Modules: map[string]map[string][]byte{".": {"main.tf": []byte(tc.tf)}}}
			res, err := parser.Parse(req)
			assert.Error(t, err)
			assert.Nil(t, res)
			assert.Contains(t, err.Error(), tc.errContains)
		})
	}
}

// TestParser_Parse_ForbiddenFunctions 测试 Parse 阶段拦截 file、templatefile 等禁用的文件读取函数。
func TestParser_Parse_ForbiddenFunctions(t *testing.T) {
	testCases := []struct {
		name        string
		tf          string
		errContains string
	}{
		{
			name:        "forbidden file function call in static expression",
			tf:          "provider \"tencentcloud\" { plugin_instance_id = \"001\" }\nresource \"tencentcloud_subnet\" \"app\" { name = file(\"config.txt\") }",
			errContains: "file",
		},
		{
			name:        "forbidden templatefile function call in pending expression",
			tf:          "provider \"tencentcloud\" { plugin_instance_id = \"001\" }\nresource \"tencentcloud_vpc\" \"main\" { name = \"v\" }\nresource \"tencentcloud_subnet\" \"app\" { name = templatefile(\"config.tpl\", { id = tencentcloud_vpc.main.id }) }",
			errContains: "templatefile",
		},
		{
			name: "forbidden file prefix functions such as filesha256",
			tf: "provider \"tencentcloud\" { plugin_instance_id = \"001\" }\n" +
				"resource \"tencentcloud_subnet\" \"app\" { name = filesha256(\"config.txt\") }",
			errContains: "forbidden",
		},
	}

	parser := NewParser()
	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			req := &ParseReq{Modules: map[string]map[string][]byte{".": {"main.tf": []byte(tc.tf)}}}
			res, err := parser.Parse(req)
			assert.Error(t, err)
			assert.Nil(t, res)
			assert.Contains(t, err.Error(), tc.errContains)
		})
	}
}

// TestGoToCtyAndCtyToGo 测试 Go 基础类型指针、json.Number、嵌套 map/slice 与 cty.Value 之间的互转。
func TestGoToCtyAndCtyToGo(t *testing.T) {
	bVal := cvt.ValToPtr(true)
	sVal := cvt.ValToPtr("str")
	iVal := cvt.ValToPtr(int64(99))

	// 测试 bool/string/int64 指针转成 cty.Value
	cvBool, err := goToCty(bVal)
	assert.NoError(t, err)
	assert.True(t, cvBool.True())

	cvStr, err := goToCty(sVal)
	assert.NoError(t, err)
	assert.Equal(t, "str", cvStr.AsString())

	cvInt, err := goToCty(iVal)
	assert.NoError(t, err)
	gvInt, err := ctyToGo(cvInt)
	assert.NoError(t, err)
	assert.Equal(t, int64(99), gvInt)

	// 整数格式的 json.Number 转回 Go 类型时还原成 int64
	cvJNum, err := goToCty(json.Number("213"))
	assert.NoError(t, err)
	gvJNum, err := ctyToGo(cvJNum)
	assert.NoError(t, err)
	assert.Equal(t, int64(213), gvJNum)

	// 测试嵌套 map/slice 的深拷贝和转成 HCL 字面量字符串
	complexGo := map[string]any{
		"arr":     []string{"x", "y"},
		"map_arr": []map[string]any{{"k": 1.5}},
		"str_map": map[string]string{"a": "b"},
		"uints":   []any{int8(1), int16(2), int32(3), uint(4), uint8(5), uint16(6), uint32(7), uint64(8), float32(2.5)},
	}
	cpMap := deepCopyMap(complexGo)
	cvComplex, err := goToCty(cpMap)
	assert.NoError(t, err)
	hclLit, err := ctyValueToHCLString(cvComplex)
	assert.NoError(t, err)
	assert.Contains(t, hclLit, `"arr" = ["x", "y"]`)

	nullLit, err := ctyValueToHCLString(cty.NullVal(cty.String))
	assert.NoError(t, err)
	assert.Equal(t, "null", nullLit)

	// NaN / Inf 非有限浮点数必须返回 error，不能传进 cty.NumberFloatVal 触发 panic
	for _, badFloat := range []any{math.NaN(), math.Inf(1), math.Inf(-1), float32(math.NaN()), float32(math.Inf(1))} {
		_, convErr := goToCty(badFloat)
		assert.Error(t, convErr)
	}
}

// TestParser_TemplateEscapingAndOperatorPrecedence 测试阶段一到阶段二的模板字面量转义（${ / %{）以及复合表达式括号优先级。
func TestParser_TemplateEscapingAndOperatorPrecedence(t *testing.T) {
	tf := `
provider "tencentcloud" { plugin_instance_id = "001" }
variable "tmpl" {}
resource "tencentcloud_vpc" "main" { name = "v" }
locals {
  sum  = tencentcloud_vpc.main.port + 1
  base = tencentcloud_vpc.main.is_prod ? 100 : 10
}
resource "tencentcloud_instance" "web" {
  user_data = "echo $${HOME} %%{if} ${tencentcloud_vpc.main.id}"
  from_var  = "${var.tmpl}-${tencentcloud_vpc.main.id}"
  joined    = join(" ", [var.tmpl, tencentcloud_vpc.main.id])
  port      = local.sum * 2
  neg_port  = -local.sum
  val       = local.base + 1
}
`
	parser := NewParser()
	res, err := parser.Parse(&ParseReq{
		Modules: map[string]map[string][]byte{".": {"main.tf": []byte(tf)}},
		Vars:    map[string]any{"tmpl": "${HOME} %{for}"},
	})
	assert.NoError(t, err)
	web := res.Blocks[1]

	out, err := parser.EvalBlock(&EvalReq{
		Config:       web.Config,
		PendingExprs: web.PendingExprs,
		DependencyStates: map[string]map[string]any{
			"tencentcloud_vpc.main": {"id": "vpc-123", "port": 80, "is_prod": true},
		},
	})
	assert.NoError(t, err)
	assert.Equal(t, "echo ${HOME} %{if} vpc-123", out["user_data"])
	assert.Equal(t, "${HOME} %{for}-vpc-123", out["from_var"])
	assert.Equal(t, "${HOME} %{for} vpc-123", out["joined"])
	assert.Equal(t, int64(162), out["port"])
	assert.Equal(t, int64(-81), out["neg_port"])
	assert.Equal(t, int64(101), out["val"])
}

// TestParser_TryAndCanFunctions 测试 try() 和 can() 在阶段一静态求值与阶段二动态求值下的错误捕获与兜底行为。
func TestParser_TryAndCanFunctions(t *testing.T) {
	tf := `
provider "tencentcloud" { plugin_instance_id = "001" }
variable "cfg" { default = {} }
resource "tencentcloud_vpc" "main" { name = "v" }
resource "tencentcloud_subnet" "app" {
  static_try  = try(var.cfg.missing, tonumber("abc"), "fallback")
  static_can1 = can(var.cfg.missing)
  static_can2 = can(tonumber("42"))
  dyn_try     = try(tencentcloud_vpc.main.backup_cidr, "10.0.0.0/16")
  dyn_can     = can(tencentcloud_vpc.main.backup_cidr)
}
`
	parser := NewParser()
	res, err := parser.Parse(&ParseReq{
		Modules: map[string]map[string][]byte{".": {"main.tf": []byte(tf)}},
	})
	assert.NoError(t, err)
	sub := res.Blocks[1]
	assert.Equal(t, "fallback", sub.Config["static_try"])
	assert.Equal(t, false, sub.Config["static_can1"])
	assert.Equal(t, true, sub.Config["static_can2"])

	// 阶段二上游缺少 backup_cidr 时，try 走兜底值、can 返回 false
	outMissing, err := parser.EvalBlock(&EvalReq{
		Config:           sub.Config,
		PendingExprs:     sub.PendingExprs,
		DependencyStates: map[string]map[string]any{"tencentcloud_vpc.main": {"id": "vpc-1"}},
	})
	assert.NoError(t, err)
	assert.Equal(t, "10.0.0.0/16", outMissing["dyn_try"])
	assert.Equal(t, false, outMissing["dyn_can"])

	// 阶段二上游存在 backup_cidr 时，try 返回实际值、can 返回 true
	outPresent, err := parser.EvalBlock(&EvalReq{
		Config:           sub.Config,
		PendingExprs:     sub.PendingExprs,
		DependencyStates: map[string]map[string]any{"tencentcloud_vpc.main": {"backup_cidr": "10.1.0.0/16"}},
	})
	assert.NoError(t, err)
	assert.Equal(t, "10.1.0.0/16", outPresent["dyn_try"])
	assert.Equal(t, true, outPresent["dyn_can"])

	// try 所有参数均报错时应返回 error
	allFailTF := "provider \"tencentcloud\" { plugin_instance_id = \"001\" }\nresource \"tencentcloud_vpc\" \"a\" { name = try(tonumber(\"x\"), tonumber(\"y\")) }"
	_, err = parser.Parse(&ParseReq{Modules: map[string]map[string][]byte{".": {"main.tf": []byte(allFailTF)}}})
	assert.Error(t, err)
}

// TestParser_Parse_NullAndBoundaryGuards 测试各类 cty null 值与非法下标/超大 count 场景均安全返回 error 而不 panic。
func TestParser_Parse_NullAndBoundaryGuards(t *testing.T) {
	var nilStr *string
	var nilBool *bool
	var nilInt *int64
	baseVars := map[string]any{"ns": nilStr, "nb": nilBool, "ni": nilInt}
	hdr := "provider \"tencentcloud\" { plugin_instance_id = \"001\" }\nvariable \"ns\" {}\nvariable \"nb\" {}\nvariable \"ni\" {}\n"

	testCases := []struct {
		name string
		tf   string
	}{
		{name: "null in static template", tf: hdr + `resource "tencentcloud_vpc" "a" { name = "pre-${var.ns}" }`},
		{name: "null in pending template", tf: hdr + `resource "tencentcloud_vpc" "b" { name = "v" }
resource "tencentcloud_vpc" "a" { name = "${var.ns}-${tencentcloud_vpc.b.id}" }`},
		{name: "null dynamic object key", tf: hdr + `resource "tencentcloud_vpc" "a" { tags = { (var.ns) = "v" } }`},
		{name: "null conditional expr", tf: hdr + `resource "tencentcloud_vpc" "a" { name = var.nb ? "a" : "b" }`},
		{name: "null count", tf: hdr + `resource "tencentcloud_vpc" "a" { count = var.ni }`},
		{name: "excessive count", tf: hdr + `resource "tencentcloud_vpc" "a" { count = 100001 }`},
		{name: "null element in for_each", tf: hdr + `resource "tencentcloud_vpc" "a" { for_each = [var.ns] }`},
		{name: "null import id", tf: hdr + `import { to = tencentcloud_vpc.a
id = var.ns }`},
		{name: "null lifecycle bool", tf: hdr + `resource "tencentcloud_vpc" "a" { lifecycle { prevent_destroy = var.nb } }`},
		{name: "null in lifecycle recompute", tf: hdr + `resource "tencentcloud_vpc" "a" { lifecycle { recompute = [var.ns] } }`},
		{name: "index on non-collection", tf: hdr + `resource "tencentcloud_vpc" "a" { name = (123)[0] }`},
	}

	parser := NewParser()
	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			res, err := parser.Parse(&ParseReq{
				Modules: map[string]map[string][]byte{".": {"main.tf": []byte(tc.tf)}},
				Vars:    baseVars,
			})
			assert.Error(t, err)
			assert.Nil(t, res)
		})
	}
}

// TestParser_ForExpr_StaticCollections 测试阶段一纯静态集合上的列表/对象/分组/过滤/嵌套 for 表达式，以及在 for_each 中的使用。
func TestParser_ForExpr_StaticCollections(t *testing.T) {
	tf := `
variable "names" {
  default = ["web", "api", "job"]
}
variable "items" {
  default = [
    { name = "a", env = "prod", cidr = "10.0.1.0/24", enable = true },
    { name = "b", env = "prod", cidr = "10.0.2.0/24", enable = false },
    { name = "c", env = "dev",  cidr = "10.0.3.0/24", enable = true },
  ]
}
variable "tag_map" {
  default = { env = "prod", owner = "ops" }
}
provider "tencentcloud" { plugin_instance_id = "p-01" }

resource "tencentcloud_vpc" "summary" {
  upper_names    = [for s in var.names : upper(s)]
  indexed_names  = [for i, s in var.names : "${i}-${s}" if i > 0]
  enabled_cidrs  = { for it in var.items : it.name => it.cidr if it.enable }
  grouped_by_env = { for it in var.items : it.env => it.name... }
  tag_pairs      = [for k, v in var.tag_map : "${k}=${v}"]
  num_key_map    = { for i, s in var.names : i => s }
  empty_tuple    = [for it in var.items : it.name if it.env == "none"]
  empty_obj      = { for it in var.items : it.name => it.cidr if it.env == "none" }
  nested_shadow  = [for x in ["a", "b"] : [for x in [1, 2] : "${x}"]]
  nested_capture = [for p in ["x", "y"] : [for n in [1, 2] : "${p}${n}"]]
  rel_attr       = { for it in var.items : it.name => it }.a.cidr
  indexed_elem   = [for it in var.items : it][2].name
  special_keys   = [for m in [{ "*" = 1, "$${a}" = 2 }] : [m["*"], m["$${a}"]]]
}

resource "tencentcloud_subnet" "by_for" {
  for_each   = { for it in var.items : it.name => it if it.enable }
  name       = each.key
  cidr_block = each.value.cidr
}
`
	parser := NewParser()
	res, err := parser.Parse(&ParseReq{
		Modules: map[string]map[string][]byte{".": {"main.tf": []byte(tf)}},
	})
	require.NoError(t, err)
	require.Len(t, res.Blocks, 3)

	blkMap := make(map[string]*Block, len(res.Blocks))
	for _, b := range res.Blocks {
		blkMap[b.BlockID] = b
	}

	summary := blkMap["tencentcloud_vpc.summary"]
	require.NotNil(t, summary)
	assert.Nil(t, summary.PendingExprs)
	assert.Equal(t, []any{"WEB", "API", "JOB"}, summary.Config["upper_names"])
	assert.Equal(t, []any{"1-api", "2-job"}, summary.Config["indexed_names"])
	assert.Equal(t, map[string]any{"a": "10.0.1.0/24", "c": "10.0.3.0/24"}, summary.Config["enabled_cidrs"])
	assert.Equal(t, map[string]any{
		"dev":  []any{"c"},
		"prod": []any{"a", "b"},
	}, summary.Config["grouped_by_env"])
	assert.Equal(t, []any{"env=prod", "owner=ops"}, summary.Config["tag_pairs"])
	assert.Equal(t, map[string]any{"0": "web", "1": "api", "2": "job"}, summary.Config["num_key_map"])
	assert.Equal(t, []any{}, summary.Config["empty_tuple"])
	assert.Equal(t, map[string]any{}, summary.Config["empty_obj"])
	assert.Equal(t, []any{[]any{int64(1), int64(2)}, []any{int64(1), int64(2)}}, summary.Config["nested_shadow"])
	assert.Equal(t, []any{[]any{"x1", "x2"}, []any{"y1", "y2"}}, summary.Config["nested_capture"])
	assert.Equal(t, "10.0.1.0/24", summary.Config["rel_attr"])
	assert.Equal(t, "c", summary.Config["indexed_elem"])
	assert.Equal(t, []any{[]any{int64(1), int64(2)}}, summary.Config["special_keys"])

	subA := blkMap[`tencentcloud_subnet.by_for["a"]`]
	subC := blkMap[`tencentcloud_subnet.by_for["c"]`]
	require.NotNil(t, subA)
	require.NotNil(t, subC)
	assert.Equal(t, "10.0.1.0/24", subA.Config["cidr_block"])
	assert.Equal(t, "10.0.3.0/24", subC.Config["cidr_block"])
}

// buildMultiInstanceForExprTF 构造多实例 resource/data（count 与 for_each）及 output 使用 for 表达式的 HCL 源码。
func buildMultiInstanceForExprTF() string {
	return `
provider "tencentcloud" { plugin_instance_id = "p-01" }

resource "tencentcloud_instance" "app" {
  count         = 2
  instance_name = "app-${count.index}"
}

resource "tencentcloud_instance" "named" {
  for_each      = toset(["sh", "gz"])
  instance_name = "node-${each.key}"
}

data "tencentcloud_images" "img" {
  count = 2
  name  = "img-${count.index}"
}

resource "tencentcloud_instance" "zero" {
  count = 0
}

resource "tencentcloud_instance" "empty_map" {
  for_each = {}
}

resource "tencentcloud_clb" "lb" {
  count_names     = [for instance in tencentcloud_instance.app : instance.instance_name]
  filtered_names  = [for i, inst in tencentcloud_instance.app : "${i}:${inst.instance_name}" if i > 0]
  foreach_names   = [for instance in tencentcloud_instance.named : instance.instance_name]
  foreach_map     = { for k, inst in tencentcloud_instance.named : k => inst.instance_name if k != "sh" }
  foreach_keys    = [for k, inst in tencentcloud_instance.named : k]
  data_ids        = [for d in data.tencentcloud_images.img : d.image_id]
  zero_names      = [for z in tencentcloud_instance.zero : z.instance_name]
  empty_map_keys  = keys(tencentcloud_instance.empty_map)
}

output "instance_names" {
  value = [for instance in tencentcloud_instance.app : instance.instance_name]
}
`
}

// TestParser_ForExpr_MultiInstanceResourceAndOutput 测试多实例 resource/data（count 与 for_each）的 for 表达式透传、
// 含 output 场景（对应单据用例）以及阶段二 EvalBlock 端到端求值。
func TestParser_ForExpr_MultiInstanceResourceAndOutput(t *testing.T) {
	parser := NewParser()
	res, err := parser.Parse(&ParseReq{
		Modules: map[string]map[string][]byte{".": {"main.tf": []byte(buildMultiInstanceForExprTF())}},
	})
	require.NoError(t, err)

	blkMap := make(map[string]*Block, len(res.Blocks))
	for _, b := range res.Blocks {
		blkMap[b.BlockID] = b
	}

	lb := blkMap["tencentcloud_clb.lb"]
	require.NotNil(t, lb)
	assert.Equal(t, []any{}, lb.Config["zero_names"])
	assert.Equal(t, []any{}, lb.Config["empty_map_keys"])
	assert.Equal(t,
		"[for instance in [tencentcloud_instance.app[0], tencentcloud_instance.app[1]] : instance.instance_name]",
		lb.PendingExprs["count_names"],
	)

	evalOut, err := parser.EvalBlock(&EvalReq{
		Config:       lb.Config,
		PendingExprs: lb.PendingExprs,
		DependencyStates: map[string]map[string]any{
			"tencentcloud_instance.app[0]":      {"instance_name": "app-0"},
			"tencentcloud_instance.app[1]":      {"instance_name": "app-1"},
			`tencentcloud_instance.named["gz"]`: {"instance_name": "node-gz"},
			`tencentcloud_instance.named["sh"]`: {"instance_name": "node-sh"},
			"data.tencentcloud_images.img[0]":   {"image_id": "img-id-0"},
			"data.tencentcloud_images.img[1]":   {"image_id": "img-id-1"},
		},
	})
	require.NoError(t, err)
	assert.Equal(t, []any{"app-0", "app-1"}, evalOut["count_names"])
	assert.Equal(t, []any{"1:app-1"}, evalOut["filtered_names"])
	assert.Equal(t, []any{"node-gz", "node-sh"}, evalOut["foreach_names"])
	assert.Equal(t, map[string]any{"gz": "node-gz"}, evalOut["foreach_map"])
	assert.Equal(t, []any{"gz", "sh"}, evalOut["foreach_keys"])
	assert.Equal(t, []any{"img-id-0", "img-id-1"}, evalOut["data_ids"])
}

// buildPendingForExprTF 构造动态条件、动态键（含分组）、运行期集合属性遍历与嵌套 runtime for 的 HCL 源码。
func buildPendingForExprTF() string {
	return `
variable "prefix" { default = "disk" }
variable "min_size" { default = 50 }
variable "zone_map" {
  default = {
    gz = { name = "ap-guangzhou-3" }
    sh = { name = "ap-shanghai-2" }
  }
}
provider "tencentcloud" { plugin_instance_id = "p-01" }

resource "tencentcloud_instance" "single" {
  name = "main"
}

resource "tencentcloud_instance" "pool" {
  count = 2
  name  = "pool-${count.index}"
}

resource "tencentcloud_instance" "named" {
  for_each = toset(["sh", "gz"])
  name     = each.key
}

locals {
  named_ref = tencentcloud_instance.named
}

resource "tencentcloud_clb" "consumer" {
  # 运行期动态集合 + 外层静态变量内联 + 动态下标与属性访问
  large_disks = [
    for d in tencentcloud_instance.single.data_disks :
    "${var.prefix}-${d.id}-${var.zone_map[d.zone].name}" if d.size >= var.min_size
  ]
  # 运行期动态集合构造对象
  disk_map    = { for d in tencentcloud_instance.single.data_disks : d.id => d.size }
  # 多实例资源 + 动态条件过滤
  ready_pool  = [for inst in tencentcloud_instance.pool : inst.name if inst.ready]
  # 多实例资源 + 动态 key 分组
  by_zone     = { for inst in tencentcloud_instance.pool : inst.zone => inst.name... }
  # 嵌套 for：外层多实例资源，内层运行期嵌套列表
  all_disks   = [for inst in tencentcloud_instance.pool : [for d in inst.data_disks : d.id]]
  # 通过 local 间接地遍历 for_each 多实例资源（保持字符串 key）
  via_local   = { for k, inst in local.named_ref : k => inst.name }
  # 对多实例资源直接做运行期动态下标访问
  dyn_node    = [for d in tencentcloud_instance.single.data_disks : tencentcloud_instance.named[d.zone].name]
  # 静态集合 + 循环体含动态引用（从静态求值回退到阶段二透传）
  static_coll = { for k, v in var.zone_map : k => "${v.name}-${tencentcloud_instance.named[k].name}" }
  # 静态 Set + 双循环变量回退阶段二（保留 toset 语义，k 为元素本身而非数字下标）
  set_coll    = { for k, v in toset(["sh", "gz"]) : k => tencentcloud_instance.named[k].name }
}
`
}

// TestParser_ForExpr_PendingConditionsKeysAndRuntimeCollections 测试动态条件、动态键（含分组）、
// 运行期集合属性遍历、动态下标与嵌套 runtime for 的两阶段求值。
func TestParser_ForExpr_PendingConditionsKeysAndRuntimeCollections(t *testing.T) {
	parser := NewParser()
	res, err := parser.Parse(&ParseReq{
		Modules: map[string]map[string][]byte{".": {"main.tf": []byte(buildPendingForExprTF())}},
	})
	require.NoError(t, err)

	var consumer *Block
	for _, b := range res.Blocks {
		if b.BlockID == "tencentcloud_clb.consumer" {
			consumer = b
		}
	}
	require.NotNil(t, consumer)
	assert.Equal(t, []string{
		`tencentcloud_instance.named["gz"]`,
		`tencentcloud_instance.named["sh"]`,
		"tencentcloud_instance.pool[0]",
		"tencentcloud_instance.pool[1]",
		"tencentcloud_instance.single",
	}, consumer.DependsOn)

	evalOut, err := parser.EvalBlock(&EvalReq{
		Config:       consumer.Config,
		PendingExprs: consumer.PendingExprs,
		DependencyStates: map[string]map[string]any{
			"tencentcloud_instance.single": {
				"data_disks": []any{
					map[string]any{"id": "d1", "size": 20, "zone": "gz"},
					map[string]any{"id": "d2", "size": 100, "zone": "gz"},
					map[string]any{"id": "d3", "size": 50, "zone": "sh"},
				},
			},
			"tencentcloud_instance.pool[0]": {
				"name":       "pool-0",
				"ready":      true,
				"zone":       "gz",
				"data_disks": []any{map[string]any{"id": "p0-d1"}},
			},
			"tencentcloud_instance.pool[1]": {
				"name":       "pool-1",
				"ready":      false,
				"zone":       "gz",
				"data_disks": []any{map[string]any{"id": "p1-d1"}, map[string]any{"id": "p1-d2"}},
			},
			`tencentcloud_instance.named["gz"]`: {"name": "n-gz"},
			`tencentcloud_instance.named["sh"]`: {"name": "n-sh"},
		},
	})
	require.NoError(t, err)
	assert.Equal(t, []any{"disk-d2-ap-guangzhou-3", "disk-d3-ap-shanghai-2"}, evalOut["large_disks"])
	assert.Equal(t, map[string]any{"d1": int64(20), "d2": int64(100), "d3": int64(50)}, evalOut["disk_map"])
	assert.Equal(t, []any{"pool-0"}, evalOut["ready_pool"])
	assert.Equal(t, map[string]any{"gz": []any{"pool-0", "pool-1"}}, evalOut["by_zone"])
	assert.Equal(t, []any{[]any{"p0-d1"}, []any{"p1-d1", "p1-d2"}}, evalOut["all_disks"])
	assert.Equal(t, map[string]any{"gz": "n-gz", "sh": "n-sh"}, evalOut["via_local"])
	assert.Equal(t, []any{"n-gz", "n-gz", "n-sh"}, evalOut["dyn_node"])
	assert.Equal(t, map[string]any{
		"gz": "ap-guangzhou-3-n-gz",
		"sh": "ap-shanghai-2-n-sh",
	}, evalOut["static_coll"])
	assert.Equal(t, map[string]any{"gz": "n-gz", "sh": "n-sh"}, evalOut["set_coll"])
}

// TestParser_ForExpr_ErrorCases 测试 for 表达式的各类非法输入与边界错误拦截。
func TestParser_ForExpr_ErrorCases(t *testing.T) {
	hdr := "provider \"tencentcloud\" { plugin_instance_id = \"p-01\" }\n"
	cases := []struct {
		name    string
		tf      string
		wantErr string
	}{
		{
			name:    "non-iterable collection",
			tf:      hdr + `resource "tencentcloud_vpc" "a" { v = [for x in 123 : x] }`,
			wantErr: "collection",
		},
		{
			name:    "null collection",
			tf:      hdr + `resource "tencentcloud_vpc" "a" { v = [for x in null : x] }`,
			wantErr: "collection",
		},
		{
			name:    "duplicate object key without grouping",
			tf:      hdr + `resource "tencentcloud_vpc" "a" { v = { for x in ["a", "b"] : "same" => x } }`,
			wantErr: "Duplicate object key",
		},
		{
			name:    "non-bool static condition",
			tf:      hdr + `resource "tencentcloud_vpc" "a" { v = [for x in ["a"] : x if "yes"] }`,
			wantErr: "bool is required",
		},
		{
			name:    "non-string-convertible object key",
			tf:      hdr + `resource "tencentcloud_vpc" "a" { v = { for x in [["a"]] : x => 1 } }`,
			wantErr: "key",
		},
		{
			name:    "forbidden function inside for body",
			tf:      hdr + `resource "tencentcloud_vpc" "a" { v = [for x in ["a"] : file(x)] }`,
			wantErr: "forbidden",
		},
		{
			name: "loop variable does not leak into locals",
			tf: hdr + "locals {\n  a_out    = [for x in [\"a\"] : local.z_leaked]\n  z_leaked = x\n}\n" +
				`resource "tencentcloud_vpc" "a" { v = local.a_out }`,
			wantErr: "undefined reference",
		},
		{
			name: "loop variable does not leak into lazy-expanded resource count",
			tf: hdr + "resource \"tencentcloud_instance\" \"r1\" {\n" +
				"  count = length([for x in [\"a\"] : tencentcloud_instance.r2])\n}\n" +
				`resource "tencentcloud_instance" "r2" { count = x == "a" ? 1 : 0 }`,
			wantErr: "undefined reference",
		},
		{
			name: "forbidden function inside runtime pending for body",
			tf: hdr + "resource \"tencentcloud_instance\" \"single\" {}\n" +
				"resource \"tencentcloud_vpc\" \"a\" {\n" +
				"  v = [for d in tencentcloud_instance.single.data_disks : file(d.id)]\n}",
			wantErr: "forbidden",
		},
		{
			name:    "forbidden function inside empty collection or false-filtered for",
			tf:      hdr + `resource "tencentcloud_vpc" "a" { v = [for x in [] : file(x)] }`,
			wantErr: "forbidden",
		},
	}

	parser := NewParser()
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := parser.Parse(&ParseReq{
				Modules: map[string]map[string][]byte{".": {"main.tf": []byte(tc.tf)}},
			})
			require.Error(t, err)
			assert.Contains(t, err.Error(), tc.wantErr)
		})
	}
}

// TestGoToCtyPointerTypes 测试各类基础与数值指针（含 nil 指针）转 cty.Value 的行为。
func TestGoToCtyPointerTypes(t *testing.T) {
	cvInt, err := goToCty(cvt.ValToPtr(int(7)))
	require.NoError(t, err)
	gvInt, err := ctyToGo(cvInt)
	require.NoError(t, err)
	assert.Equal(t, int64(7), gvInt)

	cvUint, err := goToCty(cvt.ValToPtr(uint32(12)))
	require.NoError(t, err)
	gvUint, err := ctyToGo(cvUint)
	require.NoError(t, err)
	assert.Equal(t, int64(12), gvUint)

	cvFloat, err := goToCty(cvt.ValToPtr(3.5))
	require.NoError(t, err)
	gvFloat, err := ctyToGo(cvFloat)
	require.NoError(t, err)
	assert.Equal(t, 3.5, gvFloat)

	cvJNum, err := goToCty(cvt.ValToPtr(json.Number("42")))
	require.NoError(t, err)
	gvJNum, err := ctyToGo(cvJNum)
	require.NoError(t, err)
	assert.Equal(t, int64(42), gvJNum)

	var nilBool *bool
	var nilStr *string
	var nilInt *int
	var nilFloat *float64
	var nilJNum *json.Number
	for _, tc := range []struct {
		val  any
		want cty.Type
	}{
		{nilBool, cty.Bool},
		{nilStr, cty.String},
		{nilInt, cty.Number},
		{nilFloat, cty.Number},
		{nilJNum, cty.Number},
	} {
		cv, convErr := goToCty(tc.val)
		require.NoError(t, convErr)
		assert.True(t, cv.IsNull())
		assert.Equal(t, tc.want, cv.Type())
	}
}

// TestParser_ControlCharEscapingRoundTrip 测试含换页符、ESC 等控制字符及模板指令的字符串经两阶段往返无损。
func TestParser_ControlCharEscapingRoundTrip(t *testing.T) {
	rawVal := "a\fb\x1bc\x00d\ne\rf\tg\"h\\i${x}%{if}中文🚀"
	tf := `
provider "tencentcloud" { plugin_instance_id = "001" }
variable "payload" {}
resource "tencentcloud_vpc" "main" { name = "v" }
resource "tencentcloud_subnet" "app" {
  tmpl   = "${var.payload}-${tencentcloud_vpc.main.id}"
  joined = join("|", [var.payload, tencentcloud_vpc.main.id])
}
`
	parser := NewParser()
	res, err := parser.Parse(&ParseReq{
		Modules: map[string]map[string][]byte{".": {"main.tf": []byte(tf)}},
		Vars:    map[string]any{"payload": rawVal},
	})
	require.NoError(t, err)

	out, err := parser.EvalBlock(&EvalReq{
		Config:           res.Blocks[1].Config,
		PendingExprs:     res.Blocks[1].PendingExprs,
		DependencyStates: map[string]map[string]any{"tencentcloud_vpc.main": {"id": "vpc-1"}},
	})
	require.NoError(t, err)
	assert.Equal(t, rawVal+"-vpc-1", out["tmpl"])
	assert.Equal(t, rawVal+"|vpc-1", out["joined"])
}

// TestParser_DuplicateTopLevelBlocks 测试同模块内重复声明顶层块会被拦截，不同 alias provider 保持放行。
func TestParser_DuplicateTopLevelBlocks(t *testing.T) {
	hdr := "provider \"tencentcloud\" { plugin_instance_id = \"001\" }\n"
	cases := []struct {
		name    string
		modules map[string]map[string][]byte
		wantErr string
	}{
		{
			name: "duplicate variable across files",
			modules: map[string]map[string][]byte{".": {
				"a.tf": []byte(hdr + `variable "env" { default = "dev" }`),
				"b.tf": []byte(`variable "env" { default = "prod" }`),
			}},
			wantErr: "duplicate variable",
		},
		{
			name: "duplicate local across locals blocks",
			modules: map[string]map[string][]byte{".": {
				"main.tf": []byte(hdr + "locals { k = 1 }\nlocals { k = 2 }"),
			}},
			wantErr: "duplicate local",
		},
		{
			name: "duplicate output",
			modules: map[string]map[string][]byte{".": {
				"main.tf": []byte(hdr + "output \"o\" { value = 1 }\noutput \"o\" { value = 2 }"),
			}},
			wantErr: "duplicate output",
		},
		{
			name: "duplicate module call",
			modules: map[string]map[string][]byte{
				".": {"main.tf": []byte(hdr +
					"module \"m\" { source = \"./sub\" }\nmodule \"m\" { source = \"./sub\" }")},
				"sub": {"main.tf": []byte(`resource "tencentcloud_vpc" "v" { name = "v" }`)},
			},
			wantErr: "duplicate module",
		},
		{
			name: "duplicate resource",
			modules: map[string]map[string][]byte{".": {
				"main.tf": []byte(hdr +
					"resource \"tencentcloud_vpc\" \"v\" {}\nresource \"tencentcloud_vpc\" \"v\" {}"),
			}},
			wantErr: "duplicate resource",
		},
		{
			name: "duplicate data",
			modules: map[string]map[string][]byte{".": {
				"main.tf": []byte(hdr + "data \"tencentcloud_vpc\" \"d\" {}\ndata \"tencentcloud_vpc\" \"d\" {}"),
			}},
			wantErr: "duplicate data",
		},
		{
			name: "duplicate provider with same alias",
			modules: map[string]map[string][]byte{".": {
				"main.tf": []byte(hdr + "provider \"tencentcloud\" { plugin_instance_id = \"002\" }"),
			}},
			wantErr: "duplicate provider",
		},
	}

	parser := NewParser()
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := parser.Parse(&ParseReq{Modules: tc.modules})
			require.Error(t, err)
			assert.Contains(t, err.Error(), tc.wantErr)
		})
	}

	// 同模块不同 alias 的 provider 应正常通过
	okTF := hdr + "provider \"tencentcloud\" {\n  alias = \"sh\"\n  plugin_instance_id = \"002\"\n}\n" +
		`resource "tencentcloud_vpc" "v" { name = "ok" }`
	res, err := parser.Parse(&ParseReq{Modules: map[string]map[string][]byte{".": {"main.tf": []byte(okTF)}}})
	require.NoError(t, err)
	assert.Len(t, res.Blocks, 1)
}

// TestParser_Parse_ProviderConfigAndBinding tests provider decomposition, binding to resource/data/import blocks,
// deep-copy isolation, same-name field isolation, nil defaults, and Stage 2 EvalBlock backfill.
func TestParser_Parse_ProviderConfigAndBinding(t *testing.T) {
	fullTF := `
variable "proto" { default = "https" }
locals { sess = "hcm-sess" }
provider "bkcmdb" {
  plugin_instance_id = "cmdb-01"
  endpoint           = "http://cmdb.internal"
}
provider "tencentcloud" { plugin_instance_id = "tc-default" }
provider "tencentcloud" {
  alias              = "nj"
  plugin_instance_id = "tc-nj-01"
  protocol           = upper(var.proto)
  region             = data.bkcmdb_set.cluster.region
  endpoints          = { vpc = "vpc.internal", cvm = data.bkcmdb_set.cluster.cvm_endpoint }
  assume_role {
    role_arn     = tencentcloud_cam_role.legacy.arn
    session_name = local.sess
  }
}
data "bkcmdb_set" "cluster" { set_name = "prod-nj" }
import {
  to = tencentcloud_cam_role.legacy
  id = "role-legacy-01"
}
import {
  to       = tencentcloud_subnet.legacy_sub
  id       = "subnet-01"
  provider = tencentcloud.nj
}
resource "tencentcloud_vpc" "main" {
  provider   = tencentcloud.nj
  region     = "resource-own-region"
  cidr_block = "10.0.0.0/16"
}`
	topPendingOnlyTF := `
provider "bkcmdb" { plugin_instance_id = "cmdb-01" }
provider "tencentcloud" {
  plugin_instance_id = "tc-01"
  region             = data.bkcmdb_set.cluster.region
}
data "bkcmdb_set" "cluster"        { set_name = "sh" }
resource "tencentcloud_vpc" "main" { cidr_block = "10.0.0.0/16" }`

	parser := NewParser()
	t.Run("top-level pending only keeps ProviderConfig nil and backfills in EvalBlock", func(t *testing.T) {
		res, err := parser.Parse(&ParseReq{Modules: map[string]map[string][]byte{".": {"main.tf": []byte(topPendingOnlyTF)}}})
		assert.NoError(t, err)
		vpc := res.Blocks[1]
		assert.Nil(t, vpc.ProviderConfig)
		assert.Equal(t, map[string]string{"region": "data.bkcmdb_set.cluster.region"}, vpc.ProviderPendingExprs)
		assert.Equal(t, []string{"data.bkcmdb_set.cluster"}, vpc.DependsOn)

		out, err := parser.EvalBlock(&EvalReq{
			Config:           vpc.ProviderConfig,
			PendingExprs:     vpc.ProviderPendingExprs,
			DependencyStates: map[string]map[string]any{"data.bkcmdb_set.cluster": {"region": "ap-shanghai"}},
		})
		assert.NoError(t, err)
		assert.Equal(t, map[string]any{"region": "ap-shanghai"}, out)
	})

	t.Run("full provider decomposition, 3-kind binding, isolation, and EvalBlock backfill", func(t *testing.T) {
		res, err := parser.Parse(&ParseReq{Modules: map[string]map[string][]byte{".": {"main.tf": []byte(fullTF)}}})
		assert.NoError(t, err)
		assert.Len(t, res.Blocks, 4)

		// Level 0: provider without extra attrs keeps nil fields and omits JSON keys
		roleImp, dataBlk := res.Blocks[0], res.Blocks[1]
		assert.Equal(t, "import.tencentcloud_cam_role.legacy", roleImp.BlockID)
		assert.Nil(t, roleImp.ProviderConfig)
		assert.Nil(t, roleImp.ProviderPendingExprs)
		rawJSON, err := json.Marshal(roleImp)
		assert.NoError(t, err)
		assert.NotContains(t, string(rawJSON), "provider_config")
		assert.NotContains(t, string(rawJSON), "provider_pending_exprs")

		assert.Equal(t, "data.bkcmdb_set.cluster", dataBlk.BlockID)
		assert.Equal(t, map[string]any{"endpoint": "http://cmdb.internal"}, dataBlk.ProviderConfig)

		// Level 1: both import and resource receive stripped, decomposed provider config and sorted deps
		subImp, vpcBlk := res.Blocks[2], res.Blocks[3]
		wantCfg := map[string]any{
			"protocol":    "HTTPS",
			"endpoints":   map[string]any{"vpc": "vpc.internal", "cvm": nil},
			"assume_role": []any{map[string]any{"role_arn": nil, "session_name": "hcm-sess"}},
		}
		wantPending := map[string]string{
			"region":                 "data.bkcmdb_set.cluster.region",
			`endpoints["cvm"]`:         "data.bkcmdb_set.cluster.cvm_endpoint",
			"assume_role[0].role_arn": "import.tencentcloud_cam_role.legacy.arn",
		}
		wantDeps := []string{"data.bkcmdb_set.cluster", "import.tencentcloud_cam_role.legacy"}
		for _, blk := range []*Block{subImp, vpcBlk} {
			assert.Equal(t, "tc-nj-01", blk.PluginInstanceID)
			assert.Equal(t, wantCfg, blk.ProviderConfig)
			assert.Equal(t, wantPending, blk.ProviderPendingExprs)
			assert.Equal(t, wantDeps, blk.DependsOn)
		}

		// Same-name attribute isolation & deep-copy isolation across bound blocks
		assert.Equal(t, map[string]any{"region": "resource-own-region", "cidr_block": "10.0.0.0/16"}, vpcBlk.Config)
		vpcBlk.ProviderConfig["assume_role"].([]any)[0].(map[string]any)["session_name"] = "MUTATED"
		vpcBlk.ProviderConfig["endpoints"].(map[string]any)["vpc"] = "MUTATED"
		vpcBlk.ProviderPendingExprs["region"] = "MUTATED"
		assert.Equal(t, wantCfg, subImp.ProviderConfig)
		assert.Equal(t, wantPending, subImp.ProviderPendingExprs)

		// Stage 2 EvalBlock backfill
		evaluated, err := parser.EvalBlock(&EvalReq{
			Config:       subImp.ProviderConfig,
			PendingExprs: subImp.ProviderPendingExprs,
			DependencyStates: map[string]map[string]any{
				"data.bkcmdb_set.cluster":             {"region": "ap-nanjing", "cvm_endpoint": "cvm.nj.internal"},
				"import.tencentcloud_cam_role.legacy": {"arn": "qcs::cam::uin/1001:roleName/hcm-worker"},
			},
		})
		assert.NoError(t, err)
		assert.Equal(t, map[string]any{
			"protocol":    "HTTPS",
			"region":      "ap-nanjing",
			"endpoints":   map[string]any{"vpc": "vpc.internal", "cvm": "cvm.nj.internal"},
			"assume_role": []any{map[string]any{"role_arn": "qcs::cam::uin/1001:roleName/hcm-worker", "session_name": "hcm-sess"}},
		}, evaluated)
	})
}

// TestParser_Parse_ProviderErrors tests invalid provider meta-args, disallowed lifecycle block, undefined refs, and self-cycles.
func TestParser_Parse_ProviderErrors(t *testing.T) {
	testCases := []struct {
		name, tf, errContains string
	}{
		{
			name:        "lifecycle block inside provider rejected",
			tf:          "provider \"tencentcloud\" {\n  plugin_instance_id = \"tc-01\"\n  lifecycle { prevent_destroy = true }\n}",
			errContains: "lifecycle block is not allowed in provider",
		},
		{
			name:        "self-cycle via provider referencing bound resource",
			tf:          "provider \"tencentcloud\" {\n  alias = \"self\"\n  plugin_instance_id = \"tc-01\"\n  region = tencentcloud_vpc.main.region\n}\nresource \"tencentcloud_vpc\" \"main\" { provider = tencentcloud.self }",
			errContains: "cycle",
		},
		{
			name:        "empty plugin_instance_id rejected",
			tf:          `provider "tencentcloud" { plugin_instance_id = "" }`,
			errContains: "plugin_instance_id cannot be empty",
		},
		{
			name:        "pending plugin_instance_id rejected",
			tf:          "provider \"bkcmdb\" { plugin_instance_id = \"c1\" }\ndata \"bkcmdb_set\" \"s\" {}\nprovider \"tencentcloud\" { plugin_instance_id = data.bkcmdb_set.s.id }",
			errContains: "plugin_instance_id must be a static string",
		},
		{
			name:        "pending provider alias rejected",
			tf:          "provider \"bkcmdb\" { plugin_instance_id = \"c1\" }\ndata \"bkcmdb_set\" \"s\" {}\nprovider \"tencentcloud\" {\n  alias = data.bkcmdb_set.s.name\n  plugin_instance_id = \"t1\"\n}",
			errContains: "alias must be a static string",
		},
		{
			name:        "unreferenced provider with undefined resource reference rejected",
			tf:          "provider \"tencentcloud\" {\n  plugin_instance_id = \"tc-01\"\n  region = tencentcloud_vpc.ghost.region\n}",
			errContains: "tencentcloud_vpc.ghost",
		},
	}

	parser := NewParser()
	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			res, err := parser.Parse(&ParseReq{Modules: map[string]map[string][]byte{".": {"main.tf": []byte(tc.tf)}}})
			assert.Error(t, err)
			assert.Nil(t, res)
			assert.Contains(t, err.Error(), tc.errContains)
		})
	}
}

// TestParser_Parse_ProviderPluginInstanceIDFromVar 验证 plugin_instance_id 支持引用阶段一静态 variable（默认值与外部传参覆盖）。
func TestParser_Parse_ProviderPluginInstanceIDFromVar(t *testing.T) {
	tf := `
variable "plugin_instance_id" {
  default = "00000001"
}
provider "aws" {
  plugin_instance_id = var.plugin_instance_id
}
resource "aws_instance" "demo" {
  ami = "ami-01"
}
`
	parser := NewParser()
	resDefault, err := parser.Parse(&ParseReq{
		Modules: map[string]map[string][]byte{".": {"main.tf": []byte(tf)}},
	})
	require.NoError(t, err)
	require.Len(t, resDefault.Blocks, 1)
	assert.Equal(t, "00000001", resDefault.Blocks[0].PluginInstanceID)

	resOverride, err := parser.Parse(&ParseReq{
		Modules: map[string]map[string][]byte{".": {"main.tf": []byte(tf)}},
		Vars:    map[string]any{"plugin_instance_id": "00000009"},
	})
	require.NoError(t, err)
	require.Len(t, resOverride.Blocks, 1)
	assert.Equal(t, "00000009", resOverride.Blocks[0].PluginInstanceID)
}
