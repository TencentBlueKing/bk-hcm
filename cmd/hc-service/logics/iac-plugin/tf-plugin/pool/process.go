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

import (
	"time"

	"hcm/cmd/hc-service/logics/tfruntime"
	"hcm/cmd/hc-service/logics/tfruntime/executor"
)

type procState string

const (
	stateStarting    procState = "starting"
	stateConfiguring procState = "configuring"
	stateRunning     procState = "running"
	stateClosing     procState = "closing"
)

// binding holds the plugin instance identity and provider configuration bound to a process.
type binding struct {
	config     map[string]any
	identity   string
	configHash string
	key        string
	boundAt    time.Time
}

func (b *binding) logKey() string {
	if b == nil {
		return "-"
	}
	return b.identity
}

func (b *binding) valid(now time.Time, maxAge time.Duration) bool {
	return b != nil && !b.boundAt.IsZero() && now.Before(b.boundAt.Add(maxAge))
}

// prepare signals completion of a process start/configure operation.
type prepare struct {
	done     chan struct{}
	err      error
	deadline time.Time
}

func newPrepare(deadline time.Time) *prepare {
	return &prepare{done: make(chan struct{}), deadline: deadline}
}

// pluginProcess represents a managed plugin process in the pool, guarded by poolLock.
type pluginProcess struct {
	id        uint64
	state     procState
	binding   *binding
	inflight  int
	draining  bool
	prep      *prepare
	idleSince time.Time
	manager   *tfruntime.ProcessManager
	exec      executor.Executor
}

func (proc *pluginProcess) idle() bool {
	return proc.state == stateRunning && proc.inflight == 0 && !proc.draining
}
