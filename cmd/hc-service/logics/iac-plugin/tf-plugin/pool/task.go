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
	"context"
	"errors"
	"fmt"
	"time"

	"hcm/cmd/hc-service/logics/tfruntime"
	"hcm/cmd/hc-service/logics/tfruntime/codec"
	"hcm/cmd/hc-service/logics/tfruntime/executor"
	"hcm/pkg/criteria/constant"
	"hcm/pkg/kit"
	"hcm/pkg/logs"
)

func (p *PluginPool) startCreateLocked(target *binding) *pluginProcess {
	p.procSeq++
	proc := &pluginProcess{id: p.procSeq, state: stateStarting, binding: target}
	p.procs[proc.id] = proc
	if target != nil {
		proc.prep = newPrepare(p.now().Add(p.cfg.StartTimeout + p.cfg.ConfigureTimeout))
	}

	p.wg.Add(1)
	go p.runCreate(proc)
	return proc
}

func (p *PluginPool) startConfigureLocked(proc *pluginProcess, target *binding) {
	proc.binding = target
	proc.state = stateConfiguring
	proc.prep = newPrepare(p.now().Add(p.cfg.ConfigureTimeout))
	p.wg.Add(1)
	go p.runConfigure(proc, proc.exec, target.config)
}

func (p *PluginPool) finishPrepareLocked(proc *pluginProcess, err error) {
	if proc.prep == nil {
		return
	}
	proc.prep.err = err
	close(proc.prep.done)
	proc.prep = nil
}

func (p *PluginPool) unavailableError(stage string, err error) error {
	return fmt.Errorf("%w: %s plugin %s process failed: %w", ErrPoolBusy, stage, p.pluginName, err)
}

func (p *PluginPool) runCreate(proc *pluginProcess) {
	defer p.wg.Done()

	kt, cancel := p.taskKit(p.cfg.StartTimeout)
	defer cancel()

	manager, exec, err := p.startProcess(kt)
	p.finishCreate(proc, manager, exec, err, kt)
}

func (p *PluginPool) startProcess(kt *kit.Kit) (*tfruntime.ProcessManager, executor.Executor, error) {
	manager := tfruntime.NewProcessManager(p.pluginName, p.execPath, nil, "", "")
	manager.SetValueCodec(codec.Codec{})
	manager.DisableShutdownWatch()

	exec, err := manager.Start(kt.Ctx)
	if err == nil && exec == nil {
		err = errors.New("start returned nil executor")
	}
	return manager, exec, err
}

func (p *PluginPool) finishCreate(proc *pluginProcess, manager *tfruntime.ProcessManager, exec executor.Executor,
	err error, kt *kit.Kit) {

	p.poolLock.Lock()
	defer p.poolLock.Unlock()

	proc.manager = manager
	proc.exec = exec

	switch {
	case err != nil:
		logs.Errorf("start plugin %s process %d failed, err: %v, rid: %s", p.pluginName, proc.id, err, kt.Rid)
		p.finishPrepareLocked(proc, p.unavailableError("start", err))
		delete(p.procs, proc.id)

	case p.closed:
		p.finishPrepareLocked(proc, ErrPoolClosed)
		p.closeProcessLocked(proc)

	case proc.binding == nil:
		proc.state = stateRunning
		proc.idleSince = p.now()

	default:
		proc.state = stateConfiguring
		p.wg.Add(1)
		go p.runConfigure(proc, proc.exec, proc.binding.config)
	}
}

func (p *PluginPool) runConfigure(proc *pluginProcess, exec executor.Executor, config map[string]any) {
	defer p.wg.Done()

	kt, cancel := p.taskKit(p.cfg.ConfigureTimeout)
	defer cancel()

	_, err := exec.ConfigureProvider(kt.Ctx, config)
	p.finishConfigure(proc, err, kt)
}

func (p *PluginPool) finishConfigure(proc *pluginProcess, err error, kt *kit.Kit) {
	p.poolLock.Lock()
	defer p.poolLock.Unlock()

	if p.procs[proc.id] != proc {
		return
	}

	switch {
	case p.closed:
		p.finishPrepareLocked(proc, ErrPoolClosed)
		p.closeProcessLocked(proc)

	case err == nil:
		now := p.now()
		proc.binding.boundAt = now
		proc.state = stateRunning
		proc.idleSince = now
		p.finishPrepareLocked(proc, nil)
		logs.Infof("plugin %s process %d configured, key: %s, rid: %s", p.pluginName, proc.id,
			proc.binding.logKey(), kt.Rid)

	case isBusinessError(err):
		logs.Errorf("configure plugin %s rejected, err: %v, key: %s, process: %d, rid: %s", p.pluginName,
			err, proc.binding.logKey(), proc.id, kt.Rid)
		p.finishPrepareLocked(proc, fmt.Errorf("configure plugin %s failed: %w", p.pluginName, err))
		proc.binding = nil
		proc.state = stateRunning
		proc.idleSince = p.now()

	default:
		logs.Errorf("configure plugin %s process %d failed, err: %v, rid: %s", p.pluginName, proc.id, err, kt.Rid)
		p.finishPrepareLocked(proc, p.unavailableError("configure", err))
		p.closeProcessLocked(proc)
	}
}

func (p *PluginPool) closeProcessLocked(proc *pluginProcess) {
	proc.state = stateClosing
	proc.binding = nil
	proc.draining = false

	if proc.manager == nil {
		delete(p.procs, proc.id)
		return
	}

	p.wg.Add(1)
	go p.runClose(proc)
}

func (p *PluginPool) runClose(proc *pluginProcess) {
	defer p.wg.Done()

	err := proc.manager.Close()
	exited := err == nil || proc.manager.Exited()

	p.poolLock.Lock()
	defer p.poolLock.Unlock()

	if !exited {
		logs.Errorf("close plugin %s process %d failed, err: %v", p.pluginName, proc.id, err)
		return
	}

	logs.Infof("plugin %s process %d closed", p.pluginName, proc.id)
	delete(p.procs, proc.id)
}

func (p *PluginPool) taskKit(timeout time.Duration) (*kit.Kit, context.CancelFunc) {
	kt := kit.New()
	ctx, cancel := context.WithTimeout(p.ctx, timeout)
	kt.Ctx = context.WithValue(ctx, constant.RidKey, kt.Rid)
	return kt, cancel
}

func isBusinessError(err error) bool {
	return errors.Is(err, executor.ErrDiagnostic) || errors.Is(err, executor.ErrInvalidConfig)
}
