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
	"testing"
	"time"

	"hcm/cmd/hc-service/logics/tfruntime/executor"
	"hcm/pkg/criteria/constant"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

var baseTime = time.Date(2026, 10, 23, 10, 0, 0, 0, time.UTC)

// testNow 用例里的当前时间。
var testNow = baseTime.Add(time.Hour)

// procSpec 手工构造的进程。idle 为空闲起始相对 baseTime 的偏移，boundAgo 为配置生效距 now 的时长；
// starting / configuring 且有 key 时视为正在为请求准备，prepLeft 为距准备截止时间的剩余时长（<=0 表示已过期）。
type procSpec struct {
	id       uint64
	state    procState
	key      string // 空表示未配置
	boundAgo time.Duration
	inflight int
	draining bool
	prepLeft time.Duration
	idle     time.Duration
}

func pickPool(t *testing.T, maxProcs, maxLeases int, specs ...procSpec) *PluginPool {
	t.Helper()

	// 只测选进程规则，不经过 NewPluginPool：它会启动后台协程预热进程，与这里手工构造的进程表互相干扰。
	p := &PluginPool{
		cfg:   PoolConfig{MaxProcesses: maxProcs, MaxLeasesPerProcess: maxLeases, MaxConfigAge: 30 * time.Minute},
		now:   func() time.Time { return testNow },
		ctx:   context.Background(),
		procs: make(map[uint64]*pluginProcess),
	}

	for _, s := range specs {
		proc := &pluginProcess{id: s.id, state: s.state, inflight: s.inflight, draining: s.draining,
			idleSince: baseTime.Add(s.idle)}
		if s.key != "" {
			proc.binding = &binding{key: s.key, identity: s.key}
			switch s.state {
			case stateRunning:
				proc.binding.boundAt = testNow.Add(-s.boundAgo)
			case stateStarting, stateConfiguring:
				proc.prep = newPrepare(testNow.Add(s.prepLeft))
			}
		}
		p.procs[s.id] = proc
	}
	return p
}

// pickCase 是 pickLocked 的一条期望。
type pickCase struct {
	name      string
	maxProcs  int
	maxLeases int
	procs     []procSpec
	wantAct   action
	wantProc  uint64
}

func runPickCases(t *testing.T, cases []pickCase) {
	t.Helper()
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			p := pickPool(t, c.maxProcs, c.maxLeases, c.procs...)

			proc, act := p.pickLocked(testNow, "A")
			assert.Equal(t, c.wantAct, act)
			if c.wantProc == 0 {
				assert.Nil(t, proc)
				return
			}
			require.NotNil(t, proc)
			assert.Equal(t, c.wantProc, proc.id)
		})
	}
}

