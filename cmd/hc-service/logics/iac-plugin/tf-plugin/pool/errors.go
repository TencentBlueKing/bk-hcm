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

package pool

import "errors"

var (
	// ErrPoolClosed indicates the plugin process pool has been closed.
	ErrPoolClosed = errors.New("plugin process pool is closed")
	// ErrPoolBusy indicates no process is available on this replica and the request was not executed.
	ErrPoolBusy = errors.New("plugin process pool is busy, request not executed")
	// ErrInvalidRequest indicates invalid Acquire parameters.
	ErrInvalidRequest = errors.New("invalid plugin process acquire request")
	// ErrPluginNotEnabled indicates the plugin has no active pool on this replica.
	ErrPluginNotEnabled = errors.New("plugin is not enabled on this replica")
	// ErrLeaseReleased indicates the lease has already been released.
	ErrLeaseReleased = errors.New("plugin process lease has been released")
)

// IsNotExecuted 判断错误是否表示请求没有在本副本执行，调用方可换副本重试。
func IsNotExecuted(err error) bool {
	return errors.Is(err, ErrPoolBusy) || errors.Is(err, ErrPluginNotEnabled) || errors.Is(err, ErrPoolClosed)
}
