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
	hciac "hcm/pkg/api/hc-service/iac-plugin"
	"hcm/pkg/criteria/errf"
	"hcm/pkg/iam/meta"
	"hcm/pkg/kit"
	"hcm/pkg/logs"
	"hcm/pkg/rest"
)

// CreateBizIaCPluginInstance 创建插件实例。
func (s *svc) CreateBizIaCPluginInstance(cts *rest.Contexts) (interface{}, error) {
	bizID, err := parseBizID(cts)
	if err != nil {
		return nil, err
	}

	req := new(hciac.PluginInstanceCreateReq)
	if err := cts.DecodeInto(req); err != nil {
		logs.Errorf("decode create iac plugin instance request failed, err: %v, rid: %s", err, cts.Kit.Rid)
		return nil, errf.NewFromErr(errf.DecodeRequestFailed, err)
	}
	if err := req.Validate(); err != nil {
		return nil, errf.NewFromErr(errf.InvalidParameter, err)
	}

	// TODO: 暂时用业务访问，待权限点梳理确定后修改。
	if err := s.authorizeBizAccess(cts.Kit, bizID); err != nil {
		return nil, err
	}

	result, err := s.client.HCService().IaCPlugin.CreateInstance(cts.Kit, req)
	if err != nil {
		logs.Errorf("create iac plugin instance failed, plugin: %s, name: %s, err: %v, rid: %s",
			req.PluginName, req.Name, err, cts.Kit.Rid)
		return nil, err
	}

	return result, nil
}

// UpdateBizIaCPluginInstance 更新插件实例。
func (s *svc) UpdateBizIaCPluginInstance(cts *rest.Contexts) (interface{}, error) {
	bizID, err := parseBizID(cts)
	if err != nil {
		return nil, err
	}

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

	// TODO: 暂时用业务访问，待权限点梳理确定后修改。
	if err := s.authorizeBizAccess(cts.Kit, bizID); err != nil {
		return nil, err
	}

	if err := s.client.HCService().IaCPlugin.UpdateInstance(cts.Kit, id, req); err != nil {
		logs.Errorf("update iac plugin instance failed, id: %s, err: %v, rid: %s", id, err, cts.Kit.Rid)
		return nil, err
	}

	return nil, nil
}

// DeleteBizIaCPluginInstance 删除插件实例。
func (s *svc) DeleteBizIaCPluginInstance(cts *rest.Contexts) (interface{}, error) {
	bizID, err := parseBizID(cts)
	if err != nil {
		return nil, err
	}

	id, err := parseInstanceID(cts)
	if err != nil {
		return nil, err
	}

	// TODO: 暂时用业务访问，待权限点梳理确定后修改。
	if err := s.authorizeBizAccess(cts.Kit, bizID); err != nil {
		return nil, err
	}

	if err := s.client.HCService().IaCPlugin.DeleteInstance(cts.Kit, id); err != nil {
		logs.Errorf("delete iac plugin instance failed, id: %s, err: %v, rid: %s", id, err, cts.Kit.Rid)
		return nil, err
	}

	return nil, nil
}

// GetBizIaCPluginInstance 获取单条插件实例详情。
func (s *svc) GetBizIaCPluginInstance(cts *rest.Contexts) (interface{}, error) {
	bizID, err := parseBizID(cts)
	if err != nil {
		return nil, err
	}

	id, err := parseInstanceID(cts)
	if err != nil {
		return nil, err
	}

	// TODO: 暂时用业务访问，待权限点梳理确定后修改。
	if err := s.authorizeBizAccess(cts.Kit, bizID); err != nil {
		return nil, err
	}

	result, err := s.client.HCService().IaCPlugin.GetInstance(cts.Kit, id)
	if err != nil {
		logs.Errorf("get iac plugin instance failed, id: %s, err: %v, rid: %s", id, err, cts.Kit.Rid)
		return nil, err
	}

	return result, nil
}

// ListBizIaCPluginInstance 列表查询插件实例。
func (s *svc) ListBizIaCPluginInstance(cts *rest.Contexts) (interface{}, error) {
	bizID, err := parseBizID(cts)
	if err != nil {
		return nil, err
	}

	req := new(hciac.PluginInstanceListReq)
	if err := cts.DecodeInto(req); err != nil {
		logs.Errorf("decode list iac plugin instance request failed, err: %v, rid: %s", err, cts.Kit.Rid)
		return nil, errf.NewFromErr(errf.DecodeRequestFailed, err)
	}
	if err := req.Validate(); err != nil {
		return nil, errf.NewFromErr(errf.InvalidParameter, err)
	}

	// TODO: 暂时用业务访问，待权限点梳理确定后修改。
	if err := s.authorizeBizAccess(cts.Kit, bizID); err != nil {
		return nil, err
	}

	result, err := s.client.HCService().IaCPlugin.ListInstance(cts.Kit, req)
	if err != nil {
		logs.Errorf("list iac plugin instance failed, err: %v, rid: %s", err, cts.Kit.Rid)
		return nil, err
	}

	return result, nil
}

func parseBizID(cts *rest.Contexts) (int64, error) {
	bizID, err := cts.PathParameter("bk_biz_id").Int64()
	if err != nil {
		return 0, errf.NewFromErr(errf.InvalidParameter, err)
	}
	if bizID <= 0 {
		return 0, errf.New(errf.InvalidParameter, "bk_biz_id is invalid")
	}

	return bizID, nil
}

func parseInstanceID(cts *rest.Contexts) (string, error) {
	id := cts.PathParameter("id").String()
	if len(id) == 0 {
		return "", errf.New(errf.InvalidParameter, "id is required")
	}

	return id, nil
}

// authorizeBizAccess 校验调用方对路径中业务的访问权限。
// TODO: 暂时用业务访问，待权限点梳理确定后修改。
func (s *svc) authorizeBizAccess(kt *kit.Kit, bizID int64) error {
	authRes := meta.ResourceAttribute{
		Basic: &meta.Basic{Type: meta.Biz, Action: meta.Access},
		BizID: bizID,
	}
	if err := s.authorizer.AuthorizeWithPerm(kt, authRes); err != nil {
		logs.Errorf("authorize biz access failed, bk_biz_id: %d, err: %v, rid: %s", bizID, err, kt.Rid)
		return err
	}

	return nil
}
