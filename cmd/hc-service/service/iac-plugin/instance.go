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

package iacplugin

import (
	"net/http"

	"hcm/cmd/hc-service/logics/iac-plugin/instance"
	"hcm/cmd/hc-service/logics/iac-plugin/schema"
	"hcm/cmd/hc-service/service/capability"
	hcplugin "hcm/pkg/api/hc-service/iac-plugin"
	"hcm/pkg/criteria/errf"
	"hcm/pkg/logs"
	"hcm/pkg/rest"
)

func initPluginInstanceService(cap *capability.Capability, h *rest.Handler) {
	dataCli := cap.ClientSet.DataService()
	schemaMgr := schema.NewSchemaManager(dataCli, schema.DefaultSchemaCacheTTL)
	instanceMgr, err := instance.NewPluginInstanceManager(dataCli, schemaMgr)
	if err != nil {
		// 依赖缺失时实例接口无法工作，在服务注册阶段直接失败。
		logs.Errorf("init plugin instance service failed, err: %v", err)
		panic(err)
	}
	svc := &instanceService{
		instanceMgr: instanceMgr,
	}
	svc.initPluginInstanceRoutes(h)
}

type instanceService struct {
	instanceMgr *instance.PluginInstanceManager
}

func (svc *instanceService) initPluginInstanceRoutes(h *rest.Handler) {
	h.Add("CreatePluginInstance", http.MethodPost, "/iac_plugins/instance/create", svc.CreatePluginInstance)
	h.Add("UpdatePluginInstance", http.MethodPatch, "/iac_plugins/instance/{id}", svc.UpdatePluginInstance)
	h.Add("DeletePluginInstance", http.MethodDelete, "/iac_plugins/instance/{id}", svc.DeletePluginInstance)
	h.Add("GetPluginInstance", http.MethodGet, "/iac_plugins/instance/{id}", svc.GetPluginInstance)
	h.Add("ListPluginInstances", http.MethodPost, "/iac_plugins/instance/list", svc.ListPluginInstances)
}

// CreatePluginInstance 创建插件实例。
func (svc *instanceService) CreatePluginInstance(cts *rest.Contexts) (any, error) {
	req := new(hcplugin.PluginInstanceCreateReq)
	if err := cts.DecodeInto(req); err != nil {
		logs.Errorf("create plugin instance decode request failed, err: %v, rid: %s", err, cts.Kit.Rid)
		return nil, errf.NewFromErr(errf.DecodeRequestFailed, err)
	}
	if err := req.Validate(); err != nil {
		logs.Errorf("create plugin instance validate request failed, err: %v, rid: %s", err, cts.Kit.Rid)
		return nil, errf.NewFromErr(errf.InvalidParameter, err)
	}

	res, err := svc.instanceMgr.CreatePluginInstance(cts.Kit, req)
	if err != nil {
		logs.Errorf("create plugin instance failed, plugin: %s, name: %s, err: %v, rid: %s",
			req.PluginName, req.Name, err, cts.Kit.Rid)
		return nil, err
	}

	return res, nil
}

// UpdatePluginInstance 更新插件实例。
func (svc *instanceService) UpdatePluginInstance(cts *rest.Contexts) (any, error) {
	id := cts.PathParameter("id").String()
	if len(id) == 0 {
		return nil, errf.New(errf.InvalidParameter, "id is required")
	}

	req := new(hcplugin.PluginInstanceUpdateReq)
	if err := cts.DecodeInto(req); err != nil {
		logs.Errorf("update plugin instance decode request failed, id: %s, err: %v, rid: %s", id, err, cts.Kit.Rid)
		return nil, errf.NewFromErr(errf.DecodeRequestFailed, err)
	}
	if err := req.Validate(); err != nil {
		logs.Errorf("update plugin instance validate request failed, id: %s, err: %v, rid: %s", id, err, cts.Kit.Rid)
		return nil, errf.NewFromErr(errf.InvalidParameter, err)
	}

	if err := svc.instanceMgr.UpdatePluginInstance(cts.Kit, id, req); err != nil {
		logs.Errorf("update plugin instance failed, id: %s, err: %v, rid: %s", id, err, cts.Kit.Rid)
		return nil, err
	}

	return nil, nil
}

// DeletePluginInstance 删除插件实例。
func (svc *instanceService) DeletePluginInstance(cts *rest.Contexts) (any, error) {
	id := cts.PathParameter("id").String()
	if len(id) == 0 {
		return nil, errf.New(errf.InvalidParameter, "id is required")
	}

	if err := svc.instanceMgr.DeletePluginInstance(cts.Kit, id); err != nil {
		logs.Errorf("delete plugin instance failed, id: %s, err: %v, rid: %s", id, err, cts.Kit.Rid)
		return nil, err
	}

	return nil, nil
}

// GetPluginInstance 获取单条插件实例。properties 由 attrs 与未解密的 secret_attrs 合并而成。
func (svc *instanceService) GetPluginInstance(cts *rest.Contexts) (any, error) {
	id := cts.PathParameter("id").String()
	if len(id) == 0 {
		return nil, errf.New(errf.InvalidParameter, "id is required")
	}

	res, err := svc.instanceMgr.GetPluginInstanceCipher(cts.Kit, id)
	if err != nil {
		logs.Errorf("get plugin instance failed, id: %s, err: %v, rid: %s", id, err, cts.Kit.Rid)
		return nil, err
	}

	return res, nil
}

// ListPluginInstances 列表查询插件实例。properties 由 attrs 与未解密的 secret_attrs 合并而成。
func (svc *instanceService) ListPluginInstances(cts *rest.Contexts) (any, error) {
	req := new(hcplugin.PluginInstanceListReq)
	if err := cts.DecodeInto(req); err != nil {
		logs.Errorf("list plugin instances decode request failed, err: %v, rid: %s", err, cts.Kit.Rid)
		return nil, errf.NewFromErr(errf.DecodeRequestFailed, err)
	}
	if err := req.Validate(); err != nil {
		logs.Errorf("list plugin instances validate request failed, err: %v, rid: %s", err, cts.Kit.Rid)
		return nil, errf.NewFromErr(errf.InvalidParameter, err)
	}

	res, err := svc.instanceMgr.ListPluginInstanceCipher(cts.Kit, req)
	if err != nil {
		logs.Errorf("list plugin instances failed, err: %v, rid: %s", err, cts.Kit.Rid)
		return nil, err
	}

	return res, nil
}
