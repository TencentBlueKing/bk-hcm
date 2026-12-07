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
	"sync"
	"time"

	"hcm/cmd/hc-service/logics/iac-plugin/tf-plugin/discovery"
	"hcm/pkg/api/core"
	coreplugin "hcm/pkg/api/core/plugin"
	dsset "hcm/pkg/client/data-service"
	"hcm/pkg/criteria/constant"
	"hcm/pkg/criteria/enumor"
	"hcm/pkg/dal/dao/tools"
	"hcm/pkg/iacplugin"
	"hcm/pkg/kit"
	"hcm/pkg/logs"
	"hcm/pkg/metrics"
)

// PluginRegistryOptions defines options for creating a PluginRegistry.
type PluginRegistryOptions struct {
	Pool          PoolConfig
	Overrides     map[string]PoolOverride
	CheckInterval time.Duration
}

func (o PluginRegistryOptions) poolConfig(pluginName string) PoolConfig {
	if override, ok := o.Overrides[pluginName]; ok {
		return o.Pool.Override(override)
	}
	return o.Pool
}

// PluginRegistry manages process pools for all enabled local Terraform plugins on this replica.
type PluginRegistry struct {
	dataCli *dsset.Client
	entries map[string]discovery.PluginEntry
	opts    PluginRegistryOptions

	ctx    context.Context
	cancel context.CancelFunc
	wg     sync.WaitGroup

	mu     sync.RWMutex
	pools  map[string]*PluginPool
	closed bool
}

// NewPluginRegistry validates pool options and creates a PluginRegistry.
func NewPluginRegistry(dataCli *dsset.Client, entries map[string]discovery.PluginEntry,
	opts PluginRegistryOptions) (*PluginRegistry, error) {

	if dataCli == nil {
		return nil, errors.New("data service client should not be nil")
	}
	if opts.CheckInterval <= 0 {
		return nil, errors.New("registry check interval should be greater than 0")
	}

	opts.Pool.trySetDefault()
	if err := opts.Pool.Validate(); err != nil {
		return nil, fmt.Errorf("invalid pool config: %w", err)
	}
	for name := range opts.Overrides {
		cfg := opts.poolConfig(name)
		cfg.trySetDefault()
		if err := cfg.Validate(); err != nil {
			return nil, fmt.Errorf("invalid pool config of plugin %s: %w", name, err)
		}
	}

	ctx, cancel := context.WithCancel(context.Background())
	return &PluginRegistry{
		dataCli: dataCli,
		entries: entries,
		opts:    opts,
		ctx:     ctx,
		cancel:  cancel,
		pools:   make(map[string]*PluginPool),
	}, nil
}

// StartRefresh starts the background loop that creates or closes pools based on enabled plugins.
func (r *PluginRegistry) StartRefresh() {
	r.mu.Lock()
	defer r.mu.Unlock()

	if r.closed {
		return
	}

	r.wg.Add(1)
	go r.refreshLoop()
}

// GetPool returns the process pool for pluginName, or ErrPluginNotEnabled if unavailable.
func (r *PluginRegistry) GetPool(pluginName string) (*PluginPool, error) {
	r.mu.RLock()
	defer r.mu.RUnlock()

	p, ok := r.pools[pluginName]
	if !ok {
		return nil, ErrPluginNotEnabled
	}
	return p, nil
}

// Close stops background refresh and closes all pools.
func (r *PluginRegistry) Close(ctx context.Context) error {
	r.mu.Lock()
	if r.closed {
		r.mu.Unlock()
		return nil
	}
	r.closed = true
	pools := r.pools
	r.pools = make(map[string]*PluginPool)
	r.mu.Unlock()

	r.cancel()
	r.wg.Wait()

	return closePools(ctx, pools)
}

func (r *PluginRegistry) stats() map[string]metrics.PluginPoolStats {
	r.mu.RLock()
	defer r.mu.RUnlock()

	stats := make(map[string]metrics.PluginPoolStats, len(r.pools))
	for name, p := range r.pools {
		stats[name] = p.stats()
	}
	return stats
}

