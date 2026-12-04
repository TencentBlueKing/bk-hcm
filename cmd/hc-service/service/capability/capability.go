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

// Package capability ...
package capability

import (
	cloudclient "hcm/cmd/hc-service/logics/cloud-adaptor"
	httpplugin "hcm/cmd/hc-service/logics/iac-plugin/http-plugin"
	"hcm/cmd/hc-service/logics/iac-plugin/router"
	"hcm/cmd/hc-service/logics/iac-plugin/tf-plugin/pool"
	ressync "hcm/cmd/hc-service/logics/res-sync"
	"hcm/pkg/client"

	"github.com/emicklei/go-restful/v3"
)

// Capability defines the service's capability
type Capability struct {
	WebService   *restful.WebService
	ClientSet    *client.ClientSet
	CloudAdaptor *cloudclient.CloudAdaptorClient
	ResSyncCli   ressync.Interface
	// HTTPPlugin http 插件的注册、升级与修改。
	HTTPPlugin *httpplugin.Service
	// PluginRouter IaC 插件北向协议路由器。
	PluginRouter *router.Service
	// PoolRegistry tf 插件进程池注册表，未启用进程池或没有本地 tf 插件时为 nil。
	PoolRegistry *pool.PluginRegistry
}
