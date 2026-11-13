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
//  3. 补足或回收空闲进程。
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
	}
	for _, proc := range unhealthy {
		if p.procs[proc.id] == proc && proc.state == stateRunning {
			p.closeProcessLocked(proc)
		}
	}

	p.reconcileIdleLocked(p.now())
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

// reconcileIdleLocked 让空闲进程数回到 MinIdleProcesses：少了补建，多了回收超时的。
//
// 空闲进程指 running、没有在途 lease 且不在腾位的进程，不论是否已配置；预热中（starting 且未绑定）的进程
// 拉起后就是空闲进程，也计入。回收只处理超出下限的部分，空闲最久的先回收，所以回收后空闲数不会低于下限。
func (p *PluginPool) reconcileIdleLocked(now time.Time) {
	idle := 0
	var expired []*pluginProcess
	for _, proc := range p.procs {
		switch {
		case proc.idle():
			idle++
			if now.Sub(proc.idleSince) >= p.cfg.IdleReclaimTimeout {
				expired = append(expired, proc)
			}
		case proc.state == stateStarting && proc.binding == nil:
			idle++
		}
	}

	if idle < p.cfg.MinIdleProcesses {
		n := min(p.cfg.MinIdleProcesses-idle, p.cfg.MaxProcesses-len(p.procs))
		for i := 0; i < n; i++ {
			p.startCreateLocked(nil)
		}
		return
	}

	slices.SortFunc(expired, compareIdle)
	n := min(idle-p.cfg.MinIdleProcesses, len(expired))
	for _, proc := range expired[:n] {
		p.closeProcessLocked(proc)
	}
}
