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

package enumor

import (
	"fmt"
)

// TaskManagementState is task management state.
type TaskManagementState string

const (
	// TaskManagementRunning is a state indicating that task management running.
	TaskManagementRunning TaskManagementState = "running"
	// TaskManagementSuccess is a state indicating that task management success.
	TaskManagementSuccess TaskManagementState = "success"
	// TaskManagementFailed is a state indicating that task management failed.
	TaskManagementFailed TaskManagementState = "failed"
	// TaskManagementDeliverPartial is a state indicating that task management deliver partial.
	TaskManagementDeliverPartial TaskManagementState = "deliver_partial"
	// TaskManagementCancel is a state indicating that task management cancel.
	TaskManagementCancel TaskManagementState = "cancel"
)

// Validate ...
func (t TaskManagementState) Validate() error {
	switch t {
	case TaskManagementRunning, TaskManagementSuccess, TaskManagementFailed, TaskManagementDeliverPartial,
		TaskManagementCancel:
		return nil
	default:
		return fmt.Errorf("invalid task management state: %s", t)
	}
}

// TaskManagementSource is task management source.
type TaskManagementSource string

// Validate ...
func (t TaskManagementSource) Validate() error {
	switch t {
	case TaskManagementSourceSops, TaskManagementSourceExcel, TaskManagementSourceAPI, TaskManagementSourceWeb:
		return nil
	default:
		return fmt.Errorf("invalid task management source: %s", t)
	}
}

// RefineByRequestSource refine task management accoding to request source.
func (t TaskManagementSource) RefineByRequestSource(rs RequestSourceType) TaskManagementSource {
	// 当创建任务来源是API时，需要根据kt中的RequestSource区分是前端页面调用还是接口调用
	if t == TaskManagementSourceAPI && rs == WebCall {
		return TaskManagementSourceWeb
	}

	return t
}

const (
	// TaskManagementSourceSops is a source indicating that sops.
	TaskManagementSourceSops TaskManagementSource = "sops"
	// TaskManagementSourceExcel is a source indicating that excel.
	TaskManagementSourceExcel TaskManagementSource = "excel"
	// TaskManagementSourceAPI is a source indicating that api.
	TaskManagementSourceAPI TaskManagementSource = "api"
	// TaskManagementSourceWeb is a source indicating that web.
	TaskManagementSourceWeb TaskManagementSource = "web"
)

// TaskManagementResource is task management resource.
type TaskManagementResource string

const (
	// TaskManagementResClb is a resource indicating that clb.
	TaskManagementResClb TaskManagementResource = "clb"
	// TaskManagementResCVM is a resource indicating that cvm.
	TaskManagementResCVM TaskManagementResource = "cvm"
	// TaskManagementResIac is a resource indicating that iac orchestration.
	TaskManagementResIac TaskManagementResource = "iac"
)

// Validate ...
func (t TaskManagementResource) Validate() error {
	switch t {
	case TaskManagementResClb, TaskManagementResCVM, TaskManagementResIac:
		return nil
	default:
		return fmt.Errorf("invalid task management resource: %s", t)
	}
}

// TaskDetailState is task detail state.
type TaskDetailState string

const (
	// TaskDetailInit is a state indicating that task detail init.
	TaskDetailInit TaskDetailState = "init"
	// TaskDetailRunning is a state indicating that task detail running.
	TaskDetailRunning TaskDetailState = "running"
	// TaskDetailSuccess is a state indicating that task detail success.
	TaskDetailSuccess TaskDetailState = "success"
	// TaskDetailFailed is a state indicating that task detail failed.
	TaskDetailFailed TaskDetailState = "failed"
	// TaskDetailCancel is a state indicating that task detail cancel.
	TaskDetailCancel TaskDetailState = "cancel"
)

// TaskOperation is task detail Operation.
type TaskOperation string

const (
	// TaskCreateLayer4Listener is a task indicating that create layer4 listener.
	TaskCreateLayer4Listener TaskOperation = "create_layer4_listener"

	// TaskCreateLayer7Listener is a task indicating that create layer7 listener.
	TaskCreateLayer7Listener TaskOperation = "create_layer7_listener"

	// TaskBindingLayer7RS is a task indicating that binding layer7 rs.
	TaskBindingLayer7RS TaskOperation = "binding_layer7_rs"

	// TaskBindingLayer4RS is a task indicating that binding layer4 rs.
	TaskBindingLayer4RS TaskOperation = "binding_layer4_rs"

	// TaskCreateLayer7Rule is a task indicating that create layer7 rule.
	TaskCreateLayer7Rule TaskOperation = "create_layer7_rule"

	// TaskUnbindListenerLayer4Rs is a task indicating that unbind listener layer4 rs.
	TaskUnbindListenerLayer4Rs TaskOperation = "listener_layer4_unbind_rs"
	// TaskUnbindListenerLayer7Rs is a task indicating that unbind listener layer4 rs.
	TaskUnbindListenerLayer7Rs TaskOperation = "listener_layer7_unbind_rs"

	// TaskModifyListenerLayer4RsWeight is a task indicating that modify listener layer4 rs weight.
	TaskModifyListenerLayer4RsWeight TaskOperation = "listener_layer4_rs_weight"
	// TaskModifyListenerLayer7RsWeight is a task indicating that modify listener layer7 rs weight.
	TaskModifyListenerLayer7RsWeight TaskOperation = "listener_layer7_rs_weight"

	// TaskDeleteListener is a task indicating that delete listener.
	TaskDeleteListener TaskOperation = "listener_delete"

	// TaskTargetGroupAddRS is a task indicating that add rs to target group.
	TaskTargetGroupAddRS TaskOperation = "target_group_add_rs"
	// TaskTargetGroupRemoveRS is a task indicating that remove rs from target group.
	TaskTargetGroupRemoveRS TaskOperation = "target_group_remove_rs"
	// TaskDeleteURLRule is a task indicating that delete url rule.
	TaskDeleteURLRule TaskOperation = "delete_url_rule"
	// TaskTargetGroupModifyPort is a task indicating that modify target group port.
	TaskTargetGroupModifyPort TaskOperation = "target_group_modify_port"
	// TaskTargetGroupModifyWeight is a task indicating that modify target group weight.
	TaskTargetGroupModifyWeight TaskOperation = "target_group_modify_weight"
	// TaskListenerAddTarget is a task indicating that add target to listener rule.
	TaskListenerAddTarget TaskOperation = "listener_add_target"

	// TaskSyncLoadBalancer is a task indicating that sync load balancer.
	TaskSyncLoadBalancer TaskOperation = "sync_load_balancer"

	// TaskIacPlan is a task indicating that an IaC plan node is executed.
	TaskIacPlan TaskOperation = "iac_plan"
	// TaskIacApply is a task indicating that an IaC apply node is executed.
	TaskIacApply TaskOperation = "iac_apply"
)
