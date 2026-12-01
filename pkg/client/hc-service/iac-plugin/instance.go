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
	"hcm/pkg/api/core"
	coreplugin "hcm/pkg/api/core/plugin"
	proto "hcm/pkg/api/hc-service/iac-plugin"
	"hcm/pkg/client/common"
	"hcm/pkg/kit"
	"hcm/pkg/rest"
)

// CreateInstance 创建插件实例。
func (c *Client) CreateInstance(kt *kit.Kit, req *proto.PluginInstanceCreateReq) (*core.CreateResult, error) {
	return common.Request[proto.PluginInstanceCreateReq, core.CreateResult](
		c.client, rest.POST, kt, req, "/instance/create")
}

// UpdateInstance 按 ID 更新插件实例。
func (c *Client) UpdateInstance(kt *kit.Kit, id string, req *proto.PluginInstanceUpdateReq) error {
	return common.RequestNoResp[proto.PluginInstanceUpdateReq](
		c.client, rest.PATCH, kt, req, "/instance/%s", id)
}

// DeleteInstance 按 ID 删除插件实例。
func (c *Client) DeleteInstance(kt *kit.Kit, id string) error {
	return common.RequestNoResp[common.Empty](
		c.client, rest.DELETE, kt, common.NoData, "/instance/%s", id)
}

// GetInstance 按 ID 获取单条插件实例。properties 中的敏感字段保持密文。
func (c *Client) GetInstance(kt *kit.Kit, id string) (*coreplugin.PluginInstance, error) {
	return common.Request[common.Empty, coreplugin.PluginInstance](
		c.client, rest.GET, kt, common.NoData, "/instance/%s", id)
}

// ListInstance 列表查询插件实例。
func (c *Client) ListInstance(kt *kit.Kit, req *proto.PluginInstanceListReq) (*proto.PluginInstanceListResult, error) {
	return common.Request[proto.PluginInstanceListReq, proto.PluginInstanceListResult](
		c.client, rest.POST, kt, req, "/instance/list")
}
