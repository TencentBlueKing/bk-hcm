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

// Package state 提供 iac-server 受管资源状态的摘要列表、脱敏详情查询与删除接口。
package state

import (
	"encoding/json"
	"fmt"
	"net/http"
	"sort"

	logicstate "hcm/cmd/iac-server/logics/state"
	"hcm/cmd/iac-server/service/capability"
	"hcm/pkg/api/core"
	coreiac "hcm/pkg/api/core/iac"
	dataiac "hcm/pkg/api/data-service/iac"
	iacproto "hcm/pkg/api/iac-server"
	"hcm/pkg/client"
	"hcm/pkg/criteria/constant"
	"hcm/pkg/criteria/enumor"
	"hcm/pkg/criteria/errf"
	"hcm/pkg/dal/dao/tools"
	"hcm/pkg/iac/iacstate"
	"hcm/pkg/iam/auth"
	"hcm/pkg/iam/meta"
	"hcm/pkg/kit"
	"hcm/pkg/logs"
	"hcm/pkg/rest"
	"hcm/pkg/runtime/filter"

	tfjson "github.com/hashicorp/terraform-json"
)

type service struct {
	client     *client.ClientSet
	authorizer auth.Authorizer
}

// InitService 初始化并注册受管资源状态查询与删除路由。
func InitService(cap *capability.Capability) {
	svc := &service{
		client:     cap.ApiClient,
		authorizer: cap.Authorizer,
	}

	h := rest.NewHandler()
	h.Add("ListState", http.MethodPost, "/repository/{repository_id}/state/list", svc.ListState)
	h.Add("GetState", http.MethodGet, "/repository/{repository_id}/state/{state_id}", svc.GetState)
	h.Add("DeleteState", http.MethodDelete, "/repository/{repository_id}/state", svc.DeleteState)
	h.Load(cap.WebService)
}

// ListState 分页查询指定仓库下已生效受管资源的状态摘要列表，不返回敏感属性载荷。
func (svc *service) ListState(cts *rest.Contexts) (any, error) {
	repositoryID := cts.PathParameter("repository_id").String()
	if len(repositoryID) == 0 {
		return nil, errf.New(errf.InvalidParameter, "repository_id is required")
	}

	req := new(iacproto.ListStateReq)
	if err := cts.DecodeInto(req); err != nil {
		logs.Errorf("list iac state decode request failed, err: %v, rid: %s", err, cts.Kit.Rid)
		return nil, errf.NewFromErr(errf.DecodeRequestFailed, err)
	}
	if err := req.Validate(); err != nil {
		logs.Errorf("list iac state validate request failed, err: %v, rid: %s", err, cts.Kit.Rid)
		return nil, errf.NewFromErr(errf.InvalidParameter, err)
	}
	if err := req.Page.Validate(core.NewDefaultPageOption()); err != nil {
		logs.Errorf("list iac state validate page failed, err: %v, rid: %s", err, cts.Kit.Rid)
		return nil, errf.NewFromErr(errf.InvalidParameter, err)
	}

	if err := svc.ensureRepositoryExists(cts.Kit, repositoryID); err != nil {
		return nil, err
	}

	baseRules := []filter.RuleFactory{
		tools.RuleEqual("repository_id", repositoryID),
		tools.RuleEqual("import_from_spec_id", ""),
	}
	expr, err := mergeFilterExpr(baseRules, req.Filter)
	if err != nil {
		logs.Errorf("merge list iac state filter failed, err: %v, rid: %s", err, cts.Kit.Rid)
		return nil, errf.NewFromErr(errf.InvalidParameter, err)
	}

	res, err := svc.client.DataService().Global.IacState.List(cts.Kit, &dataiac.IacStateListReq{
		Filter: expr,
		Page:   req.Page,
	})
	if err != nil {
		logs.Errorf("list iac state from data-service failed, repository_id: %s, err: %v, rid: %s",
			repositoryID, err, cts.Kit.Rid)
		return nil, errf.NewFromErr(errf.Aborted, err)
	}

	if req.Page.Count {
		return &iacproto.ListStateResp{Count: res.Count}, nil
	}

	details := make([]iacproto.StateListItem, 0, len(res.Details))
	for i := range res.Details {
		item, buildErr := buildStateListItem(&res.Details[i])
		if buildErr != nil {
			logs.Errorf("build state list item failed, id: %s, err: %v, rid: %s",
				res.Details[i].ID, buildErr, cts.Kit.Rid)
			return nil, errf.NewFromErr(errf.Aborted, buildErr)
		}
		details = append(details, item)
	}

	return &iacproto.ListStateResp{Details: details}, nil
}

