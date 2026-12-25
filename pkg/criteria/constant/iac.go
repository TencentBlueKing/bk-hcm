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

package constant

// IaC 解析器相关常量。
const (
	// MaxModuleDepth 子模块最大嵌套层数，防止循环引用或嵌套过深导致栈溢出。
	MaxModuleDepth = 16
	// MaxBlockIndex 多实例下标与 count 展开数量上限，防止异常大下标导致内存耗尽。
	MaxBlockIndex = 10000
	// RootModuleKey 根模块在 ParseReq.Modules 中的固定 key。
	RootModuleKey = "."
	// IaCIgnoreChangesAll lifecycle.ignore_changes = all 关键字。
	IaCIgnoreChangesAll = "all"
)

// IaC 节点调度默认配置常量。
const (
	// DefaultIaCAsyncInitialPollIntervalSec Apply 异步执行时查询结果的间隔（秒）。
	DefaultIaCAsyncInitialPollIntervalSec = 10
	// DefaultIaCAsyncMaxPollErrRetries Apply 异步查询结果的最大连续错误重试次数。
	DefaultIaCAsyncMaxPollErrRetries = 5
	// DefaultIaCAsyncCancelGracePeriodSec 取消任务时等待远端停止的最长时间（秒）。
	DefaultIaCAsyncCancelGracePeriodSec = 30
	// DefaultIaCAsyncCancelGracePollIntervalSec 取消后等待远端停止期间的轮询间隔（秒）。
	DefaultIaCAsyncCancelGracePollIntervalSec = 1
)
