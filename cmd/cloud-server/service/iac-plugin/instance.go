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
	coreplugin "hcm/pkg/api/core/plugin"
	hciac "hcm/pkg/api/hc-service/iac-plugin"
	"hcm/pkg/criteria/errf"
	"hcm/pkg/iam/meta"
	"hcm/pkg/kit"
	"hcm/pkg/logs"
	"hcm/pkg/rest"
)

// CreateIaCPluginInstance 创建插件实例。创建权限不绑定具体实例。
func (s *svc) CreateIaCPluginInstance(cts *rest.Contexts) (interface{}, error) {
	req := new(hciac.PluginInstanceCreateReq)
	if err := cts.DecodeInto(req); err != nil {
		logs.Errorf("decode create iac plugin instance request failed, err: %v, rid: %s", err, cts.Kit.Rid)
		return nil, errf.NewFromErr(errf.DecodeRequestFailed, err)
	}
	if err := req.Validate(); err != nil {
		return nil, errf.NewFromErr(errf.InvalidParameter, err)
	}

	if err := s.authorizeIaCPluginInstance(cts.Kit, meta.Create, ""); err != nil {
		return nil, err
	}

	result, err := s.client.HCService().IaCPlugin.CreateInstance(cts.Kit, req)
	if err != nil {
		logs.Errorf("create iac plugin instance failed, plugin: %s, name: %s, err: %v, rid: %s",
			req.PluginName, req.Name, err, cts.Kit.Rid)
		return nil, err
	}

	regReq := &meta.RegisterResCreatorActionInst{
		Type: meta.IaCPluginInstance.String(),
		ID:   result.ID,
		Name: req.Name,
	}
	if err := s.authorizer.RegisterResourceCreatorAction(cts.Kit, regReq); err != nil {
		logs.Errorf("register iac plugin instance creator action failed, id: %s, err: %v, rid: %s",
			result.ID, err, cts.Kit.Rid)
		return nil, err
	}

	return result, nil
}

// UpdateIaCPluginInstance 更新插件实例。
func (s *svc) UpdateIaCPluginInstance(cts *rest.Contexts) (interface{}, error) {
	id, err := parseInstanceID(cts)
	if err != nil {
		return nil, err
	}

	req := new(hciac.PluginInstanceUpdateReq)
	if err := cts.DecodeInto(req); err != nil {
		logs.Errorf("decode update iac plugin instance request failed, id: %s, err: %v, rid: %s",
			id, err, cts.Kit.Rid)
		return nil, errf.NewFromErr(errf.DecodeRequestFailed, err)
	}
	if err := req.Validate(); err != nil {
		return nil, errf.NewFromErr(errf.InvalidParameter, err)
	}

	if err := s.authorizeIaCPluginInstance(cts.Kit, meta.Update, id); err != nil {
		return nil, err
	}

	if err := s.client.HCService().IaCPlugin.UpdateInstance(cts.Kit, id, req); err != nil {
		logs.Errorf("update iac plugin instance failed, id: %s, err: %v, rid: %s", id, err, cts.Kit.Rid)
		return nil, err
	}

	return nil, nil
}

// DeleteIaCPluginInstance 删除插件实例。
func (s *svc) DeleteIaCPluginInstance(cts *rest.Contexts) (interface{}, error) {
	id, err := parseInstanceID(cts)
	if err != nil {
		return nil, err
	}

	if err := s.authorizeIaCPluginInstance(cts.Kit, meta.Delete, id); err != nil {
		return nil, err
	}

	if err := s.client.HCService().IaCPlugin.DeleteInstance(cts.Kit, id); err != nil {
		logs.Errorf("delete iac plugin instance failed, id: %s, err: %v, rid: %s", id, err, cts.Kit.Rid)
		return nil, err
	}

	return nil, nil
}

// GetIaCPluginInstance 获取单条插件实例详情。
func (s *svc) GetIaCPluginInstance(cts *rest.Contexts) (interface{}, error) {
	id, err := parseInstanceID(cts)
	if err != nil {
		return nil, err
	}

	if err := s.authorizeIaCPluginInstance(cts.Kit, meta.Find, id); err != nil {
		return nil, err
	}

	result, err := s.client.HCService().IaCPlugin.GetInstance(cts.Kit, id)
	if err != nil {
		logs.Errorf("get iac plugin instance failed, id: %s, err: %v, rid: %s", id, err, cts.Kit.Rid)
		return nil, err
	}

	return result, nil
}

// ListIaCPluginInstance 列表查询插件实例，只返回调用方有查看权限的实例。
func (s *svc) ListIaCPluginInstance(cts *rest.Contexts) (interface{}, error) {
	req := new(hciac.PluginInstanceListReq)
	if err := cts.DecodeInto(req); err != nil {
		logs.Errorf("decode list iac plugin instance request failed, err: %v, rid: %s", err, cts.Kit.Rid)
		return nil, errf.NewFromErr(errf.DecodeRequestFailed, err)
	}
	if err := req.Validate(); err != nil {
		return nil, errf.NewFromErr(errf.InvalidParameter, err)
	}

	authInput := &meta.ListAuthResInput{Type: meta.IaCPluginInstance, Action: meta.Find}
	expr, noPerm, err := s.authorizer.ListAuthInstWithFilter(cts.Kit, authInput, req.Filter, "id")
	if err != nil {
		logs.Errorf("list authorized iac plugin instance failed, err: %v, rid: %s", err, cts.Kit.Rid)
		return nil, err
	}
	if noPerm {
		return &hciac.PluginInstanceListResult{Details: make([]coreplugin.PluginInstance, 0)}, nil
	}
	req.Filter = expr

	result, err := s.client.HCService().IaCPlugin.ListInstance(cts.Kit, req)
	if err != nil {
		logs.Errorf("list iac plugin instance failed, err: %v, rid: %s", err, cts.Kit.Rid)
		return nil, err
	}

	return result, nil
}

func parseInstanceID(cts *rest.Contexts) (string, error) {
	id := cts.PathParameter("id").String()
	if len(id) == 0 {
		return "", errf.New(errf.InvalidParameter, "id is required")
	}

	return id, nil
}

// authorizeIaCPluginInstance 校验插件实例权限。id 为空时表示动作不绑定实例。
func (s *svc) authorizeIaCPluginInstance(kt *kit.Kit, action meta.Action, id string) error {
	authRes := meta.ResourceAttribute{
		Basic: &meta.Basic{
			Type:       meta.IaCPluginInstance,
			Action:     action,
			ResourceID: id,
		},
	}
	if err := s.authorizer.AuthorizeWithPerm(kt, authRes); err != nil {
		logs.Errorf("authorize iac plugin instance failed, action: %s, id: %s, err: %v, rid: %s",
			action, id, err, kt.Rid)
		return err
	}

	return nil
}
