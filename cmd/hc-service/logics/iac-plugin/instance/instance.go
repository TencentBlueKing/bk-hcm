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

// Package instance 提供插件实例的业务管理与数据操作逻辑。
package instance

import (
	"hcm/cmd/hc-service/logics/iac-plugin/schema"
	"hcm/pkg/api/core"
	coreplugin "hcm/pkg/api/core/plugin"
	dataplugin "hcm/pkg/api/data-service/plugin"
	hcplugin "hcm/pkg/api/hc-service/iac-plugin"
	dataservice "hcm/pkg/client/data-service"
	"hcm/pkg/criteria/enumor"
	"hcm/pkg/criteria/errf"
	"hcm/pkg/dal/dao/tools"
	"hcm/pkg/kit"
	"hcm/pkg/logs"
	cvt "hcm/pkg/tools/converter"
)

// PluginInstanceManager hc-service 侧插件实例业务管理器。
type PluginInstanceManager struct {
	dataCli   *dataservice.Client
	schemaMgr *schema.SchemaManager
}

// NewPluginInstanceManager 创建 PluginInstanceManager。dataCli 与 schemaMgr 必须已完成初始化。
func NewPluginInstanceManager(dataCli *dataservice.Client,
	schemaMgr *schema.SchemaManager) (*PluginInstanceManager, error) {

	if dataCli == nil || dataCli.Global == nil || dataCli.Global.IacPluginInstance == nil ||
		dataCli.Global.IaCPlugin == nil {
		return nil, errf.New(errf.InvalidParameter, "data-service plugin instance client is not initialized")
	}
	if schemaMgr == nil {
		return nil, errf.New(errf.InvalidParameter, "plugin schema manager is not initialized")
	}

	return &PluginInstanceManager{
		dataCli:   dataCli,
		schemaMgr: schemaMgr,
	}, nil
}

// CreatePluginInstance 校验活跃插件版本 Schema、拆分 properties 后在 data-service 创建插件实例。
func (m *PluginInstanceManager) CreatePluginInstance(kt *kit.Kit, req *hcplugin.PluginInstanceCreateReq) (
	*core.CreateResult, error) {

	if req == nil {
		return nil, errf.New(errf.InvalidParameter, "create plugin instance request is nil")
	}

	pluginSchema, err := m.getLatestEnabledPluginSchema(kt, req.PluginName)
	if err != nil {
		return nil, err
	}
	attrs, secretAttrs, err := splitAndValidateProperties(pluginSchema.ConfigSchema.Block, req.Properties)
	if err != nil {
		logs.Errorf("split and validate plugin instance properties failed, plugin: %s, err: %v, rid: %s",
			req.PluginName, err, kt.Rid)
		return nil, err
	}

	dsReq := &dataplugin.IacPluginInstanceBatchCreateReq{
		Items: []dataplugin.IacPluginInstanceCreateField{
			{
				PluginName:  req.PluginName,
				Name:        req.Name,
				Attrs:       attrs,
				SecretAttrs: secretAttrs,
				Extension:   req.Extension,
				Memo:        req.Memo,
			},
		},
	}
	res, err := m.dataCli.Global.IacPluginInstance.BatchCreate(kt, dsReq)
	if err != nil {
		logs.Errorf("create iac_plugin_instance in data-service failed, plugin: %s, name: %s, err: %v, rid: %s",
			req.PluginName, req.Name, err, kt.Rid)
		return nil, err
	}
	if res == nil || len(res.IDs) == 0 {
		return nil, errf.New(errf.Aborted, "create iac_plugin_instance returned empty ids")
	}

	return &core.CreateResult{ID: res.IDs[0]}, nil
}

