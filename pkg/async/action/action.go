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

// Package action ...
package action

import (
	"time"

	"hcm/pkg/async/action/run"
	"hcm/pkg/criteria/enumor"
	"hcm/pkg/dal/table/types"
	"hcm/pkg/kit"
)

// Action 异步任务必须实现的运行接口。
type Action interface {
	// Name 返回异步任务名称
	Name() enumor.ActionName
	// Run 异步任务运行操作
	Run(kt run.ExecuteKit, params interface{}) (result interface{}, err error)
}

// RollbackAction Action如果支持回滚操作，实现该接口。会在Action执行失败、Action执行一半崩溃后，进行调用。
// State: running -> rollback -> pending
type RollbackAction interface {
	Rollback(kt run.ExecuteKit, params interface{}) error
}

// ParameterAction 如果任务运行需要依赖请求参数，需要通过该接口返回参数结构，会将任务实例中的参数内容解析到这个返回参数上。
type ParameterAction interface {
	// ParameterNew 返回新的参数结构。返回参数可以实现 Decoder 接口，自定义解码方式。
	ParameterNew() (params interface{})
}

// HoldResult 用于异步任务主动挂起等待。Action 返回该结果时，框架会持久化 Checkpoint，
// 把任务置回 TaskPending 并释放 worker，等待 After 时间后重新放回队列继续执行。
type HoldResult struct {
	// Checkpoint 需要保存到 async_flow_task.result 的检查点数据。
	Checkpoint any
	// After 重新入队的等待时间，<= 0 时使用框架默认值。
	After time.Duration
}

// CancelTask CancelFlow 回调 CancelAction 时传入的任务信息。
type CancelTask struct {
	FlowID string
	TaskID string
	State  enumor.TaskState
	Params types.JsonField
	Result types.JsonField
}

// CancelAction Action 如果需要在任务取消时清理远端状态，可实现该接口。
// CancelFlow 取消非终态且 result 非空的任务时会调用 Cancel。
type CancelAction interface {
	Cancel(kt *kit.Kit, task CancelTask) error
}
