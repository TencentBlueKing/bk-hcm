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

// Package iac 注册 data-service IaC 仓库、Spec、节点、State 与编排运行记录的批量 CRUD 及列表查询路由。
package iac

import (
	"hcm/cmd/data-service/service/capability"
	"hcm/pkg/dal/dao"
	"hcm/pkg/rest"
)

type service struct {
	dao dao.Set
}

// InitService 初始化 IaC 数据服务并注册路由。
func InitService(cap *capability.Capability) {
	svc := &service{
		dao: cap.Dao,
	}

	h := rest.NewHandler()
	svc.initIacRepositoryRoutes(h)
	svc.initIacSpecRoutes(h)
	svc.initIacSpecNodeRoutes(h)
	svc.initIacStateRoutes(h)
	svc.initIacRunRoutes(h)
	h.Load(cap.WebService)
}
