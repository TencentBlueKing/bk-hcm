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

package iac

import (
	"encoding/json"
	"fmt"
	"net/http"
	"reflect"

	"hcm/pkg/api/core"
	coreiac "hcm/pkg/api/core/iac"
	dataiac "hcm/pkg/api/data-service/iac"
	"hcm/pkg/criteria/errf"
	"hcm/pkg/dal/dao/orm"
	"hcm/pkg/dal/dao/tools"
	"hcm/pkg/dal/dao/types"
	tableiac "hcm/pkg/dal/table/iac"
	tabletypes "hcm/pkg/dal/table/types"
	"hcm/pkg/logs"
	"hcm/pkg/rest"
	"hcm/pkg/tools/converter"

	"github.com/jmoiron/sqlx"
)

func (svc *service) initIacRunRoutes(h *rest.Handler) {
	h.Add("CreateIacRuns", http.MethodPost, "/iac_runs/create", svc.CreateIacRuns)
	h.Add("UpdateIacRuns", http.MethodPatch, "/iac_runs/update", svc.UpdateIacRuns)
	h.Add("ListIacRuns", http.MethodPost, "/iac_runs/list", svc.ListIacRuns)
	h.Add("DeleteIacRuns", http.MethodDelete, "/iac_runs/delete", svc.DeleteIacRuns)
}

// CreateIacRuns 批量创建 iac_run 记录。未传或显式为 null 的快照列，以及空 reason，写入 SQL NULL。
func (svc *service) CreateIacRuns(cts *rest.Contexts) (any, error) {
	req := new(dataiac.IacRunBatchCreateReq)
	if err := cts.DecodeInto(req); err != nil {
		logs.Errorf("create iac run decode request failed, err: %v, rid: %s", err, cts.Kit.Rid)
		return nil, errf.NewFromErr(errf.DecodeRequestFailed, err)
	}
	if err := req.Validate(); err != nil {
		logs.Errorf("create iac run validate request failed, err: %v, rid: %s", err, cts.Kit.Rid)
		return nil, errf.NewFromErr(errf.InvalidParameter, err)
	}

	models := make([]tableiac.IacRunTable, 0, len(req.Items))
	for _, item := range req.Items {
		models = append(models, tableiac.IacRunTable{
			BkBizID:               item.BkBizID,
			RepoID:                item.RepoID,
			SpecID:                item.SpecID,
			SpecVersion:           item.SpecVersion,
			Mode:                  item.Mode,
			Phase:                 item.Phase,
			PlanTaskManagementID:  item.PlanTaskManagementID,
			ApplyTaskManagementID: item.ApplyTaskManagementID,
			PlanFlowID:            item.PlanFlowID,
			ApplyFlowID:           item.ApplyFlowID,
			PlanGraph:             createRunJSON(item.PlanGraph),
			PlanResults:           createRunJSON(item.PlanResults),
			ApplyGraph:            createRunJSON(item.ApplyGraph),
			Reason:                converter.StrNilPtr(item.Reason),
			Creator:               cts.Kit.User,
			Reviser:               cts.Kit.User,
		})
	}

	createdIDs, err := svc.dao.Txn().AutoTxn(cts.Kit, func(txn *sqlx.Tx, opt *orm.TxnOption) (any, error) {
		ids, err := svc.dao.IacRun().BatchCreateWithTx(cts.Kit, txn, models)
		if err != nil {
			logs.Errorf("create iac run in db failed, err: %v, rid: %s", err, cts.Kit.Rid)
			return nil, err
		}
		return ids, nil
	})
	if err != nil {
		logs.Errorf("create iac run transaction failed, err: %v, rid: %s", err, cts.Kit.Rid)
		return nil, errf.NewFromErr(errf.Aborted, err)
	}

	ids, ok := createdIDs.([]string)
	if !ok {
		return nil, fmt.Errorf("create iac run return ids type is not []string: %v",
			reflect.TypeOf(createdIDs).String())
	}

	return &core.BatchCreateResult{IDs: ids}, nil
}

// UpdateIacRuns 按 id 增量更新 iac_run 检查点。
func (svc *service) UpdateIacRuns(cts *rest.Contexts) (any, error) {
	req := new(dataiac.IacRunBatchUpdateReq)
	if err := cts.DecodeInto(req); err != nil {
		logs.Errorf("update iac run decode request failed, err: %v, rid: %s", err, cts.Kit.Rid)
		return nil, errf.NewFromErr(errf.DecodeRequestFailed, err)
	}
	if err := req.Validate(); err != nil {
		logs.Errorf("update iac run validate request failed, err: %v, rid: %s", err, cts.Kit.Rid)
		return nil, errf.NewFromErr(errf.InvalidParameter, err)
	}

	_, err := svc.dao.Txn().AutoTxn(cts.Kit, func(txn *sqlx.Tx, opt *orm.TxnOption) (any, error) {
		for _, item := range req.Items {
			model := &tableiac.IacRunTable{
				Phase:                 item.Phase,
				PlanFlowID:            item.PlanFlowID,
				ApplyFlowID:           item.ApplyFlowID,
				PlanTaskManagementID:  item.PlanTaskManagementID,
				ApplyTaskManagementID: item.ApplyTaskManagementID,
				PlanGraph:             converter.ValToNilPtr(item.PlanGraph),
				PlanResults:           converter.ValToNilPtr(item.PlanResults),
				ApplyGraph:            converter.ValToNilPtr(item.ApplyGraph),
				Reason:                item.Reason,
				Reviser:               cts.Kit.User,
			}
			if err := svc.dao.IacRun().UpdateWithTx(cts.Kit, txn, tools.EqualExpression("id", item.ID),
				model); err != nil {
				logs.Errorf("update iac run in db failed, id: %s, err: %v, rid: %s", item.ID, err, cts.Kit.Rid)
				return nil, err
			}
		}
		return nil, nil
	})
	if err != nil {
		logs.Errorf("update iac run transaction failed, err: %v, rid: %s", err, cts.Kit.Rid)
		return nil, errf.NewFromErr(errf.Aborted, err)
	}

	return nil, nil
}

