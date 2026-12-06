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

package orchestrator_test

import (
	"strings"
	"testing"

	"hcm/cmd/iac-server/logics/orchestrator"
	"hcm/pkg/criteria/enumor"
	"hcm/pkg/iacparser"
	"hcm/pkg/kit"

	"github.com/stretchr/testify/require"
)

type stubOrchestrator struct{}

func (stubOrchestrator) Execute(kt *kit.Kit, req *orchestrator.ExecuteReq) (*orchestrator.ExecuteResp, error) {
	return &orchestrator.ExecuteResp{}, nil
}

func TestInterfaceAssignable(t *testing.T) {
	var _ orchestrator.Interface = stubOrchestrator{}
}

func TestExecuteReqValidate(t *testing.T) {
	req := &orchestrator.ExecuteReq{
		BkBizID:      100,
		RepositoryID: "repo-1",
		SpecID:       "spec-1",
		SpecVersion:  "v1",
		Mode:         enumor.RunModePlanOnly,
		Blocks:       []*iacparser.Block{{BlockID: "tencentcloud_vpc.main"}},
	}
	require.NoError(t, req.Validate())

	// Empty blocks is valid (e.g. orphan cleanup run).
	require.NoError(t, (&orchestrator.ExecuteReq{
		BkBizID:      100,
		RepositoryID: "repo-1",
		SpecID:       "spec-1",
		SpecVersion:  "v1",
		Mode:         enumor.RunModePlanAndApply,
	}).Validate())

	var nilReq *orchestrator.ExecuteReq
	require.Error(t, nilReq.Validate())

	req.BkBizID = 0
	require.Error(t, req.Validate())
	require.Error(t, (&orchestrator.ExecuteReq{
		BkBizID:     100,
		SpecID:      "spec-1",
		SpecVersion: "v1",
		Mode:        enumor.RunModePlanOnly,
	}).Validate())
	require.Error(t, (&orchestrator.ExecuteReq{
		BkBizID:      100,
		RepositoryID: "repo-1",
		SpecVersion:  "v1",
		Mode:         enumor.RunModePlanOnly,
	}).Validate())
	require.Error(t, (&orchestrator.ExecuteReq{
		BkBizID:      100,
		RepositoryID: "repo-1",
		SpecID:       strings.Repeat("s", 65),
		SpecVersion:  "v1",
		Mode:         enumor.RunModePlanOnly,
	}).Validate())
	require.Error(t, (&orchestrator.ExecuteReq{
		BkBizID:      100,
		RepositoryID: "repo-1",
		SpecID:       "spec-1",
		Mode:         enumor.RunModePlanOnly,
	}).Validate())
	require.Error(t, (&orchestrator.ExecuteReq{
		BkBizID:      100,
		RepositoryID: "repo-1",
		SpecID:       "spec-1",
		SpecVersion:  "v1",
		Mode:         enumor.RunMode("invalid_mode"),
	}).Validate())
}
