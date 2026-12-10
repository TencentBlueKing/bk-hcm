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

import "fmt"

// IaCPluginState IaC 插件状态。
type IaCPluginState string

const (
	// IaCPluginStateInit 注册或升级中，Schema 尚未同步完成。
	IaCPluginStateInit IaCPluginState = "init"
	// IaCPluginStateEnabled 可用。
	IaCPluginStateEnabled IaCPluginState = "enabled"
	// IaCPluginStateDisabled 管理员停用。
	IaCPluginStateDisabled IaCPluginState = "disabled"
	// IaCPluginStateFailed 失败，message 写明原因。
	IaCPluginStateFailed IaCPluginState = "failed"
)

// Validate 校验插件状态是否合法。
func (s IaCPluginState) Validate() error {
	switch s {
	case IaCPluginStateInit, IaCPluginStateEnabled, IaCPluginStateDisabled, IaCPluginStateFailed:
		return nil
	default:
		return fmt.Errorf("unsupported iac plugin state: %s", s)
	}
}

// IaCPluginProtocol IaC 插件协议。
type IaCPluginProtocol string

const (
	// IaCPluginProtocolTFProvider Terraform provider 可执行文件，由 hc-service 拉起子进程调用。
	IaCPluginProtocolTFProvider IaCPluginProtocol = "tf_provider"
	// IaCPluginProtocolHTTP 三方独立部署的 HTTP 插件，经蓝鲸 API 网关访问。
	IaCPluginProtocolHTTP IaCPluginProtocol = "http"
)

// Validate 校验插件协议是否合法。
func (p IaCPluginProtocol) Validate() error {
	switch p {
	case IaCPluginProtocolTFProvider, IaCPluginProtocolHTTP:
		return nil
	default:
		return fmt.Errorf("unsupported iac plugin protocol: %s", p)
	}
}

// IaCPluginOperationType defines the northbound plugin runtime operation type.
type IaCPluginOperationType string

const (
	// IaCPluginOperationExecute represents the POST /iac_plugins/execute operation.
	IaCPluginOperationExecute IaCPluginOperationType = "execute"
	// IaCPluginOperationGetResult represents the POST /iac_plugins/result operation.
	IaCPluginOperationGetResult IaCPluginOperationType = "result"
	// IaCPluginOperationStop represents the POST /iac_plugins/stop operation.
	IaCPluginOperationStop IaCPluginOperationType = "stop"
	// IaCPluginOperationPlan represents the POST /iac_plugins/plan operation.
	IaCPluginOperationPlan IaCPluginOperationType = "plan"
	// IaCPluginOperationValidate represents the POST /iac_plugins/validate operation.
	IaCPluginOperationValidate IaCPluginOperationType = "validate"
	// IaCPluginOperationImport represents the POST /iac_plugins/import operation.
	IaCPluginOperationImport IaCPluginOperationType = "import"
	// IaCPluginOperationRefresh represents the POST /iac_plugins/refresh operation.
	IaCPluginOperationRefresh IaCPluginOperationType = "refresh"
	// IaCPluginOperationReadData represents the POST /iac_plugins/read_data operation.
	IaCPluginOperationReadData IaCPluginOperationType = "read_data"
	// IaCPluginOperationList represents the POST /iac_plugins/list operation.
	IaCPluginOperationList IaCPluginOperationType = "list"
)

// Validate 校验北向插件操作类型是否合法。
func (op IaCPluginOperationType) Validate() error {
	switch op {
	case IaCPluginOperationExecute, IaCPluginOperationGetResult, IaCPluginOperationStop,
		IaCPluginOperationPlan, IaCPluginOperationValidate, IaCPluginOperationImport,
		IaCPluginOperationRefresh, IaCPluginOperationReadData, IaCPluginOperationList:
		return nil
	default:
		return fmt.Errorf("unsupported iac plugin operation type: %s", op)
	}
}

// IaCPluginTaskStatus represents the execution status of Apply/Execute, GetResult, and Stop.
type IaCPluginTaskStatus string

const (
	// IaCPluginTaskStatusRunning indicates the async apply task is still running.
	IaCPluginTaskStatusRunning IaCPluginTaskStatus = "running"
	// IaCPluginTaskStatusSucceeded indicates the apply task finished normally.
	IaCPluginTaskStatusSucceeded IaCPluginTaskStatus = "succeeded"
	// IaCPluginTaskStatusFailed indicates the apply task failed.
	IaCPluginTaskStatusFailed IaCPluginTaskStatus = "failed"
)

// Validate 校验插件任务执行状态是否合法。
func (s IaCPluginTaskStatus) Validate() error {
	switch s {
	case IaCPluginTaskStatusRunning, IaCPluginTaskStatusSucceeded, IaCPluginTaskStatusFailed:
		return nil
	default:
		return fmt.Errorf("unsupported iac plugin task status: %s", s)
	}
}

// IaCPluginConfigType 标识待校验的 IaC 插件配置目标类型。
type IaCPluginConfigType string

const (
	// IaCPluginConfigTypeResource 表示校验目标为受管资源（Resource）配置。
	IaCPluginConfigTypeResource IaCPluginConfigType = "resource"
	// IaCPluginConfigTypeDataSource 表示校验目标为数据源（Data Source）查询配置。
	IaCPluginConfigTypeDataSource IaCPluginConfigType = "data"
)

// Validate 校验插件配置目标类型是否合法。
func (t IaCPluginConfigType) Validate() error {
	switch t {
	case IaCPluginConfigTypeResource, IaCPluginConfigTypeDataSource:
		return nil
	default:
		return fmt.Errorf("unsupported iac plugin config type: %s", t)
	}
}
