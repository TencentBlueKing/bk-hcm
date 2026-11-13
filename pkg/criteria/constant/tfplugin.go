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

import "time"

const (
	// TFPluginCoreProtocolVersion 是 go-plugin 自身的握手版本，与 Terraform 插件协议版本无关
	TFPluginCoreProtocolVersion = 1
	// TFPluginProtocolVersion 是当前接受的 Terraform 插件协议主版本
	// 协议 6 接入时另加常量
	TFPluginProtocolVersion = 5
	// TFPluginSchemaProtocolVersion 是 GetProviderSchema 对外文档的 protocol_version，不是插件握手主版本
	TFPluginSchemaProtocolVersion = "1.0"
	// TFPluginProviderName 是插件进程内的 dispense 名称
	// 协议 5 和协议 6 使用同一个名字，版本由 VersionedPlugins 的键区分
	// 该值必须与插件二进制注册的名字一致，官方 Provider 固定为 provider
	TFPluginProviderName = "provider"

	// TFPluginMagicCookieKey 与 TFPluginMagicCookieValue 是插件握手常量
	TFPluginMagicCookieKey   = "TF_PLUGIN_MAGIC_COOKIE"
	TFPluginMagicCookieValue = "d602bf8f470bc67ca7faa0386276bbdd4330efaf76d1a219cb4d6991ca9872b2"

	// TFPluginMaxGRPCMsgSize 是 gRPC 收发消息上限。
	TFPluginMaxGRPCMsgSize = 256 << 20

	// TFPluginStopProviderTimeout 是 StopProvider 的等待时间。超时后仍 Kill 进程，避免卡住服务退出。
	TFPluginStopProviderTimeout = 5 * time.Second

	// TFPluginDefaultMinPort 与 TFPluginDefaultMaxPort 是未配置端口范围时的握手端口。
	TFPluginDefaultMinPort = 40000
	TFPluginDefaultMaxPort = 40999
)

// TF 插件进程池默认配置与超时常量
const (
	// DefaultTFPluginPoolMaxProcesses 进程池默认最大进程数
	DefaultTFPluginPoolMaxProcesses = 4
	// DefaultTFPluginPoolMaxLeasesPerProcess 单进程默认最大并发 lease 数
	DefaultTFPluginPoolMaxLeasesPerProcess = 4
	// DefaultTFPluginPoolMinIdleProcesses 进程池默认最少空闲进程数
	DefaultTFPluginPoolMinIdleProcesses = 2
	// DefaultTFPluginPoolStartTimeout 拉起插件进程默认超时时间
	DefaultTFPluginPoolStartTimeout = 30 * time.Second
	// DefaultTFPluginPoolConfigureTimeout 配置插件进程默认超时时间
	DefaultTFPluginPoolConfigureTimeout = 30 * time.Second
	// DefaultTFPluginPoolIdleReclaimTimeout 空闲进程回收默认超时时间
	DefaultTFPluginPoolIdleReclaimTimeout = 10 * time.Minute
	// DefaultTFPluginPoolMaxConfigAge 单次配置可复用的默认最长时间
	DefaultTFPluginPoolMaxConfigAge = 30 * time.Minute
	// DefaultTFPluginPoolCheckInterval 进程池内部巡检默认周期
	DefaultTFPluginPoolCheckInterval = 30 * time.Second
	// DefaultTFPluginPoolSyncSeconds 同步已启用插件并建池/关池的默认周期（秒）
	DefaultTFPluginPoolSyncSeconds = 5

	// TFPluginRemovedPoolCloseTimeout 关闭已停用插件进程池的最长等待时间
	TFPluginRemovedPoolCloseTimeout = time.Minute
	// TFPluginPoolShutdownTimeout 服务退出时关闭全部进程池的最长等待时间
	TFPluginPoolShutdownTimeout = 10 * time.Second
)

// TF 插件进程池指标结果与状态常量
const (
	// TFPluginAcquireSuccess 申请进程名额成功
	TFPluginAcquireSuccess = "success"
	// TFPluginAcquireBusy 进程池无可用位置
	TFPluginAcquireBusy = "busy"
	// TFPluginAcquireWaitTimeout 等待同身份进程准备超时
	TFPluginAcquireWaitTimeout = "wait_timeout"
	// TFPluginAcquireBusinessError 插件配置校验或鉴权等业务错误
	TFPluginAcquireBusinessError = "business_error"
	// TFPluginAcquireProcessError 进程拉起或配置期间的进程侧错误
	TFPluginAcquireProcessError = "process_error"
	// TFPluginAcquireCanceled 调用方上下文取消
	TFPluginAcquireCanceled = "canceled"
	// TFPluginAcquireClosed 进程池已关闭
	TFPluginAcquireClosed = "closed"
	// TFPluginAcquireInvalidRequest 申请参数不合法
	TFPluginAcquireInvalidRequest = "invalid_request"

	// TFPluginDrainTriggered 成功触发一个进程进入腾位
	TFPluginDrainTriggered = "triggered"
	// TFPluginDrainLimited 腾位进程数已达上限
	TFPluginDrainLimited = "limited"
	// TFPluginDrainNoCandidate 无可腾位的运行中进程
	TFPluginDrainNoCandidate = "no_candidate"
)