// GetState 查询指定仓库下单条已生效受管资源状态的脱敏详情。
func (svc *service) GetState(cts *rest.Contexts) (any, error) {
	repositoryID := cts.PathParameter("repository_id").String()
	stateID := cts.PathParameter("state_id").String()
	if len(repositoryID) == 0 || len(stateID) == 0 {
		return nil, errf.New(errf.InvalidParameter, "repository_id and state_id are required")
	}

	if err := svc.ensureRepositoryExists(cts.Kit, repositoryID); err != nil {
		return nil, err
	}

	row, err := svc.loadEffectiveState(cts.Kit, repositoryID, stateID)
	if err != nil {
		return nil, err
	}

	currentObj, deposedMap, err := decodeStateRowObjects(row)
	if err != nil {
		logs.Errorf("decode iac state objects failed, state_id: %s, err: %v, rid: %s",
			stateID, err, cts.Kit.Rid)
		return nil, errf.NewFromErr(errf.Aborted, err)
	}

	maskedCurrent, maskedDeposed, err := svc.maskStateObjects(cts.Kit, row.Kind, stateID, currentObj, deposedMap)
	if err != nil {
		return nil, err
	}

	return buildGetStateResp(row, maskedCurrent, maskedDeposed), nil
}

// loadEffectiveState 查询指定仓库下已生效的单条状态，导入暂存态不在查询范围内。
func (svc *service) loadEffectiveState(kt *kit.Kit, repositoryID, stateID string) (*coreiac.IacState, error) {
	expr := tools.ExpressionAnd(tools.RuleEqual("id", stateID), tools.RuleEqual("repository_id", repositoryID),
		tools.RuleEqual("import_from_spec_id", ""))
	res, err := svc.client.DataService().Global.IacState.List(kt, &dataiac.IacStateListReq{
		Filter: expr,
		Page:   &core.BasePage{Start: 0, Limit: 1},
	})
	if err != nil {
		logs.Errorf("get iac state from data-service failed, repository_id: %s, state_id: %s, err: %v, rid: %s",
			repositoryID, stateID, err, kt.Rid)
		return nil, errf.NewFromErr(errf.Aborted, err)
	}
	if res == nil || len(res.Details) == 0 {
		return nil, errf.Newf(errf.RecordNotFound, "iac state %s not found", stateID)
	}
	return &res.Details[0], nil
}

// maskStateObjects 按 SchemaBlock 脱敏 current 与 deposed。
// 同一次调用内复用相同 (kind, plugin, type) 的 SchemaBlock，避免重复跨服务查询，不做跨请求缓存。
func (svc *service) maskStateObjects(kt *kit.Kit, kind enumor.IacStateKind, stateID string,
	currentObj *iacstate.StateObject, deposedMap map[string]*iacstate.StateObject) (
	*iacproto.MaskedStateObject, map[string]*iacproto.MaskedStateObject, error) {

	blocks := make(map[string]*tfjson.SchemaBlock)
	maskedCurrent, err := svc.maskCurrentState(kt, kind, stateID, currentObj, blocks)
	if err != nil {
		return nil, nil, err
	}
	maskedDeposed, err := svc.maskDeposedStates(kt, kind, stateID, deposedMap, blocks)
	if err != nil {
		return nil, nil, err
	}
	return maskedCurrent, maskedDeposed, nil
}

// maskCurrentState 脱敏当前生效状态。current 为空时返回 nil。
func (svc *service) maskCurrentState(kt *kit.Kit, kind enumor.IacStateKind, stateID string,
	currentObj *iacstate.StateObject, blocks map[string]*tfjson.SchemaBlock) (
	*iacproto.MaskedStateObject, error) {

	if currentObj == nil {
		return nil, nil
	}

	block, err := svc.resolveSchemaBlock(kt, kind, currentObj, blocks)
	if err != nil {
		logs.Errorf("resolve schema block for current state failed, state_id: %s, err: %v, rid: %s",
			stateID, err, kt.Rid)
		return nil, err
	}
	return logicstate.MaskStateObject(currentObj, block)
}

