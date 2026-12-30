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

package tableiac

import (
	"encoding/json"
	"errors"

	"hcm/pkg/criteria/enumor"
	"hcm/pkg/criteria/validator"
	"hcm/pkg/dal/table"
	"hcm/pkg/dal/table/types"
	"hcm/pkg/dal/table/utils"
)

// IacRunTableColumns iac_run 表全部列。
var IacRunTableColumns = utils.MergeColumns(nil, IacRunTableColumnDescriptors)

// IacRunTableColumnDescriptors iac_run 表列描述符。
var IacRunTableColumnDescriptors = utils.ColumnDescriptors{
	{Column: "id", NamedC: "id", Type: enumor.String},
	{Column: "bk_biz_id", NamedC: "bk_biz_id", Type: enumor.Numeric},
	{Column: "repo_id", NamedC: "repo_id", Type: enumor.String},
	{Column: "spec_id", NamedC: "spec_id", Type: enumor.String},
	{Column: "spec_version", NamedC: "spec_version", Type: enumor.String},
	{Column: "mode", NamedC: "mode", Type: enumor.String},
	{Column: "phase", NamedC: "phase", Type: enumor.String},
	{Column: "plan_task_mgmt_id", NamedC: "plan_task_mgmt_id", Type: enumor.String},
	{Column: "apply_task_mgmt_id", NamedC: "apply_task_mgmt_id", Type: enumor.String},
	{Column: "plan_flow_id", NamedC: "plan_flow_id", Type: enumor.String},
	{Column: "apply_flow_id", NamedC: "apply_flow_id", Type: enumor.String},
	{Column: "plan_graph", NamedC: "plan_graph", Type: enumor.Json},
	{Column: "plan_results", NamedC: "plan_results", Type: enumor.Json},
	{Column: "apply_graph", NamedC: "apply_graph", Type: enumor.Json},
	{Column: "reason", NamedC: "reason", Type: enumor.String},
	{Column: "creator", NamedC: "creator", Type: enumor.String},
	{Column: "reviser", NamedC: "reviser", Type: enumor.String},
	{Column: "created_at", NamedC: "created_at", Type: enumor.Time},
	{Column: "updated_at", NamedC: "updated_at", Type: enumor.Time},
}

// IacRunTable iac_run 表模型。
// 可空 JSON 快照与 reason 使用指针，未写入时保持 SQL NULL，避免值类型 JsonField 回退成 "{}"。
type IacRunTable struct {
	ID                    string           `db:"id" json:"id" validate:"lte=64"`
	BkBizID               int64            `db:"bk_biz_id" json:"bk_biz_id"`
	RepoID                string           `db:"repo_id" json:"repo_id" validate:"lte=64"`
	SpecID                string           `db:"spec_id" json:"spec_id" validate:"lte=64"`
	SpecVersion           string           `db:"spec_version" json:"spec_version" validate:"lte=64"`
	Mode                  enumor.RunMode   `db:"mode" json:"mode" validate:"lte=32"`
	Phase                 enumor.RunPhase  `db:"phase" json:"phase" validate:"lte=32"`
	PlanTaskManagementID  string           `db:"plan_task_mgmt_id" json:"plan_task_mgmt_id" validate:"lte=64"`
	ApplyTaskManagementID string           `db:"apply_task_mgmt_id" json:"apply_task_mgmt_id" validate:"lte=64"`
	PlanFlowID            string           `db:"plan_flow_id" json:"plan_flow_id" validate:"lte=64"`
	ApplyFlowID           string           `db:"apply_flow_id" json:"apply_flow_id" validate:"lte=64"`
	PlanGraph             *types.JsonField `db:"plan_graph" json:"plan_graph"`
	PlanResults           *types.JsonField `db:"plan_results" json:"plan_results"`
	ApplyGraph            *types.JsonField `db:"apply_graph" json:"apply_graph"`
	Reason                *string          `db:"reason" json:"reason"`
	Creator               string           `db:"creator" json:"creator" validate:"lte=64"`
	Reviser               string           `db:"reviser" json:"reviser" validate:"lte=64"`
	CreatedAt             types.Time       `db:"created_at" json:"created_at" validate:"excluded_unless"`
	UpdatedAt             types.Time       `db:"updated_at" json:"updated_at" validate:"excluded_unless"`
}

// Columns 返回 iac_run 表列定义。
func (t IacRunTable) Columns() *utils.Columns {
	return IacRunTableColumns
}

// ColumnDescriptors 返回 iac_run 表列描述符。
func (t IacRunTable) ColumnDescriptors() utils.ColumnDescriptors {
	return IacRunTableColumnDescriptors
}

// TableName 返回 iac_run 表名。
func (t IacRunTable) TableName() table.Name {
	return table.IacRunTable
}

// InsertValidate 插入前校验 IacRunTable。
func (t IacRunTable) InsertValidate() error {
	if err := validator.Validate.Struct(t); err != nil {
		return err
	}

	if len(t.ID) != 0 {
		return errors.New("id can not be set")
	}

	if t.BkBizID <= 0 {
		return errors.New("bk_biz_id is required")
	}

	if len(t.RepoID) == 0 {
		return errors.New("repo_id is required")
	}

	if len(t.SpecID) == 0 {
		return errors.New("spec_id is required")
	}

	if len(t.SpecVersion) == 0 {
		return errors.New("spec_version is required")
	}

	if err := t.Mode.Validate(); err != nil {
		return err
	}

	if err := t.Phase.Validate(); err != nil {
		return err
	}

	if err := validateRunJSONPtr("plan_graph", t.PlanGraph); err != nil {
		return err
	}
	if err := validateRunJSONPtr("plan_results", t.PlanResults); err != nil {
		return err
	}
	if err := validateRunJSONPtr("apply_graph", t.ApplyGraph); err != nil {
		return err
	}

	if len(t.Creator) == 0 {
		return errors.New("creator is required")
	}

	if len(t.Reviser) == 0 {
		return errors.New("reviser is required")
	}

	return nil
}

// UpdateValidate 更新前校验 IacRunTable。
func (t IacRunTable) UpdateValidate() error {
	if err := validator.Validate.Struct(t); err != nil {
		return err
	}

	if len(t.ID) != 0 {
		return errors.New("id can not update")
	}

	if t.BkBizID != 0 {
		return errors.New("bk_biz_id can not update")
	}

	if len(t.RepoID) != 0 {
		return errors.New("repo_id can not update")
	}

	if len(t.SpecID) != 0 {
		return errors.New("spec_id can not update")
	}

	if len(t.SpecVersion) != 0 {
		return errors.New("spec_version can not update")
	}

	if len(t.Mode) != 0 {
		return errors.New("mode can not update")
	}

	if len(t.Creator) != 0 {
		return errors.New("creator can not update")
	}

	if len(t.Phase) != 0 {
		if err := t.Phase.Validate(); err != nil {
			return err
		}
	}

	if err := validateRunJSONPtr("plan_graph", t.PlanGraph); err != nil {
		return err
	}
	if err := validateRunJSONPtr("plan_results", t.PlanResults); err != nil {
		return err
	}
	if err := validateRunJSONPtr("apply_graph", t.ApplyGraph); err != nil {
		return err
	}

	if len(t.Reviser) == 0 {
		return errors.New("reviser is required")
	}

	return nil
}

func validateRunJSONPtr(name string, value *types.JsonField) error {
	if value == nil || value.IsNull() || len(*value) == 0 {
		return nil
	}
	if !json.Valid([]byte(*value)) {
		return errors.New(name + " is invalid json")
	}
	return nil
}