// UpdatePluginInstance 更新插件实例。更新前先确认实例存在；
// 携带 properties 时按全量覆盖语义校验并更新，否则仅更新元数据字段。
func (m *PluginInstanceManager) UpdatePluginInstance(kt *kit.Kit, id string,
	req *hcplugin.PluginInstanceUpdateReq) error {

	if len(id) == 0 {
		return errf.New(errf.InvalidParameter, "id is required")
	}
	if req == nil {
		return errf.New(errf.InvalidParameter, "update plugin instance request is nil")
	}

	existing, err := m.getRawPluginInstanceByID(kt, id)
	if err != nil {
		logs.Errorf("get existing plugin instance before update failed, id: %s, err: %v, rid: %s", id, err, kt.Rid)
		return err
	}

	updateField := dataplugin.IacPluginInstanceUpdateField{
		ID:        id,
		Name:      req.Name,
		Extension: req.Extension,
		Memo:      req.Memo,
	}
	if req.Properties != nil {
		if err := m.updateProperties(kt, existing, req.Properties, &updateField); err != nil {
			return err
		}
	}

	dsReq := &dataplugin.IacPluginInstanceBatchUpdateReq{
		Items: []dataplugin.IacPluginInstanceUpdateField{updateField},
	}
	if err := m.dataCli.Global.IacPluginInstance.BatchUpdate(kt, dsReq); err != nil {
		logs.Errorf("update iac_plugin_instance in data-service failed, id: %s, err: %v, rid: %s", id, err, kt.Rid)
		return err
	}

	return nil
}

func (m *PluginInstanceManager) updateProperties(kt *kit.Kit, existing *coreplugin.IacPluginInstance,
	properties map[string]any, updateField *dataplugin.IacPluginInstanceUpdateField) error {

	pluginSchema, err := m.getLatestEnabledPluginSchema(kt, existing.PluginName)
	if err != nil {
		return err
	}
	attrs, secretAttrs, err := splitAndValidateProperties(pluginSchema.ConfigSchema.Block, properties)
	if err != nil {
		logs.Errorf("split and validate updated properties failed, id: %s, plugin: %s, err: %v, rid: %s",
			existing.ID, existing.PluginName, err, kt.Rid)
		return err
	}
	updateField.Attrs = attrs
	updateField.SecretAttrs = secretAttrs

	return nil
}

// DeletePluginInstance 按 ID 删除插件实例。
func (m *PluginInstanceManager) DeletePluginInstance(kt *kit.Kit, id string) error {
	if len(id) == 0 {
		return errf.New(errf.InvalidParameter, "id is required")
	}

	dsReq := &dataplugin.IacPluginInstanceBatchDeleteReq{
		Filter: tools.EqualExpression("id", id),
	}
	if err := m.dataCli.Global.IacPluginInstance.BatchDelete(kt, dsReq); err != nil {
		logs.Errorf("delete iac_plugin_instance in data-service failed, id: %s, err: %v, rid: %s", id, err, kt.Rid)
		return err
	}

	return nil
}

// GetPluginInstance 按 ID 读取实例，并将 attrs 与解密后的 secret_attrs 合并为 properties。
// 仅供 hc-service 进程内调用，不通过 HTTP 暴露。
func (m *PluginInstanceManager) GetPluginInstance(kt *kit.Kit, id string) (*coreplugin.PluginInstance, error) {
	if len(id) == 0 {
		return nil, errf.New(errf.InvalidParameter, "id is required")
	}

	raw, err := m.getRawPluginInstanceByID(kt, id)
	if err != nil {
		logs.Errorf("get iac_plugin_instance from data-service failed, id: %s, err: %v, rid: %s", id, err, kt.Rid)
		return nil, err
	}

	return toCorePluginInstance(raw), nil
}

func (m *PluginInstanceManager) getRawPluginInstanceByID(kt *kit.Kit, id string) (
	*coreplugin.IacPluginInstance, error) {

	listReq := &dataplugin.IacPluginInstanceListReq{
		Filter: tools.EqualExpression("id", id),
		Page: &core.BasePage{
			Start: 0,
			Limit: 1,
		},
	}
	res, err := m.dataCli.Global.IacPluginInstance.List(kt, listReq)
	if err != nil {
		return nil, err
	}
	if res == nil || len(res.Details) == 0 {
		return nil, errf.Newf(errf.RecordNotFound, "iac_plugin_instance %s not found", id)
	}

	return &res.Details[0], nil
}

