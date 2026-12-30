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

package dataiac

import (
	"encoding/json"
	"fmt"

	"hcm/pkg/api/core"
	coreiac "hcm/pkg/api/core/iac"
	"hcm/pkg/criteria/constant"
	"hcm/pkg/criteria/enumor"
	"hcm/pkg/criteria/validator"
	"hcm/pkg/dal/table/types"
	"hcm/pkg/rest"
	"hcm/pkg/runtime/filter"
)

// IacRunBatchCreateReq 批量创建 iac_run 请求。
type IacRunBatchCreateReq struct {
	Items []IacRunCreateField `json:"items" validate:"required,min=1"`
}

// Validate 校验 IacRunBatchCreateReq。
func (req *IacRunBatchCreateReq) Validate() error {
	if err := validator.Validate.Struct(req); err != nil {
		return err
	}
	if len(req.Items) > constant.BatchOperationMaxLimit {
		return fmt.Errorf("items count exceeds max limit %d", constant.BatchOperationMaxLimit)
	}
	for i := range req.Items {
		if err := req.Items[i].Validate(); err != nil {
			return err
		}
	}
	return nil
}

// IacRunCreateField 单条 iac_run 创建字段。
type IacRunCreateField struct {
	BkBizID               int64           `json:"bk_biz_id" validate:"required,gt=0"`
	RepoID                string          `json:"repo_id" validate:"required,lte=64"`
	SpecID                string          `json:"spec_id" validate:"required,lte=64"`
	SpecVersion           string          `json:"spec_version" validate:"required,lte=64"`
	Mode                  enumor.RunMode  `json:"mode" validate:"required"`
	Phase                 enumor.RunPhase `json:"phase" validate:"required"`
	PlanTaskManagementID  string          `json:"plan_task_mgmt_id" validate:"omitempty,lte=64"`
	ApplyTaskManagementID string          `json:"apply_task_mgmt_id" validate:"omitempty,lte=64"`
	PlanFlowID            string          `json:"plan_flow_id" validate:"omitempty,lte=64"`
	ApplyFlowID           string          `json:"apply_flow_id" validate:"omitempty,lte=64"`
	PlanGraph             types.JsonField `json:"plan_graph,omitempty"`
	PlanResults           types.JsonField `json:"plan_results,omitempty"`
	ApplyGraph            types.JsonField `json:"apply_graph,omitempty"`
	Reason                string          `json:"reason,omitempty"`
}

// Validate 校验 IacRunCreateField。
func (req *IacRunCreateField) Validate() error {
	if err := validator.Validate.Struct(req); err != nil {
		return err
	}
	if err := req.Mode.Validate(); err != nil {
		return err
	}
	if err := req.Phase.Validate(); err != nil {
		return err
	}
	if err := validateRunJSON("plan_graph", req.PlanGraph); err != nil {
		return err
	}
	if err := validateRunJSON("plan_results", req.PlanResults); err != nil {
		return err
	}
	return validateRunJSON("apply_graph", req.ApplyGraph)
}

// IacRunBatchUpdateReq 批量更新 iac_run 请求。
type IacRunBatchUpdateReq struct {
	Items []IacRunUpdateField `json:"items" validate:"required,min=1"`
}

// Validate 校验 IacRunBatchUpdateReq。
func (req *IacRunBatchUpdateReq) Validate() error {
	if err := validator.Validate.Struct(req); err != nil {
		return err
	}
	if len(req.Items) > constant.BatchOperationMaxLimit {
		return fmt.Errorf("items count exceeds max limit %d", constant.BatchOperationMaxLimit)
	}
	for i := range req.Items {
		if err := req.Items[i].Validate(); err != nil {
			return err
		}
	}
	return nil
}

// IacRunUpdateField 单条 iac_run 更新字段。
// bk_biz_id、repo_id、spec_id、spec_version、mode 创建后不可变，不出现在更新请求里。
// 空字符串与空 JsonField 表示跳过更新。
type IacRunUpdateField struct {
	ID                    string          `json:"id" validate:"required,lte=64"`
	Phase                 enumor.RunPhase `json:"phase" validate:"omitempty"`
	PlanFlowID            string          `json:"plan_flow_id" validate:"omitempty,lte=64"`
	ApplyFlowID           string          `json:"apply_flow_id" validate:"omitempty,lte=64"`
	PlanTaskManagementID  string          `json:"plan_task_mgmt_id" validate:"omitempty,lte=64"`
	ApplyTaskManagementID string          `json:"apply_task_mgmt_id" validate:"omitempty,lte=64"`
	PlanGraph             types.JsonField `json:"plan_graph,omitempty"`
	PlanResults           types.JsonField `json:"plan_results,omitempty"`
	ApplyGraph            types.JsonField `json:"apply_graph,omitempty"`
	Reason                *string         `json:"reason"`
}

// Validate 校验 IacRunUpdateField。
func (req *IacRunUpdateField) Validate() error {
	if err := validator.Validate.Struct(req); err != nil {
		return err
	}
	if req.Phase != "" {
		if err := req.Phase.Validate(); err != nil {
			return err
		}
	}
	if err := validateRunJSON("plan_graph", req.PlanGraph); err != nil {
		return err
	}
	if err := validateRunJSON("plan_results", req.PlanResults); err != nil {
		return err
	}
	return validateRunJSON("apply_graph", req.ApplyGraph)
}

func validateRunJSON(name string, raw types.JsonField) error {
	if len(raw) == 0 || raw.IsNull() {
		return nil
	}
	if !json.Valid([]byte(raw)) {
		return fmt.Errorf("%s is invalid json", name)
	}
	return nil
}

// IacRunBatchDeleteReq 批量删除 iac_run 请求。
type IacRunBatchDeleteReq struct {
	Filter *filter.Expression `json:"filter" validate:"required"`
}

// Validate 校验 IacRunBatchDeleteReq。
func (req *IacRunBatchDeleteReq) Validate() error {
	return validator.Validate.Struct(req)
}

// IacRunListReq 列表查询 iac_run 请求。
type IacRunListReq = core.ListReq

// IacRunListResult iac_run 列表结果。
type IacRunListResult = core.ListResultT[coreiac.Run]

// IacRunListResp 列表查询 iac_run 响应。
type IacRunListResp struct {
	rest.BaseResp `json:",inline"`
	Data          *IacRunListResult `json:"data"`
}
