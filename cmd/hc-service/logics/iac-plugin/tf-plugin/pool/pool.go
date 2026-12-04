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

// Package pool manages Terraform provider plugin process pools.
package pool

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"time"

	"hcm/pkg/criteria/constant"
	"hcm/pkg/kit"
	"hcm/pkg/logs"
	"hcm/pkg/metrics"
)

// Options defines options for creating a PluginPool.
type Options struct {
	PluginName    string
	PluginVersion string
	ExecPath      string
	Config        PoolConfig
}

// PluginPool manages plugin processes for a single Terraform provider plugin.
type PluginPool struct {
	pluginName    string
	pluginVersion string
	execPath      string
	cfg           PoolConfig
	now           func() time.Time

	ctx    context.Context
	cancel context.CancelFunc
	wg     sync.WaitGroup

	poolLock sync.Mutex
	procs    map[uint64]*pluginProcess
	closed   bool
	procSeq  uint64
}

// NewPluginPool creates a plugin process pool and starts its health/idle check loop.
func NewPluginPool(opts Options) (*PluginPool, error) {
	if opts.PluginName == "" {
		return nil, errors.New("plugin name should not be empty")
	}
	if opts.ExecPath == "" {
		return nil, errors.New("plugin exec path should not be empty")
	}

	cfg := opts.Config
	cfg.trySetDefault()
	if err := cfg.Validate(); err != nil {
		return nil, fmt.Errorf("invalid pool config: %w", err)
	}

	ctx, cancel := context.WithCancel(context.Background())
	p := &PluginPool{
		pluginName:    opts.PluginName,
		pluginVersion: opts.PluginVersion,
		execPath:      opts.ExecPath,
		cfg:           cfg,
		now:           time.Now,
		ctx:           ctx,
		cancel:        cancel,
		procs:         make(map[uint64]*pluginProcess),
	}

	if err := metrics.RegisterPluginPoolStats(p.pluginName, p.stats); err != nil {
		logs.Errorf("register plugin %s pool stats metrics failed, err: %v", p.pluginName, err)
	}

	p.wg.Add(1)
	go p.checkLoop()
	return p, nil
}

// AcquireRequest defines parameters for acquiring a plugin process lease.
type AcquireRequest struct {
	InstanceID   string
	Config       map[string]any
	TriggerDrain bool
}

// Acquire acquires a configured process lease without queueing; returns ErrPoolBusy if no slot is available.
func (p *PluginPool) Acquire(kt *kit.Kit, req AcquireRequest) (*Lease, error) {
	if kt == nil {
		return nil, errors.New("kit should not be nil")
	}

	lease, result, err := p.acquire(kt, req)
	metrics.IncPluginPoolAcquire(p.pluginName, result)
	return lease, err
}

func (p *PluginPool) acquire(kt *kit.Kit, req AcquireRequest) (*Lease, string, error) {
	binding, err := newBinding(req.InstanceID, req.Config)
	if err != nil {
		return nil, constant.TFPluginAcquireInvalidRequest, err
	}

	lease, prep, err := p.tryAcquire(binding, req.TriggerDrain)
	switch {
	case err != nil:
		return nil, acquireFailure(err), err
	case lease != nil:
		return lease, constant.TFPluginAcquireSuccess, nil
	}
	return p.waitPrepare(kt, binding.key, prep)
}

func (p *PluginPool) tryAcquire(target *binding, triggerDrain bool) (*Lease, *prepare, error) {
	p.poolLock.Lock()
	defer p.poolLock.Unlock()

	if p.closed {
		return nil, nil, ErrPoolClosed
	}

	proc, act := p.pickLocked(p.now(), target.key)
	switch act {
	case actionDeliver:
		return p.newLeaseLocked(proc), nil, nil
	case actionWait:
		return nil, proc.prep, nil
	case actionConfigure:
		p.startConfigureLocked(proc, target)
		return nil, proc.prep, nil
	case actionCreate:
		return nil, p.startCreateLocked(target).prep, nil
	default:
		if triggerDrain {
			p.triggerDrainLocked()
		}
		return nil, nil, ErrPoolBusy
	}
}

func (p *PluginPool) waitPrepare(kt *kit.Kit, key string, prep *prepare) (*Lease, string, error) {
	ctx := kt.Ctx
	if ctx == nil {
		ctx = context.Background()
	}

	timer := time.NewTimer(prep.deadline.Sub(p.now()))
	defer timer.Stop()

	select {
	case <-prep.done:
	case <-ctx.Done():
		return nil, constant.TFPluginAcquireCanceled, ctx.Err()
	case <-timer.C:
		return nil, constant.TFPluginAcquireWaitTimeout, fmt.Errorf("%w: wait for plugin %s process to be prepared timeout",
			ErrPoolBusy, p.pluginName)
	}

	if prep.err != nil {
		return nil, acquireFailure(prep.err), prep.err
	}

	lease, err := p.takePrepared(key)
	if err != nil {
		return nil, acquireFailure(err), err
	}
	return lease, constant.TFPluginAcquireSuccess, nil
}

func (p *PluginPool) takePrepared(key string) (*Lease, error) {
	p.poolLock.Lock()
	defer p.poolLock.Unlock()

	if p.closed {
		return nil, ErrPoolClosed
	}

	proc := p.pickMatchedLocked(p.now(), key)
	if proc == nil {
		return nil, ErrPoolBusy
	}
	return p.newLeaseLocked(proc), nil
}

func (p *PluginPool) release(l *Lease) {
	metrics.ObservePluginPoolLeaseHold(p.pluginName, p.now().Sub(l.acquiredAt))

	p.poolLock.Lock()
	defer p.poolLock.Unlock()

	proc := p.procs[l.procID]
	if proc == nil {
		return
	}
	if proc.inflight <= 0 {
		logs.Errorf("release plugin %s process %d lease failed, no inflight lease, state: %s", p.pluginName, proc.id,
			proc.state)
		return
	}

	proc.inflight--
	if proc.state != stateRunning || proc.inflight > 0 {
		return
	}

	if proc.draining {
		logs.Infof("plugin %s process %d drained, unbound from %s", p.pluginName, proc.id, proc.binding.logKey())
		proc.draining = false
		proc.binding = nil
	}
	proc.idleSince = p.now()
}

// Close stops accepting new requests and closes all processes in the pool.
func (p *PluginPool) Close(ctx context.Context) error {
	if !p.shutdown() {
		return nil
	}
	logs.Infof("plugin %s process pool is closing", p.pluginName)

	done := make(chan struct{})
	go func() {
		p.wg.Wait()
		close(done)
	}()

	select {
	case <-done:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

func (p *PluginPool) shutdown() bool {
	p.poolLock.Lock()
	defer p.poolLock.Unlock()

	if p.closed {
		return false
	}
	p.closed = true
	if p.cancel != nil {
		p.cancel()
	}

	for _, proc := range p.procs {
		switch proc.state {
		case stateRunning:
			p.closeProcessLocked(proc)
		case stateStarting, stateConfiguring:
			p.finishPrepareLocked(proc, ErrPoolClosed)
		}
	}
	return true
}
