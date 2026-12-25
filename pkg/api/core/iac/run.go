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

package coreiac

import (
	"encoding/json"

	"hcm/pkg/api/core"
	"hcm/pkg/criteria/enumor"
)

// Run is one orchestration run stored by data-service.
// Graph snapshots stay raw JSON until the graph types are defined by the change that builds them.
type Run struct {
	ID                    string          `json:"id"`
	BkBizID               int64           `json:"bk_biz_id"`
	RepoID                string          `json:"repo_id"`
	SpecID                string          `json:"spec_id"`
	SpecVersion           string          `json:"spec_version"`
	PlanTaskManagementID  string          `json:"plan_task_mgmt_id"`
	ApplyTaskManagementID string          `json:"apply_task_mgmt_id"`
	Mode                  enumor.RunMode  `json:"mode"`
	Phase                 enumor.RunPhase `json:"phase"`
	PlanFlowID            string          `json:"plan_flow_id"`
	ApplyFlowID           string          `json:"apply_flow_id"`
	PlanGraph             json.RawMessage `json:"plan_graph"`
	PlanResults           json.RawMessage `json:"plan_results"`
	ApplyGraph            json.RawMessage `json:"apply_graph"`
	Reason                string          `json:"reason"`
	core.Revision         `json:",inline"`
}
