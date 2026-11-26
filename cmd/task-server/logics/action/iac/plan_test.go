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
	"testing"

	proto "hcm/pkg/api/hc-service/iac-plugin"
	taskserver "hcm/pkg/api/task-server"
	"hcm/pkg/criteria/enumor"
	"hcm/pkg/iac/iacstate"
	"hcm/pkg/iacparser"
	"hcm/pkg/kit"
	cvt "hcm/pkg/tools/converter"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestBuildResourcePlanReq(t *testing.T) {
	block := &iacparser.Block{
		Plugin:           "tencentcloud",
		PluginInstanceID: "inst-1",
		TypeName:         "tencentcloud_instance",
		Lifecycle:        &iacparser.Lifecycle{Recompute: []string{"instance_name"}},
	}
	prior := &iacstate.StateObject{
		State:    map[string]any{"id": "ins-1"},
		Private:  "sample-meta",
		Identity: map[string]any{"uid": "u-1"},
	}
	cfg := map[string]any{"availability_zone": "ap-guangzhou-6"}

	// 普通存量更新：透传 Prior 与 Recompute
	updateReq := buildResourcePlanReq(&taskserver.PlanNodeTaskParam{
		Block: block,
		Prior: prior,
	}, cfg, nil)
	assert.Equal(t, prior.State, updateReq.PriorState)
	assert.Equal(t, cvt.ValToPtr(prior.Private), updateReq.PriorPrivate)
	assert.Equal(t, prior.Identity, updateReq.PriorIdentity)
	assert.Equal(t, []string{"instance_name"}, updateReq.Recompute)

	// 命中 replace_triggered_by：按新建资源规划，Prior 与 Recompute 全部置空
	replaceReq := buildResourcePlanReq(&taskserver.PlanNodeTaskParam{
		Block: block,
		Prior: prior,
	}, cfg, []string{"tencentcloud_security_group.sg.id"})
	assert.Nil(t, replaceReq.PriorState)
	assert.Nil(t, replaceReq.PriorPrivate)
	assert.Nil(t, replaceReq.PriorIdentity)
	assert.Nil(t, replaceReq.Recompute)

	// 首次新建（Prior == nil）：Prior 与 Recompute 均为空
	createReq := buildResourcePlanReq(&taskserver.PlanNodeTaskParam{
		Block: block,
	}, cfg, nil)
	assert.Nil(t, createReq.PriorState)
	assert.Nil(t, createReq.Recompute)
}

func TestExtractImportID(t *testing.T) {
	id, err := extractImportID(map[string]any{"import_id": "vpc-001"})
	require.NoError(t, err)
	assert.Equal(t, "vpc-001", id)

	for _, cfg := range []map[string]any{
		nil,
		{},
		{"import_id": ""},
		{"import_id": "   "},
		{"import_id": 123},
	} {
		_, err = extractImportID(cfg)
		require.Error(t, err)
	}
}

func TestTrialEvalPlanPendingExprs(t *testing.T) {
	upstream := map[string]*UpstreamPlanInfo{
		"data.bkcmdb_biz.target": {
			Result: &taskserver.PlanTaskResult{
				BlockID:      "data.bkcmdb_biz.target",
				PlannedState: map[string]any{"bk_biz_id": float64(213)},
			},
		},
		"tencentcloud_subnet.app": {
			Result: &taskserver.PlanTaskResult{
				BlockID:      "tencentcloud_subnet.app",
				PlannedState: map[string]any{"id": nil},
			},
		},
	}

	// 已知数据源属性正常回填（含结构化嵌套切片与 Map 路径）；引用新建上游未生成属性导致求值报错时跳过并保留原占位
	cfg := map[string]any{
		"bk_biz_id":   nil,
		"subnet_name": nil,
		"tags":        []any{map[string]any{"key": "biz", "value": nil}},
		"labels_map":  map[string]any{"app.k8s.io/name": map[string]any{"value": nil}},
	}
	pending := map[string]string{
		"bk_biz_id":                              "data.bkcmdb_biz.target.bk_biz_id",
		"subnet_name":                            `"web-${tencentcloud_subnet.app.id}"`,
		"tags[0].value":                          "tostring(data.bkcmdb_biz.target.bk_biz_id)",
		`labels_map["app.k8s.io/name"]["value"]`: "tostring(data.bkcmdb_biz.target.bk_biz_id)",
	}
	got := trialEvalPlanPendingExprs(kit.New(), cfg, pending, upstream)
	assert.Equal(t, int64(213), got["bk_biz_id"])
	assert.Nil(t, got["subnet_name"])
	assert.Equal(t, "213", got["tags"].([]any)[0].(map[string]any)["value"])
	assert.Equal(t, "213", got["labels_map"].(map[string]any)["app.k8s.io/name"].(map[string]any)["value"])
}

func TestBuildResourcePlanTaskResult(t *testing.T) {
	param := &taskserver.PlanNodeTaskParam{
		BlockID: "tencentcloud_vpc.main",
		Kind:    enumor.BlockKindResource,
		Prior:   &iacstate.StateObject{State: map[string]any{"id": "vpc-1", "port": int64(80)}},
	}

	// 存量无差异（含 int/float64 数字类型一致）
	noDiff := buildResourcePlanTaskResult(param, &proto.PlanResult{
		State: map[string]any{"id": "vpc-1", "port": float64(80)},
	}, nil)
	assert.False(t, cvt.PtrToVal(noDiff.HasDiff))

	// 存量字段变化
	changed := buildResourcePlanTaskResult(param, &proto.PlanResult{
		State: map[string]any{"id": "vpc-1", "port": float64(443)},
	}, nil)
	assert.True(t, cvt.PtrToVal(changed.HasDiff))

	// 命中 replace_triggered_by 或 ReplacePaths
	replaced := buildResourcePlanTaskResult(param, &proto.PlanResult{
		State:        map[string]any{"id": "vpc-1", "port": float64(80)},
		ReplacePaths: []string{"cidr_block"},
	}, []string{"tencentcloud_security_group.sg.id"})
	assert.True(t, cvt.PtrToVal(replaced.HasDiff))
	assert.Equal(t, []string{"cidr_block"}, replaced.ReplacePaths)
	assert.Equal(t, []string{"tencentcloud_security_group.sg.id"}, replaced.TriggeredBy)
}
