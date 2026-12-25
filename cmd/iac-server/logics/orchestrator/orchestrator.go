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

// Package orchestrator defines the in-process IaC DAG orchestrator invoked by the scheduler.
package orchestrator

import (
	"hcm/pkg/criteria/enumor"
	"hcm/pkg/criteria/validator"
	"hcm/pkg/iacparser"
	"hcm/pkg/kit"
)

// Interface defines the IaC DAG orchestrator.
// Later tasks provide the concrete implementation and wire it into iac-server service capability.
type Interface interface {
	// Execute starts an orchestration run for parsed HCL blocks.
	Execute(kt *kit.Kit, req *ExecuteReq) (*ExecuteResp, error)
}

// ExecuteReq is the input passed by the scheduler after HCL is parsed into blocks.
type ExecuteReq struct {
	BkBizID      int64              `json:"bk_biz_id" validate:"required,gt=0"`
	RepositoryID string             `json:"repository_id" validate:"required,lte=64"`
	SpecID       string             `json:"spec_id" validate:"required,lte=64"`
	SpecVersion  string             `json:"spec_version" validate:"required"`
	Mode         enumor.RunMode     `json:"mode" validate:"required"`
	Blocks       []*iacparser.Block `json:"blocks"`
}

// Validate checks the fields the scheduler must pass.
func (req *ExecuteReq) Validate() error {
	if err := validator.Validate.Struct(req); err != nil {
		return err
	}
	return req.Mode.Validate()
}

// ExecuteResp is the accepted run returned by Execute.
type ExecuteResp struct {
	RunID                string          `json:"run_id"`
	Phase                enumor.RunPhase `json:"phase"`
	PlanTaskManagementID string          `json:"plan_task_mgmt_id,omitempty"`
	PlanFlowID           string          `json:"plan_flow_id,omitempty"`
}