func (r *PluginRegistry) refreshLoop() {
	defer r.wg.Done()

	if unregister, err := metrics.RegisterPluginPoolStats(r.stats); err != nil {
		logs.Errorf("register plugin pool stats metrics failed, err: %v", err)
	} else {
		defer unregister()
	}

	r.refreshOnce()

	ticker := time.NewTicker(r.opts.CheckInterval)
	defer ticker.Stop()

	for {
		select {
		case <-r.ctx.Done():
			return
		case <-ticker.C:
			r.refreshOnce()
		}
	}
}

func (r *PluginRegistry) refreshOnce() {
	if len(r.entries) == 0 {
		return
	}

	kt := core.NewBackendKit()
	kt.Ctx = r.ctx

	names := make([]string, 0, len(r.entries))
	for name := range r.entries {
		names = append(names, name)
	}

	expr := tools.ExpressionAnd(
		tools.RuleEqual("protocol", enumor.IaCPluginProtocolTFProvider),
		tools.RuleIn("plugin_name", names),
	)
	records, err := r.dataCli.Global.IaCPlugin.ListAll(kt, expr, nil)
	if err != nil {
		logs.Warnf("list tf plugins failed, skip pool refresh this round, err: %v, rid: %s", err, kt.Rid)
		return
	}

	enabled, err := enabledPlugins(records)
	if err != nil {
		logs.Warnf("find enabled tf plugins failed, skip pool refresh this round, err: %v, rid: %s", err, kt.Rid)
		return
	}

	if err = r.refreshPools(kt, enabled); err != nil {
		logs.Errorf("close pools failed, err: %v, rid: %s", err, kt.Rid)
	}
}

func (r *PluginRegistry) refreshPools(kt *kit.Kit, enabled map[string]bool) error {
	r.mu.Lock()
	if r.closed {
		r.mu.Unlock()
		return nil
	}

	for _, entry := range r.entries {
		if !enabled[entry.PluginName] || r.pools[entry.PluginName] != nil {
			continue
		}
		p, err := NewPluginPool(Options{
			PluginName:    entry.PluginName,
			PluginVersion: entry.PluginVersion,
			ExecPath:      entry.ExecPath,
			Config:        r.opts.poolConfig(entry.PluginName),
		})
		if err != nil {
			logs.Errorf("create pool of plugin %s failed, err: %v, rid: %s", entry.PluginName, err, kt.Rid)
			continue
		}

		r.pools[entry.PluginName] = p
		logs.Infof("created process pool of plugin %s@%s, rid: %s", entry.PluginName, entry.PluginVersion, kt.Rid)
	}

	toClose := make(map[string]*PluginPool)
	for name, p := range r.pools {
		if !enabled[name] {
			toClose[name] = p
			delete(r.pools, name)
		}
	}
	r.mu.Unlock()

	if len(toClose) == 0 {
		return nil
	}

	closeCtx, cancel := context.WithTimeout(r.ctx, constant.TFPluginRemovedPoolCloseTimeout)
	defer cancel()
	return closePools(closeCtx, toClose)
}

func closePools(ctx context.Context, pools map[string]*PluginPool) error {
	var errs []error
	for name, p := range pools {
		if err := p.Close(ctx); err != nil {
			errs = append(errs, fmt.Errorf("close pool of plugin %s: %w", name, err))
		}
	}
	return errors.Join(errs...)
}

func enabledPlugins(records []coreplugin.IaCPlugin) (map[string]bool, error) {
	completed := make(map[string][]coreplugin.IaCPlugin)
	for _, rec := range records {
		if rec.Protocol != enumor.IaCPluginProtocolTFProvider {
			continue
		}
		if rec.State != enumor.IaCPluginStateEnabled && rec.State != enumor.IaCPluginStateDisabled {
			continue
		}
		completed[rec.PluginName] = append(completed[rec.PluginName], rec)
	}

	enabled := make(map[string]bool)
	for name, recs := range completed {
		highest, err := iacplugin.Latest(recs)
		if err != nil {
			return nil, fmt.Errorf("plugin %s: %w", name, err)
		}
		if highest.State == enumor.IaCPluginStateEnabled {
			enabled[name] = true
		}
	}
	return enabled, nil
}