// maskDeposedStates 脱敏已废弃状态。跳过空对象。
func (svc *service) maskDeposedStates(kt *kit.Kit, kind enumor.IacStateKind, stateID string,
	deposedMap map[string]*iacstate.StateObject, blocks map[string]*tfjson.SchemaBlock) (
	map[string]*iacproto.MaskedStateObject, error) {

	maskedDeposed := make(map[string]*iacproto.MaskedStateObject, len(deposedMap))
	for depKey, depObj := range deposedMap {
		if depObj == nil {
			continue
		}
		block, err := svc.resolveSchemaBlock(kt, kind, depObj, blocks)
		if err != nil {
			logs.Errorf("resolve schema block for deposed state failed, state_id: %s, "+
				"deposed_key: %s, err: %v, rid: %s", stateID, depKey, err, kt.Rid)
			return nil, err
		}
		masked, maskErr := logicstate.MaskStateObject(depObj, block)
		if maskErr != nil {
			return nil, maskErr
		}
		maskedDeposed[depKey] = masked
	}
	return maskedDeposed, nil
}

// resolveSchemaBlock 获取状态对象对应的 SchemaBlock，命中 blocks 时直接返回已解析结果。
func (svc *service) resolveSchemaBlock(kt *kit.Kit, kind enumor.IacStateKind, obj *iacstate.StateObject,
	blocks map[string]*tfjson.SchemaBlock) (
	*tfjson.SchemaBlock, error) {

	key := fmt.Sprintf("%s|%s|%s", kind, obj.Plugin, obj.Type)
	if block, ok := blocks[key]; ok {
		return block, nil
	}
	block, err := svc.getSchemaBlock(kt, kind, obj.Plugin, obj.Type)
	if err != nil {
		return nil, err
	}
	blocks[key] = block
	return block, nil
}

func buildGetStateResp(row *coreiac.IacState, current *iacproto.MaskedStateObject,
	deposed map[string]*iacproto.MaskedStateObject) *iacproto.GetStateResp {

	var createdAt, updatedAt string
	if row.Revision != nil {
		createdAt = row.Revision.CreatedAt
		updatedAt = row.Revision.UpdatedAt
	}

	return &iacproto.GetStateResp{
		ID:           row.ID,
		RepositoryID: row.RepositoryID,
		BlockID:      row.BlockID,
		Kind:         row.Kind,
		Current:      current,
		Deposed:      deposed,
		LastFlowID:   row.LastFlowID,
		CreatedAt:    createdAt,
		UpdatedAt:    updatedAt,
	}
}

// DeleteState 删除指定仓库下的全部受管资源状态，包括导入暂存态。
// 先按仓库所属业务校验 IaaS 资源删除权限；只按 repository_id 删除，不影响其他仓库。
func (svc *service) DeleteState(cts *rest.Contexts) (any, error) {
	repositoryID := cts.PathParameter("repository_id").String()
	if len(repositoryID) == 0 {
		return nil, errf.New(errf.InvalidParameter, "repository_id is required")
	}

	repo, err := svc.loadRepository(cts.Kit, repositoryID)
	if err != nil {
		return nil, err
	}
	if err = svc.authorizeRepositoryDelete(cts.Kit, repo); err != nil {
		return nil, err
	}

	if err = svc.client.DataService().Global.IacState.BatchDelete(cts.Kit, &dataiac.IacStateBatchDeleteReq{
		Filter: tools.EqualExpression("repository_id", repositoryID),
	}); err != nil {
		logs.Errorf("delete iac state by repository failed, repository_id: %s, err: %v, rid: %s",
			repositoryID, err, cts.Kit.Rid)
		return nil, errf.NewFromErr(errf.Aborted, err)
	}

	logs.Infof("delete iac state by repository success, repository_id: %s, rid: %s", repositoryID, cts.Kit.Rid)
	return nil, nil
}

// authorizeRepositoryDelete 按仓库所属业务校验 IaaS 资源删除权限。
func (svc *service) authorizeRepositoryDelete(kt *kit.Kit, repo *coreiac.IacRepository) error {
	if repo == nil || repo.BkBizID <= 0 {
		return errf.New(errf.InvalidParameter, "iac repository bk_biz_id is required")
	}

	// TODO: 未来确定鉴权方案后需要调整
	authRes := meta.ResourceAttribute{
		Basic: &meta.Basic{Type: meta.Biz, Action: meta.Delete},
		BizID: repo.BkBizID,
	}
	if err := svc.authorizer.AuthorizeWithPerm(kt, authRes); err != nil {
		logs.Errorf("authorize delete iac state failed, repository_id: %s, bk_biz_id: %d, err: %v, rid: %s",
			repo.ID, repo.BkBizID, err, kt.Rid)
		return err
	}
	return nil
}

