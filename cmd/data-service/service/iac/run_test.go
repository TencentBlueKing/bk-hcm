/*
 * TencentBlueKing is pleased to support the open source community by making
 * 蓝鲸智云 - 混合云管理平台 (BlueKing - Hybrid Cloud Management System) available.
 * Copyright (C) 2022 THL A29 Limited,
 * a Tencent company. All rights reserved.
 * Licensed under the MIT License (the "License");
 * you may not use this file except in compliance with the License.
 * You may obtain a copy of the License at http://opensource.org/licenses/MIT
 * Unless required by applicable law or agreed to in writing,
 * software distributed under the License is distributed on an "AS IS" BASIS,
 * WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
 * See the License for the specific language governing permissions and limitations under the License.
 *
 * We undertake not to change the open source license (MIT license) applicable
 *
 * to the current version of the project delivered to anyone in the future.
 */

package iac

import (
	"encoding/json"
	"testing"

	dataiac "hcm/pkg/api/data-service/iac"
	"hcm/pkg/criteria/constant"
	"hcm/pkg/criteria/enumor"
	tableiac "hcm/pkg/dal/table/iac"
	tabletypes "hcm/pkg/dal/table/types"
)

func TestConvertTableToIacRun_NullAndNonNullJSON(t *testing.T) {
	nullRow := &tableiac.IacRunTable{
		ID:                   "run-1",
		BkBizID:              213,
		RepoID:               "repo-1",
		SpecID:               "spec-1",
		SpecVersion:          "v1",
		Mode:                 enumor.RunModePlanAndApply,
		Phase:                enumor.RunPhasePlanBuilding,
		PlanTaskManagementID: "task-1",
	}
	got := convertTableToIacRun(nullRow)
	if got.PlanGraph != nil || got.PlanResults != nil || got.ApplyGraph != nil {
		t.Fatalf("SQL NULL snapshots must stay nil, got %#v", got)
	}
	if got.Reason != "" || got.PlanTaskManagementID != "task-1" || got.ApplyFlowID != "" {
		t.Fatalf("unexpected string mapping: %#v", got)
	}
	raw, err := json.Marshal(got)
	if err != nil {
		t.Fatalf("marshal failed: %v", err)
	}
	var payload map[string]any
	if err = json.Unmarshal(raw, &payload); err != nil {
		t.Fatalf("unmarshal failed: %v", err)
	}
	if payload["plan_graph"] != nil || payload["apply_graph"] != nil || payload["plan_results"] != nil {
		t.Fatalf("expected JSON null snapshots, got %#v", payload)
	}

	graph := tabletypes.JsonField(`[{"id":"1"}]`)
	nonNull := convertTableToIacRun(&tableiac.IacRunTable{
		ID:          "run-2",
		BkBizID:     213,
		RepoID:      "repo-1",
		SpecVersion: "v1",
		Mode:        enumor.RunModePlanOnly,
		Phase:       enumor.RunPhasePlanRunning,
		PlanGraph:   &graph,
	})
	if string(nonNull.PlanGraph) != `[{"id":"1"}]` {
		t.Fatalf("expected plan graph payload, got %s", nonNull.PlanGraph)
	}
	if nonNull.ApplyGraph != nil {
		t.Fatalf("expected apply graph to stay nil, got %s", nonNull.ApplyGraph)
	}
}

func TestRunRequestValidate(t *testing.T) {
	valid := dataiac.IacRunCreateField{
		BkBizID:     213,
		RepoID:      "repo-1",
		SpecID:      "spec-1",
		SpecVersion: "v1",
		Mode:        enumor.RunModePlanAndApply,
		Phase:       enumor.RunPhasePlanBuilding,
	}
	if err := (&dataiac.IacRunBatchCreateReq{Items: []dataiac.IacRunCreateField{valid}}).Validate(); err != nil {
		t.Fatalf("expected valid create, got %v", err)
	}

	badBiz := valid
	badBiz.BkBizID = 0
	if err := (&dataiac.IacRunBatchCreateReq{Items: []dataiac.IacRunCreateField{badBiz}}).Validate(); err == nil {
		t.Fatal("expected bk_biz_id=0 to fail")
	}

	badMode := valid
	badMode.Mode = "draft"
	if err := (&dataiac.IacRunBatchCreateReq{Items: []dataiac.IacRunCreateField{badMode}}).Validate(); err == nil {
		t.Fatal("expected invalid mode to fail")
	}

	badPhase := valid
	badPhase.Phase = "draft"
	if err := (&dataiac.IacRunBatchCreateReq{Items: []dataiac.IacRunCreateField{badPhase}}).Validate(); err == nil {
		t.Fatal("expected invalid phase to fail")
	}

	badJSON := valid
	badJSON.PlanGraph = `{`
	if err := (&dataiac.IacRunBatchCreateReq{Items: []dataiac.IacRunCreateField{badJSON}}).Validate(); err == nil {
		t.Fatal("expected invalid plan_graph to fail")
	}

	tooMany := make([]dataiac.IacRunCreateField, constant.BatchOperationMaxLimit+1)
	for i := range tooMany {
		tooMany[i] = valid
	}
	if err := (&dataiac.IacRunBatchCreateReq{Items: tooMany}).Validate(); err == nil {
		t.Fatal("expected batch limit to fail")
	}

	empty := ""
	if err := (&dataiac.IacRunBatchUpdateReq{Items: []dataiac.IacRunUpdateField{{
		ID:     "1",
		Reason: &empty,
	}}}).Validate(); err != nil {
		t.Fatalf("expected empty-string reason to be valid, got %v", err)
	}
}
