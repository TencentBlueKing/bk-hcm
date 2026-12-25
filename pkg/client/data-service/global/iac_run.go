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

package global

import (
	"hcm/pkg/api/core"
	dataiac "hcm/pkg/api/data-service/iac"
	"hcm/pkg/client/common"
	"hcm/pkg/kit"
	"hcm/pkg/rest"
)

// IacRunClient calls the data-service iac_run APIs.
type IacRunClient struct {
	client rest.ClientInterface
}

// NewIacRunClient creates an iac_run client.
func NewIacRunClient(client rest.ClientInterface) *IacRunClient {
	return &IacRunClient{client: client}
}

// Create runs.
func (c *IacRunClient) Create(kt *kit.Kit, req *dataiac.IacRunBatchCreateReq) (*core.BatchCreateResult, error) {
	return common.Request[dataiac.IacRunBatchCreateReq, core.BatchCreateResult](c.client, rest.POST, kt, req,
		"/iac_runs/create")
}

// Update runs.
func (c *IacRunClient) Update(kt *kit.Kit, req *dataiac.IacRunBatchUpdateReq) error {
	return common.RequestNoResp[dataiac.IacRunBatchUpdateReq](c.client, rest.PATCH, kt, req, "/iac_runs/update")
}

// List runs.
func (c *IacRunClient) List(kt *kit.Kit, req *dataiac.IacRunListReq) (*dataiac.IacRunListResult, error) {
	return common.Request[dataiac.IacRunListReq, dataiac.IacRunListResult](c.client, rest.POST, kt, req,
		"/iac_runs/list")
}

// Delete runs.
func (c *IacRunClient) Delete(kt *kit.Kit, req *dataiac.IacRunBatchDeleteReq) error {
	return common.RequestNoResp[dataiac.IacRunBatchDeleteReq](c.client, rest.DELETE, kt, req, "/iac_runs/delete")
}