func (svc *service) loadRepository(kt *kit.Kit, repositoryID string) (*coreiac.IacRepository, error) {
	res, err := svc.client.DataService().Global.IacRepository.List(kt, &dataiac.IacRepositoryListReq{
		Filter: tools.EqualExpression("id", repositoryID),
		Page:   &core.BasePage{Start: 0, Limit: 1},
	})
	if err != nil {
		logs.Errorf("get iac repository failed, repository_id: %s, err: %v, rid: %s", repositoryID, err, kt.Rid)
		return nil, errf.NewFromErr(errf.Aborted, err)
	}
	if res == nil || len(res.Details) == 0 {
		return nil, errf.Newf(errf.RecordNotFound, "iac repository %s not found", repositoryID)
	}
	return &res.Details[0], nil
}

func (svc *service) ensureRepositoryExists(kt *kit.Kit, repositoryID string) error {
	res, err := svc.client.DataService().Global.IacRepository.List(kt, &dataiac.IacRepositoryListReq{
		Filter: tools.EqualExpression("id", repositoryID),
		Page:   core.NewCountPage(),
	})
	if err != nil {
		logs.Errorf("check iac repository exists failed, repository_id: %s, err: %v, rid: %s",
			repositoryID, err, kt.Rid)
		return errf.NewFromErr(errf.Aborted, err)
	}
	if res == nil || res.Count == 0 {
		return errf.Newf(errf.RecordNotFound, "iac repository %s not found", repositoryID)
	}
	return nil
}

func mergeFilterExpr(baseRules []filter.RuleFactory, userFilter *filter.Expression) (*filter.Expression, error) {
	if userFilter == nil || len(userFilter.Rules) == 0 {
		return &filter.Expression{
			Op:    filter.And,
			Rules: baseRules,
		}, nil
	}
	rules := make([]filter.RuleFactory, 0, len(baseRules)+1)
	rules = append(rules, baseRules...)
	rules = append(rules, userFilter)
	return &filter.Expression{
		Op:    filter.And,
		Rules: rules,
	}, nil
}

// stateObjectSummary 是列表接口从 current 或 deposed 的状态 JSON 中抽取的展示字段。
// 完整状态对象还包含 state、private、provider_config 等载荷；反序列化到该结构时这些字段会被忽略。
// current 有内容时用它填充列表的 plugin、plugin_instance_id、type；current 为空时改取 deposed 中 key 字典序的第一条。
type stateObjectSummary struct {
	Plugin           string `json:"plugin"`
	PluginInstanceID string `json:"plugin_instance_id"`
	Type             string `json:"type"`
}