func TestPickMatchedProcess(t *testing.T) {
	fresh := time.Minute
	expired := time.Hour

	runPickCases(t, []pickCase{
		{
			name: "empty pool creates", maxProcs: 2, maxLeases: 1,
			wantAct: actionCreate,
		},
		{
			name: "rule 1 matched with free slot", maxProcs: 2, maxLeases: 2,
			procs: []procSpec{
				{id: 1, state: stateRunning, key: "B", boundAgo: fresh},
				{id: 2, state: stateRunning, key: "A", boundAgo: fresh, inflight: 1},
			},
			wantAct: actionDeliver, wantProc: 2,
		},
		{
			name: "rule 1 prefers higher inflight to concentrate", maxProcs: 3, maxLeases: 3,
			procs: []procSpec{
				{id: 1, state: stateRunning, key: "A", boundAgo: fresh, inflight: 1},
				{id: 2, state: stateRunning, key: "A", boundAgo: fresh, inflight: 2},
			},
			wantAct: actionDeliver, wantProc: 2,
		},
		{
			name: "rule 1 skips full process when concentrating", maxProcs: 3, maxLeases: 3,
			procs: []procSpec{
				{id: 1, state: stateRunning, key: "A", boundAgo: fresh, inflight: 3},
				{id: 2, state: stateRunning, key: "A", boundAgo: fresh, inflight: 1},
			},
			wantAct: actionDeliver, wantProc: 2,
		},
		{
			name: "rule 1 prefers newer boundAt on same inflight", maxProcs: 3, maxLeases: 3,
			procs: []procSpec{
				{id: 1, state: stateRunning, key: "A", boundAgo: 2 * time.Minute, inflight: 1},
				{id: 2, state: stateRunning, key: "A", boundAgo: time.Minute, inflight: 1},
			},
			wantAct: actionDeliver, wantProc: 2,
		},
		{
			name: "rule 1 tie breaks by id", maxProcs: 3, maxLeases: 3,
			procs: []procSpec{
				{id: 3, state: stateRunning, key: "A", boundAgo: fresh, inflight: 1},
				{id: 2, state: stateRunning, key: "A", boundAgo: fresh, inflight: 1},
			},
			wantAct: actionDeliver, wantProc: 2,
		},
		{
			name: "rule 1 beats idle unbound", maxProcs: 3, maxLeases: 2,
			procs: []procSpec{
				{id: 1, state: stateRunning},
				{id: 2, state: stateRunning, key: "A", boundAgo: fresh, inflight: 1},
			},
			wantAct: actionDeliver, wantProc: 2,
		},
		{
			name: "rule 1 beats waiting for preparing same key", maxProcs: 3, maxLeases: 2,
			procs: []procSpec{
				{id: 1, state: stateConfiguring, key: "A", prepLeft: time.Minute},
				{id: 2, state: stateRunning, key: "A", boundAgo: fresh, inflight: 1},
			},
			wantAct: actionDeliver, wantProc: 2,
		},
		{
			name: "draining same key process is not delivered", maxProcs: 1, maxLeases: 3,
			procs: []procSpec{
				{id: 1, state: stateRunning, key: "A", boundAgo: fresh, inflight: 1, draining: true},
			},
			wantAct: actionBusy,
		},
		{
			name: "full matched process is busy", maxProcs: 1, maxLeases: 1,
			procs: []procSpec{
				{id: 1, state: stateRunning, key: "A", boundAgo: fresh, inflight: 1},
			},
			wantAct: actionBusy,
		},
		{
			name: "expired match falls to rule 3 on the same process", maxProcs: 1, maxLeases: 1,
			procs: []procSpec{
				{id: 1, state: stateRunning, key: "A", boundAgo: expired},
			},
			wantAct: actionConfigure, wantProc: 1,
		},
		{
			name: "expired busy process is neither delivered nor reconfigured", maxProcs: 1, maxLeases: 2,
			procs: []procSpec{
				{id: 1, state: stateRunning, key: "A", boundAgo: expired, inflight: 1},
			},
			wantAct: actionBusy,
		},
	})
}

func TestPickPrepareAndReconfigure(t *testing.T) {
	fresh := time.Minute

	runPickCases(t, []pickCase{
		{
			name: "rule 2 waits for preparing same key", maxProcs: 2, maxLeases: 2,
			procs: []procSpec{
				{id: 1, state: stateConfiguring, key: "A", prepLeft: time.Minute},
				{id: 2, state: stateRunning},
			},
			wantAct: actionWait, wantProc: 1,
		},
		{
			name: "rule 2 prefers smaller id", maxProcs: 2, maxLeases: 1,
			procs: []procSpec{
				{id: 2, state: stateStarting, key: "A", prepLeft: time.Minute},
				{id: 1, state: stateConfiguring, key: "A", prepLeft: time.Minute},
			},
			wantAct: actionWait, wantProc: 1,
		},
		{
			name: "rule 2 skips preparation past deadline", maxProcs: 2, maxLeases: 1,
			procs: []procSpec{
				{id: 1, state: stateStarting, key: "A", prepLeft: -time.Second},
			},
			wantAct: actionCreate,
		},
		{
			name: "rule 2 ignores preparing other key", maxProcs: 1, maxLeases: 1,
			procs: []procSpec{
				{id: 1, state: stateConfiguring, key: "B", prepLeft: time.Minute},
			},
			wantAct: actionBusy,
		},
		{
			name: "rule 3 prefers unbound over other config", maxProcs: 2, maxLeases: 1,
			procs: []procSpec{
				{id: 1, state: stateRunning, key: "B", boundAgo: fresh, idle: -time.Hour},
				{id: 2, state: stateRunning},
			},
			wantAct: actionConfigure, wantProc: 2,
		},
		{
			name: "rule 3 prefers longest idle", maxProcs: 2, maxLeases: 1,
			procs: []procSpec{
				{id: 1, state: stateRunning, idle: time.Minute},
				{id: 2, state: stateRunning, idle: 0},
			},
			wantAct: actionConfigure, wantProc: 2,
		},
		{
			name: "rule 3 reconfigures longest idle other config", maxProcs: 2, maxLeases: 1,
			procs: []procSpec{
				{id: 1, state: stateRunning, key: "B", boundAgo: fresh, idle: time.Minute},
				{id: 2, state: stateRunning, key: "C", boundAgo: fresh, idle: 0},
			},
			wantAct: actionConfigure, wantProc: 2,
		},
		{
			name: "busy process with other config is not reconfigured", maxProcs: 1, maxLeases: 2,
			procs: []procSpec{
				{id: 1, state: stateRunning, key: "B", boundAgo: fresh, inflight: 1},
			},
			wantAct: actionBusy,
		},
		{
			name: "closing process occupies capacity", maxProcs: 1, maxLeases: 1,
			procs: []procSpec{
				{id: 1, state: stateClosing},
			},
			wantAct: actionBusy,
		},
	})
}

