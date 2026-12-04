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
	"cmp"
	"time"

	"hcm/pkg/criteria/constant"
	"hcm/pkg/logs"
	"hcm/pkg/metrics"
)

type action uint8

const (
	actionBusy action = iota
	actionDeliver
	actionWait
	actionConfigure
	actionCreate
)

// pickLocked selects a process for key by priority:
// 1. running process with matching valid key and free lease slot;
// 2. starting/configuring process preparing for the same key before deadline;
// 3. idle running process (unbound/expired preferred over bound to another key);
// 4. create a new process if below MaxProcesses.
func (p *PluginPool) pickLocked(now time.Time, key string) (*pluginProcess, action) {
	if proc := p.pickMatchedLocked(now, key); proc != nil {
		return proc, actionDeliver
	}
	if proc := p.pickPreparingLocked(now, key); proc != nil {
		return proc, actionWait
	}
	if proc := p.pickIdleLocked(now); proc != nil {
		return proc, actionConfigure
	}
	if len(p.procs) < p.cfg.MaxProcesses {
		return nil, actionCreate
	}
	return nil, actionBusy
}

func (p *PluginPool) pickMatchedLocked(now time.Time, key string) *pluginProcess {
	var best *pluginProcess
	for _, proc := range p.procs {
		if proc.state != stateRunning || proc.draining || proc.inflight >= p.cfg.MaxLeasesPerProcess ||
			!proc.binding.valid(now, p.cfg.MaxConfigAge) || proc.binding.key != key {
			continue
		}
		if best == nil || betterMatch(proc, best) {
			best = proc
		}
	}
	return best
}

func betterMatch(a, b *pluginProcess) bool {
	if a.inflight != b.inflight {
		return a.inflight > b.inflight
	}
	if !a.binding.boundAt.Equal(b.binding.boundAt) {
		return a.binding.boundAt.After(b.binding.boundAt)
	}
	return a.id < b.id
}

func (p *PluginPool) pickPreparingLocked(now time.Time, key string) *pluginProcess {
	var best *pluginProcess
	for _, proc := range p.procs {
		if proc.prep == nil || !now.Before(proc.prep.deadline) || proc.binding == nil || proc.binding.key != key {
			continue
		}
		if best == nil || proc.id < best.id {
			best = proc
		}
	}
	return best
}

func (p *PluginPool) pickIdleLocked(now time.Time) *pluginProcess {
	var best *pluginProcess
	for _, proc := range p.procs {
		if !proc.idle() {
			continue
		}
		if best == nil || p.betterIdle(now, proc, best) {
			best = proc
		}
	}
	return best
}

func (p *PluginPool) betterIdle(now time.Time, a, b *pluginProcess) bool {
	aValid := a.binding.valid(now, p.cfg.MaxConfigAge)
	bValid := b.binding.valid(now, p.cfg.MaxConfigAge)
	if aValid != bValid {
		return !aValid
	}
	return compareIdle(a, b) < 0
}

func compareIdle(a, b *pluginProcess) int {
	return cmp.Or(a.idleSince.Compare(b.idleSince), cmp.Compare(a.id, b.id))
}

func (p *PluginPool) newLeaseLocked(proc *pluginProcess) *Lease {
	proc.inflight++
	return &Lease{pool: p, procID: proc.id, exec: proc.exec, acquiredAt: p.now()}
}

func (p *PluginPool) triggerDrainLocked() {
	proc, result := p.pickDrainLocked()
	if proc != nil {
		proc.draining = true
		logs.Infof("plugin %s process %d starts draining, identity: %s, inflight: %d", p.pluginName, proc.id,
			proc.binding.logKey(), proc.inflight)
	}
	metrics.IncPluginPoolDrain(p.pluginName, result)
}

func (p *PluginPool) pickDrainLocked() (*pluginProcess, string) {
	draining := 0
	var target *pluginProcess
	for _, proc := range p.procs {
		if proc.draining {
			draining++
			continue
		}
		if proc.state != stateRunning || proc.inflight == 0 {
			continue
		}
		if target == nil || betterDrain(proc, target) {
			target = proc
		}
	}

	switch {
	case draining >= p.cfg.drainLimit():
		return nil, constant.TFPluginDrainLimited
	case target == nil:
		return nil, constant.TFPluginDrainNoCandidate
	default:
		return target, constant.TFPluginDrainTriggered
	}
}

func betterDrain(a, b *pluginProcess) bool {
	if a.inflight != b.inflight {
		return a.inflight < b.inflight
	}
	return a.id < b.id
}