// DeleteIacRuns 按过滤条件删除 iac_run 记录。
func (svc *service) DeleteIacRuns(cts *rest.Contexts) (any, error) {
	req := new(dataiac.IacRunBatchDeleteReq)
	if err := cts.DecodeInto(req); err != nil {
		logs.Errorf("delete iac run decode request failed, err: %v, rid: %s", err, cts.Kit.Rid)
		return nil, errf.NewFromErr(errf.DecodeRequestFailed, err)
	}
	if err := req.Validate(); err != nil {
		logs.Errorf("delete iac run validate request failed, err: %v, rid: %s", err, cts.Kit.Rid)
		return nil, errf.NewFromErr(errf.InvalidParameter, err)
	}

	_, err := svc.dao.Txn().AutoTxn(cts.Kit, func(txn *sqlx.Tx, opt *orm.TxnOption) (any, error) {
		if err := svc.dao.IacRun().DeleteWithTx(cts.Kit, txn, req.Filter); err != nil {
			logs.Errorf("delete iac run in db failed, err: %v, rid: %s", err, cts.Kit.Rid)
			return nil, err
		}
		return nil, nil
	})
	if err != nil {
		logs.Errorf("delete iac run transaction failed, err: %v, rid: %s", err, cts.Kit.Rid)
		return nil, errf.NewFromErr(errf.Aborted, err)
	}

	return nil, nil
}

// ListIacRuns 列表查询 iac_run 记录。
func (svc *service) ListIacRuns(cts *rest.Contexts) (any, error) {
	req := new(dataiac.IacRunListReq)
	if err := cts.DecodeInto(req); err != nil {
		logs.Errorf("list iac run decode request failed, err: %v, rid: %s", err, cts.Kit.Rid)
		return nil, errf.NewFromErr(errf.DecodeRequestFailed, err)
	}
	if err := req.Validate(); err != nil {
		logs.Errorf("list iac run validate request failed, err: %v, rid: %s", err, cts.Kit.Rid)
		return nil, errf.NewFromErr(errf.InvalidParameter, err)
	}

	res, err := svc.dao.IacRun().List(cts.Kit, &types.ListOption{
		Fields: req.Fields,
		Filter: req.Filter,
		Page:   req.Page,
	})
	if err != nil {
		logs.Errorf("list iac run failed, err: %v, rid: %s", err, cts.Kit.Rid)
		return nil, errf.NewFromErr(errf.Aborted, err)
	}

	if req.Page.Count {
		return &dataiac.IacRunListResult{Count: res.Count}, nil
	}

	details := make([]coreiac.Run, 0, len(res.Details))
	for i := range res.Details {
		details = append(details, convertTableToIacRun(&res.Details[i]))
	}

	return &dataiac.IacRunListResult{Details: details}, nil
}

func convertTableToIacRun(row *tableiac.IacRunTable) coreiac.Run {
	return coreiac.Run{
		ID:                    row.ID,
		BkBizID:               row.BkBizID,
		RepoID:                row.RepoID,
		SpecID:                row.SpecID,
		SpecVersion:           row.SpecVersion,
		PlanTaskManagementID:  row.PlanTaskManagementID,
		ApplyTaskManagementID: row.ApplyTaskManagementID,
		Mode:                  row.Mode,
		Phase:                 row.Phase,
		PlanFlowID:            row.PlanFlowID,
		ApplyFlowID:           row.ApplyFlowID,
		PlanGraph:             jsonFieldToRaw(row.PlanGraph),
		PlanResults:           jsonFieldToRaw(row.PlanResults),
		ApplyGraph:            jsonFieldToRaw(row.ApplyGraph),
		Reason:                converter.PtrToVal(row.Reason),
		Revision: core.Revision{
			Creator:   row.Creator,
			Reviser:   row.Reviser,
			CreatedAt: row.CreatedAt.String(),
			UpdatedAt: row.UpdatedAt.String(),
		},
	}
}

func createRunJSON(raw tabletypes.JsonField) *tabletypes.JsonField {
	if len(raw) == 0 || raw.IsNull() {
		return nil
	}
	return &raw
}

func jsonFieldToRaw(value *tabletypes.JsonField) json.RawMessage {
	if value == nil || len(*value) == 0 || value.IsNull() {
		return nil
	}
	return json.RawMessage(*value)
}