// ListPluginInstance 列表查询插件实例，并将每条记录的 attrs 与解密后的 secret_attrs 合并为 properties。
// 仅供 hc-service 进程内调用，不通过 HTTP 暴露。
func (m *PluginInstanceManager) ListPluginInstance(kt *kit.Kit, req *hcplugin.PluginInstanceListReq) (
	*core.ListResultT[coreplugin.PluginInstance], error) {

	if req == nil {
		return nil, errf.New(errf.InvalidParameter, "list plugin instance request is nil")
	}

	dsReq := &dataplugin.IacPluginInstanceListReq{
		Fields: normalizeInstanceListFields(req.Fields),
		Filter: req.Filter,
		Page:   req.Page,
	}
	rawRes, err := m.dataCli.Global.IacPluginInstance.List(kt, dsReq)
	if err != nil {
		logs.Errorf("list iac_plugin_instance from data-service failed, err: %v, rid: %s", err, kt.Rid)
		return nil, err
	}
	if rawRes == nil {
		return &core.ListResultT[coreplugin.PluginInstance]{}, nil
	}

	details := make([]coreplugin.PluginInstance, 0, len(rawRes.Details))
	for i := range rawRes.Details {
		details = append(details, cvt.PtrToVal(toCorePluginInstance(&rawRes.Details[i])))
	}
	return &core.ListResultT[coreplugin.PluginInstance]{
		Count:   rawRes.Count,
		Details: details,
	}, nil
}

// GetPluginInstanceCipher 按 ID 查询插件实例，将 attrs 与未解密的 secret_attrs 合并为 properties。
func (m *PluginInstanceManager) GetPluginInstanceCipher(kt *kit.Kit, id string) (
	*coreplugin.PluginInstance, error) {

	if len(id) == 0 {
		return nil, errf.New(errf.InvalidParameter, "id is required")
	}

	listReq := &dataplugin.IacPluginInstanceListReq{
		Filter: tools.EqualExpression("id", id),
		Page: &core.BasePage{
			Start: 0,
			Limit: 1,
		},
	}
	res, err := m.dataCli.Global.IacPluginInstance.ListCipher(kt, listReq)
	if err != nil {
		logs.Errorf("get iac_plugin_instance cipher from data-service failed, id: %s, err: %v, rid: %s",
			id, err, kt.Rid)
		return nil, err
	}
	if res == nil || len(res.Details) == 0 {
		return nil, errf.Newf(errf.RecordNotFound, "iac_plugin_instance %s not found", id)
	}

	return toCorePluginInstance(&res.Details[0]), nil
}

// ListPluginInstanceCipher 列表查询插件实例，将 attrs 与未解密的 secret_attrs 合并为 properties。
func (m *PluginInstanceManager) ListPluginInstanceCipher(kt *kit.Kit, req *hcplugin.PluginInstanceListReq) (
	*hcplugin.PluginInstanceListResult, error) {

	if req == nil {
		return nil, errf.New(errf.InvalidParameter, "list plugin instance request is nil")
	}

	dsReq := &dataplugin.IacPluginInstanceListReq{
		Fields: normalizeInstanceListFields(req.Fields),
		Filter: req.Filter,
		Page:   req.Page,
	}
	rawRes, err := m.dataCli.Global.IacPluginInstance.ListCipher(kt, dsReq)
	if err != nil {
		logs.Errorf("list iac_plugin_instance cipher from data-service failed, err: %v, rid: %s", err, kt.Rid)
		return nil, err
	}
	if rawRes == nil {
		return &hcplugin.PluginInstanceListResult{}, nil
	}

	details := make([]coreplugin.PluginInstance, 0, len(rawRes.Details))
	for i := range rawRes.Details {
		details = append(details, cvt.PtrToVal(toCorePluginInstance(&rawRes.Details[i])))
	}
	return &hcplugin.PluginInstanceListResult{
		Count:   rawRes.Count,
		Details: details,
	}, nil
}