func TestPickDrain(t *testing.T) {
	cases := []struct {
		name       string
		maxProcs   int
		procs      []procSpec
		wantResult string
		wantProc   uint64
	}{
		{
			name: "picks lowest inflight", maxProcs: 4,
			procs: []procSpec{
				{id: 1, state: stateRunning, key: "A", inflight: 5},
				{id: 2, state: stateRunning, key: "B", inflight: 2},
				{id: 3, state: stateRunning, key: "C", inflight: 9},
				{id: 4, state: stateRunning, key: "D", inflight: 2},
			},
			wantResult: constant.TFPluginDrainTriggered, wantProc: 2,
		},
		{
			name: "limited at half of max processes", maxProcs: 4,
			procs: []procSpec{
				{id: 1, state: stateRunning, key: "A", inflight: 5, draining: true},
				{id: 2, state: stateRunning, key: "B", inflight: 2, draining: true},
				{id: 3, state: stateRunning, key: "C", inflight: 9},
			},
			wantResult: constant.TFPluginDrainLimited,
		},
		{
			name: "single process pool can drain", maxProcs: 1,
			procs: []procSpec{
				{id: 1, state: stateRunning, key: "A", inflight: 3},
			},
			wantResult: constant.TFPluginDrainTriggered, wantProc: 1,
		},
		{
			name: "skips draining and non running processes", maxProcs: 4,
			procs: []procSpec{
				{id: 1, state: stateRunning, key: "A", inflight: 1, draining: true},
				{id: 2, state: stateConfiguring, key: "B", prepLeft: time.Minute},
				{id: 3, state: stateClosing, inflight: 1},
				{id: 4, state: stateRunning, key: "D", inflight: 7},
			},
			wantResult: constant.TFPluginDrainTriggered, wantProc: 4,
		},
		{
			name: "no candidate", maxProcs: 2,
			procs: []procSpec{
				{id: 1, state: stateStarting, key: "A", prepLeft: time.Minute},
				{id: 2, state: stateClosing},
			},
			wantResult: constant.TFPluginDrainNoCandidate,
		},
	}

	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			p := pickPool(t, c.maxProcs, 10, c.procs...)

			proc, result := p.pickDrainLocked()
			assert.Equal(t, c.wantResult, result)
			if c.wantProc == 0 {
				assert.Nil(t, proc)
				return
			}
			require.NotNil(t, proc)
			assert.Equal(t, c.wantProc, proc.id)
		})
	}
}

// TestReleaseFinishesDrain 腾位中的进程最后一个 lease 归还后解绑，成为未配置的空闲进程；之前的归还只递减。
func TestReleaseFinishesDrain(t *testing.T) {
	p := pickPool(t, 1, 3, procSpec{id: 1, state: stateRunning, key: "A", boundAgo: time.Minute, inflight: 2,
		draining: true})
	proc := p.procs[1]

	first := &Lease{pool: p, procID: 1, acquiredAt: testNow}
	second := &Lease{pool: p, procID: 1, acquiredAt: testNow}

	first.Release()
	assert.Equal(t, 1, proc.inflight)
	assert.True(t, proc.draining)
	assert.NotNil(t, proc.binding)

	second.Release()
	second.Release()
	assert.Equal(t, 0, proc.inflight, "repeated release is ignored")
	assert.False(t, proc.draining)
	assert.Nil(t, proc.binding)
	assert.True(t, proc.idle())

	_, act := p.pickLocked(testNow, "B")
	assert.Equal(t, actionConfigure, act, "drained process is reused by another identity")
}

