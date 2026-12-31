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

package taskserver_test

import (
	"encoding/json"
	"testing"

	taskserver "hcm/pkg/api/task-server"
	"hcm/pkg/criteria/enumor"
	"hcm/pkg/criteria/errf"
	"hcm/pkg/iac/iacstate"
	"hcm/pkg/iacparser"
	cvt "hcm/pkg/tools/converter"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestIaCEnumsValidate(t *testing.T) {
	assert.NoError(t, enumor.ActionIaCPlanNode.Validate())
	assert.NoError(t, enumor.ActionIaCApplyNode.Validate())
	assert.NoError(t, enumor.FlowIaCPlan.Validate())
	assert.NoError(t, enumor.FlowIaCApply.Validate())
	assert.NoError(t, enumor.ApplyOpApply.Validate())
	assert.NoError(t, enumor.ApplyOpDestroy.Validate())
	assert.NoError(t, enumor.ApplyOpForget.Validate())
	assert.Error(t, enumor.ApplyOpType("invalid").Validate())
	assert.NoError(t, enumor.PlanTaskStatusSucceeded.Validate())
	assert.NoError(t, enumor.PlanTaskStatusFailed.Validate())
	assert.Error(t, enumor.PlanTaskStatus("invalid").Validate())
}

func newValidBlock(kind enumor.BlockKind) *iacparser.Block {
	cfg := map[string]any{"name": "demo"}
	if kind == enumor.BlockKindImport {
		cfg["import_id"] = "vpc-001"
	}
	return &iacparser.Block{
		BlockID:          "tencentcloud_vpc.main",
		Kind:             kind,
		Plugin:           "tencentcloud",
		PluginInstanceID: "inst-01",
		TypeName:         "tencentcloud_vpc",
		Config:           cfg,
	}
}

func newValidPrior() *iacstate.StateObject {
	return &iacstate.StateObject{
		State:            map[string]any{"id": "vpc-old"},
		Plugin:           "tencentcloud",
		PluginInstanceID: "inst-01",
		Type:             "tencentcloud_vpc",
		Private:          "eyJzY2hlbWFfdmVyc2lvbiI6IjEifQ==",
	}
}

func TestPlanNodeTaskParamValidate(t *testing.T) {
	validCases := []struct {
		name  string
		param *taskserver.PlanNodeTaskParam
	}{
		{
			name: "valid resource with prior",
			param: &taskserver.PlanNodeTaskParam{
				BlockID:      "tencentcloud_vpc.main",
				Kind:         enumor.BlockKindResource,
				DependOn:     []string{"1", "2"},
				Block:        newValidBlock(enumor.BlockKindResource),
				Prior:        newValidPrior(),
				TaskDetailID: "td-1",
			},
		},
		{
			name: "valid orphan node without block",
			param: &taskserver.PlanNodeTaskParam{
				BlockID:      "tencentcloud_vpc.orphan",
				Kind:         enumor.BlockKindResource,
				Prior:        newValidPrior(),
				TaskDetailID: "td-2",
			},
		},
		{
			name: "valid data node",
			param: &taskserver.PlanNodeTaskParam{
				BlockID:      "data.bkcmdb_biz.target",
				Kind:         enumor.BlockKindData,
				Block:        newValidBlock(enumor.BlockKindData),
				TaskDetailID: "td-3",
			},
		},
		{
			name: "valid import node",
			param: &taskserver.PlanNodeTaskParam{
				BlockID:      "import.tencentcloud_vpc.existing",
				Kind:         enumor.BlockKindImport,
				Block:        newValidBlock(enumor.BlockKindImport),
				TaskDetailID: "td-4",
			},
		},
	}

	for _, tc := range validCases {
		t.Run(tc.name, func(t *testing.T) {
			assert.NoError(t, tc.param.Validate())
		})
	}
}

func invalidPlanParamCases() []struct {
	name    string
	param   *taskserver.PlanNodeTaskParam
	keyword string
} {
	return []struct {
		name    string
		param   *taskserver.PlanNodeTaskParam
		keyword string
	}{
		{name: "nil param", param: nil, keyword: "nil"},
		{
			name:    "empty block_id",
			param:   &taskserver.PlanNodeTaskParam{Kind: enumor.BlockKindResource, TaskDetailID: "td-1"},
			keyword: "block_id",
		},
		{
			name:    "invalid kind",
			param:   &taskserver.PlanNodeTaskParam{BlockID: "a.b", Kind: enumor.BlockKind("unknown"), TaskDetailID: "td-1"},
			keyword: "kind",
		},
		{
			name:    "empty task_detail_id",
			param:   &taskserver.PlanNodeTaskParam{BlockID: "a.b", Kind: enumor.BlockKindResource},
			keyword: "task_detail_id",
		},
	}
}

func TestPlanNodeTaskParamValidateInvalid(t *testing.T) {
	for _, tc := range invalidPlanParamCases() {
		t.Run(tc.name, func(t *testing.T) {
			err := tc.param.Validate()
			require.Error(t, err)
			ef := errf.Error(err)
			require.NotNil(t, ef)
			assert.Equal(t, errf.InvalidParameter, ef.Code)
			assert.Contains(t, err.Error(), tc.keyword)
		})
	}
}

func TestApplyNodeTaskParamValidate(t *testing.T) {
	validCases := []struct {
		name  string
		param *taskserver.ApplyNodeTaskParam
	}{
		{
			name: "valid apply create",
			param: &taskserver.ApplyNodeTaskParam{
				BlockID: "tencentcloud_vpc.main", Kind: enumor.BlockKindResource,
				Op: enumor.ApplyOpApply, Block: newValidBlock(enumor.BlockKindResource),
				RepositoryID: "p1", TaskDetailID: "td-1",
			},
		},
		{
			name: "valid apply CBD",
			param: &taskserver.ApplyNodeTaskParam{
				BlockID: "tencentcloud_vpc.main", Kind: enumor.BlockKindResource,
				Op: enumor.ApplyOpApply, DeposedKey: "d_000001a9",
				Block: newValidBlock(enumor.BlockKindResource), Prior: nil,
				RepositoryID: "p1", TaskDetailID: "td-2",
			},
		},
		{
			name: "valid destroy",
			param: &taskserver.ApplyNodeTaskParam{
				BlockID: "tencentcloud_vpc.main", Kind: enumor.BlockKindResource,
				Op: enumor.ApplyOpDestroy, DeposedKey: "d_000001a9",
				Prior: newValidPrior(), RepositoryID: "p1", TaskDetailID: "td-3",
			},
		},
		{
			name: "valid forget",
			param: &taskserver.ApplyNodeTaskParam{
				BlockID: "tencentcloud_vpc.main", Kind: enumor.BlockKindResource,
				Op: enumor.ApplyOpForget, RepositoryID: "p1", TaskDetailID: "td-4",
			},
		},
	}

	for _, tc := range validCases {
		t.Run(tc.name, func(t *testing.T) {
			assert.NoError(t, tc.param.Validate())
		})
	}
}

func invalidApplyParamCases() []struct {
	name    string
	param   *taskserver.ApplyNodeTaskParam
	keyword string
} {
	return []struct {
		name    string
		param   *taskserver.ApplyNodeTaskParam
		keyword string
	}{
		{
			name: "apply with nil block", keyword: "block is required",
			param: &taskserver.ApplyNodeTaskParam{
				BlockID: "tencentcloud_vpc.main", Kind: enumor.BlockKindResource,
				Op: enumor.ApplyOpApply, RepositoryID: "p1", TaskDetailID: "td-1",
			},
		},
		{
			name: "destroy with nil prior", keyword: "prior",
			param: &taskserver.ApplyNodeTaskParam{
				BlockID: "tencentcloud_vpc.main", Kind: enumor.BlockKindResource,
				Op: enumor.ApplyOpDestroy, RepositoryID: "p1", TaskDetailID: "td-1",
			},
		},
		{
			name: "empty repository_id", keyword: "repository_id",
			param: &taskserver.ApplyNodeTaskParam{
				BlockID: "tencentcloud_vpc.main", Kind: enumor.BlockKindResource,
				Op: enumor.ApplyOpForget, TaskDetailID: "td-1",
			},
		},
		{
			name: "empty task_detail_id", keyword: "task_detail_id",
			param: &taskserver.ApplyNodeTaskParam{
				BlockID: "tencentcloud_vpc.main", Kind: enumor.BlockKindResource,
				Op: enumor.ApplyOpForget, RepositoryID: "p1",
			},
		},
		{
			name: "CBD apply with non-nil prior", keyword: "prior must be nil",
			param: &taskserver.ApplyNodeTaskParam{
				BlockID: "tencentcloud_vpc.main", Kind: enumor.BlockKindResource,
				Op: enumor.ApplyOpApply, DeposedKey: "d_0001",
				Block: newValidBlock(enumor.BlockKindResource), Prior: newValidPrior(),
				RepositoryID: "p1", TaskDetailID: "td-1",
			},
		},
	}
}

func TestApplyNodeTaskParamValidateInvalid(t *testing.T) {
	for _, tc := range invalidApplyParamCases() {
		t.Run(tc.name, func(t *testing.T) {
			err := tc.param.Validate()
			require.Error(t, err)
			ef := errf.Error(err)
			require.NotNil(t, ef)
			assert.Equal(t, errf.InvalidParameter, ef.Code)
			assert.Contains(t, err.Error(), tc.keyword)
		})
	}
}

func TestPlanAndApplyTaskResultJSONContracts(t *testing.T) {
	nilDiff := taskserver.PlanTaskResult{
		BlockID: "tencentcloud_vpc.orphan",
		Status:  enumor.PlanTaskStatusSucceeded,
	}
	rawNil, err := json.Marshal(nilDiff)
	require.NoError(t, err)
	assert.NotContains(t, string(rawNil), `"has_diff"`)

	falseDiff := taskserver.PlanTaskResult{
		BlockID: "tencentcloud_vpc.main",
		Status:  enumor.PlanTaskStatusSucceeded,
		HasDiff: cvt.ValToPtr(false),
	}
	rawFalse, err := json.Marshal(falseDiff)
	require.NoError(t, err)
	assert.Contains(t, string(rawFalse), `"has_diff":false`)
	var decodedFalse taskserver.PlanTaskResult
	require.NoError(t, json.Unmarshal(rawFalse, &decodedFalse))
	require.NotNil(t, decodedFalse.HasDiff)
	assert.False(t, cvt.PtrToVal(decodedFalse.HasDiff))

	held := taskserver.ApplyTaskResult{
		ApplyID: "itsm-req-001",
	}
	rawHeld, err := json.Marshal(held)
	require.NoError(t, err)
	var decodedHeld taskserver.ApplyTaskResult
	require.NoError(t, json.Unmarshal(rawHeld, &decodedHeld))
	assert.Equal(t, "itsm-req-001", decodedHeld.ApplyID)

	empty := taskserver.ApplyTaskResult{}
	rawEmpty, err := json.Marshal(empty)
	require.NoError(t, err)
	assert.Equal(t, "{}", string(rawEmpty))
}