// getLatestEnabledPluginSchema 按 semver 选出插件名下版本最高的记录，校验其处于 enabled 状态后加载 Provider Schema。
func (m *PluginInstanceManager) getLatestEnabledPluginSchema(kt *kit.Kit, pluginName string) (
	*coreplugin.PluginSchema, error) {

	latestPlugin, err := m.dataCli.Global.IaCPlugin.GetLatest(kt, pluginName, nil)
	if err != nil {
		logs.Errorf("get latest plugin from iac_plugin failed, err: %v, plugin: %s, rid: %s",
			err, pluginName, kt.Rid)
		return nil, err
	}
	if latestPlugin == nil {
		logs.Errorf("iac plugin not found, plugin: %s, rid: %s", pluginName, kt.Rid)
		return nil, errf.Newf(errf.RecordNotFound, "iac plugin %s not found", pluginName)
	}
	if latestPlugin.State != enumor.IaCPluginStateEnabled {
		logs.Errorf("latest iac plugin is not enabled, plugin: %s@%s, state: %s, rid: %s",
			latestPlugin.PluginName, latestPlugin.PluginVersion, latestPlugin.State, kt.Rid)
		return nil, errf.Newf(errf.Aborted, "iac plugin %s@%s is in %s state, expected %s",
			latestPlugin.PluginName, latestPlugin.PluginVersion, latestPlugin.State, enumor.IaCPluginStateEnabled)
	}

	pluginInfo := coreplugin.PluginInfo{
		Name:    latestPlugin.PluginName,
		Version: latestPlugin.PluginVersion,
	}
	pluginSchema, err := m.schemaMgr.GetSchema(kt, pluginInfo)
	if err != nil {
		logs.Errorf("get plugin schema for latest plugin failed, err: %v, plugin: %s@%s, rid: %s",
			err, latestPlugin.PluginName, latestPlugin.PluginVersion, kt.Rid)
		return nil, err
	}
	if pluginSchema == nil || pluginSchema.ConfigSchema == nil || pluginSchema.ConfigSchema.Block == nil {
		logs.Errorf("provider schema block is empty for latest plugin, plugin: %s@%s, rid: %s",
			latestPlugin.PluginName, latestPlugin.PluginVersion, kt.Rid)
		return nil, errf.Newf(errf.InvalidParameter,
			"provider schema block is empty for plugin %s@%s", latestPlugin.PluginName, latestPlugin.PluginVersion)
	}

	return pluginSchema, nil
}

// toCorePluginInstance 将 attrs 与 secret_attrs 合并为 properties。
func toCorePluginInstance(raw *coreplugin.IacPluginInstance) *coreplugin.PluginInstance {
	if raw == nil {
		return nil
	}
	return &coreplugin.PluginInstance{
		ID:         raw.ID,
		PluginName: raw.PluginName,
		Name:       raw.Name,
		Properties: mergeInstanceProperties(raw.Attrs, raw.SecretAttrs),
		Extension:  raw.Extension,
		Memo:       raw.Memo,
		TenantID:   raw.TenantID,
		Revision:   raw.Revision,
	}
}

func normalizeInstanceListFields(fields []string) []string {
	if len(fields) == 0 {
		return nil
	}
	seen := make(map[string]struct{}, len(fields)+2)
	result := make([]string, 0, len(fields)+1)
	for _, f := range fields {
		if f == "properties" {
			for _, dbCol := range []string{"attrs", "secret_attrs"} {
				if _, ok := seen[dbCol]; !ok {
					seen[dbCol] = struct{}{}
					result = append(result, dbCol)
				}
			}
			continue
		}
		if _, ok := seen[f]; !ok {
			seen[f] = struct{}{}
			result = append(result, f)
		}
	}
	return result
}
