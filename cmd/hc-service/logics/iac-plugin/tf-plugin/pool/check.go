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
	"fmt"
	"slices"
	"time"

	"hcm/pkg/logs"
)

func (p *PluginPool) checkLoop() {
	defer p.wg.Done()

	ticker := time.NewTicker(p.cfg.PoolCheckInterval)
	defer ticker.Stop()

	p.checkOnce()
	for {
		select {
		case <-p.ctx.Done():
			return
		case <-ticker.C:
			p.checkOnce()
		}
	}
}

// checkOnce 一轮巡检：
//  1. 锁外检查进程是否退出、连接是否可用；
//  2. 删除已退出的进程（准备中的以"未执行"结束这次准备），关闭连接不可用的 running 进程；
//  3. 对齐保底进程数并回收超时空闲进程。
func (p *PluginPool) checkOnce() {
	procs := p.processesWithManager()

	var exited, unhealthy []*pluginProcess
	for _, proc := range procs {
		if proc.manager.Exited() {
			exited = append(exited, proc)
			continue
		}
		if err := proc.manager.CheckHealth(); err != nil {
			logs.Warnf("check plugin %s process %d health failed, err: %v", p.pluginName, proc.id, err)
			unhealthy = append(unhealthy, proc)
		}
	}

	p.poolLock.Lock()
	defer p.poolLock.Unlock()

	if p.closed {
		return
	}

	for _, proc := range exited {
		if p.procs[proc.id] != proc {
			continue
		}
		logs.Warnf("plugin %s process %d exited in state %s", p.pluginName, proc.id, proc.state)
		delete(p.procs, proc.id)
		p.finishPrepareLocked(proc, fmt.Errorf("%w: plugin %s process exited while preparing", ErrPoolBusy,
			p.pluginName))
		if proc.state != stateClosing && proc.manager != nil {
			p.wg.Add(1)
			go p.retryCloseExited(proc)
		}
	}
	for _, proc := range unhealthy {
		if p.procs[proc.id] == proc && proc.state == stateRunning {
			p.closeProcessLocked(proc)
		}
	}

	p.reconcileIdleLocked(p.now())
}

func (p *PluginPool) retryCloseExited(proc *pluginProcess) {
	defer p.wg.Done()

	if err := proc.manager.Close(); err != nil {
		logs.Warnf("close exited plugin %s process %d failed, err: %v", p.pluginName, proc.id, err)
	}
}

func (p *PluginPool) processesWithManager() []*pluginProcess {
	p.poolLock.Lock()
	defer p.poolLock.Unlock()

	if p.closed {
		return nil
	}

	procs := make([]*pluginProcess, 0, len(p.procs))
	for _, proc := range p.procs {
		if proc.manager != nil {
			procs = append(procs, proc)
		}
	}
	return procs
}

// reconcileIdleLocked 让池内活跃进程数向 MinIdleProcesses 对齐：少了补建，多了回收空闲超时的。
//
// 活跃进程指未进入 closing 的进程（包含 running、configuring、starting），无论是否正在处理请求；
// 只要活跃进程数已达到 MinIdleProcesses 就不再额外补建。回收只处理超出下限的部分且仅回收空闲超时进程，
// 空闲最久的先回收，保证回收后活跃进程数不低于下限。
func (p *PluginPool) reconcileIdleLocked(now time.Time) {
	active := 0
	var expired []*pluginProcess
	for _, proc := range p.procs {
		if proc.state != stateClosing {
			active++
		}
		if proc.idle() && now.Sub(proc.idleSince) >= p.cfg.IdleReclaimTimeout {
			expired = append(expired, proc)
		}
	}

	if active < p.cfg.MinIdleProcesses {
		n := min(p.cfg.MinIdleProcesses-active, p.cfg.MaxProcesses-len(p.procs))
		for i := 0; i < n; i++ {
			p.startCreateLocked(nil)
		}
		return
	}

	slices.SortFunc(expired, compareIdle)
	n := min(active-p.cfg.MinIdleProcesses, len(expired))
	for _, proc := range expired[:n] {
		p.closeProcessLocked(proc)
	}
}