// TestFinishPrepareOnce 完成信号只关闭一次，后到的结果不覆盖先到的。
func TestFinishPrepareOnce(t *testing.T) {
	p := pickPool(t, 1, 1, procSpec{id: 1, state: stateConfiguring, key: "A", prepLeft: time.Minute})
	proc := p.procs[1]
	prep := proc.prep

	first := errors.New("process exited")
	p.finishPrepareLocked(proc, first)
	p.finishPrepareLocked(proc, nil)

	select {
	case <-prep.done:
	default:
		t.Fatal("prepare should be done")
	}
	assert.Same(t, first, prep.err)
	assert.Nil(t, proc.prep)
}

func TestErrorClassification(t *testing.T) {
	p := &PluginPool{pluginName: "tcloud"}

	unavailable := p.unavailableError("configure", context.DeadlineExceeded)
	assert.ErrorIs(t, unavailable, ErrPoolBusy)
	assert.ErrorIs(t, unavailable, context.DeadlineExceeded)
	assert.Equal(t, constant.TFPluginAcquireProcessError, acquireFailure(unavailable))

	assert.Equal(t, constant.TFPluginAcquireBusy, acquireFailure(ErrPoolBusy))
	assert.Equal(t, constant.TFPluginAcquireClosed, acquireFailure(ErrPoolClosed))

	business := errors.Join(errors.New("configure plugin tcloud failed"), executor.ErrDiagnostic)
	assert.NotErrorIs(t, business, ErrPoolBusy)
	assert.Equal(t, constant.TFPluginAcquireBusinessError, acquireFailure(business))

	_, err := newBinding("", map[string]any{"secret_id": "x"})
	assert.ErrorIs(t, err, ErrInvalidRequest)
	assert.NotErrorIs(t, err, ErrPoolBusy)
	assert.Equal(t, constant.TFPluginAcquireInvalidRequest, acquireFailure(err))
}

func TestNewBinding(t *testing.T) {
	c1 := map[string]any{"secret_id": "id", "secret_key": "k1"}
	c2 := map[string]any{"secret_id": "id", "secret_key": "k2"}

	a, err := newBinding("I1", c1)
	require.NoError(t, err)
	same, err := newBinding("I1", map[string]any{"secret_key": "k1", "secret_id": "id"})
	require.NoError(t, err)
	rotated, err := newBinding("I1", c2)
	require.NoError(t, err)
	other, err := newBinding("I2", c1)
	require.NoError(t, err)

	assert.Equal(t, a.key, same.key, "key order does not matter")
	assert.NotEqual(t, a.key, rotated.key, "rotated credentials do not reuse old process")
	assert.NotEqual(t, a.key, other.key, "different instance does not reuse process")
	assert.Equal(t, a.configHash, other.configHash)
	assert.Equal(t, "I1", a.logKey(), "log only carries the identity")
}

func TestPoolConfigDefaults(t *testing.T) {
	cfg := PoolConfig{MaxProcesses: 4}
	cfg.trySetDefault()
	require.NoError(t, cfg.Validate())
	assert.Equal(t, constant.DefaultTFPluginPoolStartTimeout, cfg.StartTimeout)
	assert.Equal(t, 2, cfg.drainLimit())

	one := PoolConfig{MaxProcesses: 1, MinIdleProcesses: 1}
	one.trySetDefault()
	require.NoError(t, one.Validate())
	assert.Equal(t, 1, one.drainLimit())

	negative := PoolConfig{MaxProcesses: 4, StartTimeout: -time.Second}
	negative.trySetDefault()
	assert.Error(t, negative.Validate())
}

func TestBindingValid(t *testing.T) {
	now := baseTime
	age := time.Minute

	var nilBinding *binding
	assert.False(t, nilBinding.valid(now, age))

	configuring := &binding{key: "A"}
	assert.False(t, configuring.valid(now, age), "configuring binding is not effective")

	effective := &binding{key: "A", boundAt: now.Add(-30 * time.Second)}
	assert.True(t, effective.valid(now, age))

	boundary := &binding{key: "A", boundAt: now.Add(-age)}
	assert.False(t, boundary.valid(now, age), "expires exactly at maxConfigAge")
}