func buildStateListItem(row *coreiac.IacState) (iacproto.StateListItem, error) {
	var currentSummary *stateObjectSummary
	if row.Current != nil && len(*row.Current) > 0 && !row.Current.IsNull() {
		s := new(stateObjectSummary)
		if err := json.Unmarshal([]byte(*row.Current), s); err != nil {
			return iacproto.StateListItem{}, fmt.Errorf("unmarshal current summary failed: %w", err)
		}
		currentSummary = s
	}

	deposedSummaries := make(map[string]*stateObjectSummary)
	if len(row.Deposed) > 0 && string(row.Deposed) != constant.IacStateEmptyDeposedJSON && !row.Deposed.IsNull() {
		if err := json.Unmarshal([]byte(row.Deposed), &deposedSummaries); err != nil {
			return iacproto.StateListItem{}, fmt.Errorf("unmarshal deposed summary failed: %w", err)
		}
	}

	var primary *stateObjectSummary
	if currentSummary != nil {
		primary = currentSummary
	} else if len(deposedSummaries) > 0 {
		keys := make([]string, 0, len(deposedSummaries))
		for k := range deposedSummaries {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		primary = deposedSummaries[keys[0]]
	}

	var pluginName, pluginInstanceID, typeName string
	if primary != nil {
		pluginName = primary.Plugin
		pluginInstanceID = primary.PluginInstanceID
		typeName = primary.Type
	}

	var updatedAt string
	if row.Revision != nil {
		updatedAt = row.Revision.UpdatedAt
	}

	return iacproto.StateListItem{
		ID:               row.ID,
		BlockID:          row.BlockID,
		PluginInstanceID: pluginInstanceID,
		Kind:             row.Kind,
		Plugin:           pluginName,
		Type:             typeName,
		HasCurrent:       currentSummary != nil,
		DeposedCount:     len(deposedSummaries),
		LastFlowID:       row.LastFlowID,
		UpdatedAt:        updatedAt,
	}, nil
}

func decodeStateRowObjects(row *coreiac.IacState) (*iacstate.StateObject, map[string]*iacstate.StateObject, error) {
	var currentObj *iacstate.StateObject
	if row.Current != nil && len(*row.Current) > 0 && !row.Current.IsNull() {
		obj := new(iacstate.StateObject)
		if err := json.Unmarshal([]byte(*row.Current), obj); err != nil {
			return nil, nil, fmt.Errorf("unmarshal current object failed: %w", err)
		}
		currentObj = obj
	}

	deposedMap := make(map[string]*iacstate.StateObject)
	if len(row.Deposed) > 0 && string(row.Deposed) != constant.IacStateEmptyDeposedJSON && !row.Deposed.IsNull() {
		if err := json.Unmarshal([]byte(row.Deposed), &deposedMap); err != nil {
			return nil, nil, fmt.Errorf("unmarshal deposed objects failed: %w", err)
		}
	}

	return currentObj, deposedMap, nil
}

// getSchemaBlock 查询指定插件的启用版本，并获取对应资源或数据源类型的 SchemaBlock。
func (svc *service) getSchemaBlock(kt *kit.Kit, kind enumor.IacStateKind, pluginName, typeName string) (
	*tfjson.SchemaBlock, error) {

	if len(pluginName) == 0 || len(typeName) == 0 {
		return nil, errf.New(errf.InvalidParameter, "plugin and type are required for schema lookup")
	}

	pluginRes, err := svc.client.DataService().Global.IaCPlugin.List(kt, &core.ListReq{
		Filter: tools.ExpressionAnd(tools.RuleEqual("plugin_name", pluginName),
			tools.RuleEqual("state", enumor.IaCPluginStateEnabled)),
		Page: &core.BasePage{Start: 0, Limit: 1},
	})
	if err != nil {
		logs.Errorf("list enabled iac plugin failed, plugin: %s, err: %v, rid: %s", pluginName, err, kt.Rid)
		return nil, errf.NewFromErr(errf.Aborted, err)
	}
	if pluginRes == nil || len(pluginRes.Details) == 0 {
		logs.Errorf("enabled iac plugin not found, plugin: %s, rid: %s", pluginName, kt.Rid)
		return nil, errf.Newf(errf.RecordNotFound, "enabled plugin %q not found", pluginName)
	}

	pluginVersion := pluginRes.Details[0].PluginVersion
	schema, err := svc.client.HCService().IaCPlugin.GetSchema(kt, pluginName, pluginVersion)
	if err != nil {
		logs.Errorf("get plugin schema from hc-service failed, plugin: %s, version: %s, err: %v, rid: %s",
			pluginName, pluginVersion, err, kt.Rid)
		return nil, errf.NewFromErr(errf.Aborted, err)
	}
	if schema == nil {
		return nil, errf.Newf(errf.RecordNotFound, "schema for plugin %q version %q is empty",
			pluginName, pluginVersion)
	}

	var target *tfjson.Schema
	switch kind {
	case enumor.IacStateKindResource:
		target = schema.ResourceSchemas[typeName]
	case enumor.IacStateKindData:
		target = schema.DataSourceSchemas[typeName]
	default:
		return nil, errf.Newf(errf.InvalidParameter, "unsupported iac state kind: %s", kind)
	}

	if target == nil || target.Block == nil {
		logs.Errorf("schema block not found, plugin: %s, version: %s, kind: %s, type: %s, rid: %s",
			pluginName, pluginVersion, kind, typeName, kt.Rid)
		return nil, errf.Newf(errf.RecordNotFound,
			"schema block not found for plugin %q kind %q type %q", pluginName, kind, typeName)
	}

	return target.Block, nil
}
