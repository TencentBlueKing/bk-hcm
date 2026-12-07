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

package metrics

import (
	"sync"
	"time"

	"github.com/prometheus/client_golang/prometheus"
)

// PluginPoolSubSys defines plugin process pool related sub system.
const PluginPoolSubSys = "plugin_pool"

const (
	labelPlugin = "plugin"
	labelResult = "result"
)

// PluginPoolAcquireResult represents the outcome category of a plugin pool Acquire call.
type PluginPoolAcquireResult string

const (
	// PluginPoolAcquireSuccess indicates a process lease was acquired.
	PluginPoolAcquireSuccess PluginPoolAcquireResult = "success"
	// PluginPoolAcquireBusy indicates no process slot was available in time.
	PluginPoolAcquireBusy PluginPoolAcquireResult = "busy"
	// PluginPoolAcquireFailed indicates acquire failed due to an error or cancellation.
	PluginPoolAcquireFailed PluginPoolAcquireResult = "failed"
)

type pluginPoolMetric struct {
	acquireTotal *prometheus.CounterVec
	leaseHold    *prometheus.HistogramVec
	drainTotal   *prometheus.CounterVec
}

var (
	pluginPoolOnce sync.Once
	pluginPool     *pluginPoolMetric
)

func initPluginPoolMetric() {
	pluginPoolOnce.Do(func() {
		m := &pluginPoolMetric{}
		m.acquireTotal = prometheus.NewCounterVec(prometheus.CounterOpts{
			Namespace: Namespace,
			Subsystem: PluginPoolSubSys,
			Name:      "acquire_total",
			Help:      "the total acquire calls, by result.",
		}, []string{labelPlugin, labelResult})
		Register().MustRegister(m.acquireTotal)

		m.leaseHold = prometheus.NewHistogramVec(prometheus.HistogramOpts{
			Namespace: Namespace,
			Subsystem: PluginPoolSubSys,
			Name:      "lease_hold_seconds",
			Help: "the seconds a lease is held from delivery to release, " +
				"i.e. how long a northbound request occupies a plugin process.",
			Buckets: []float64{0.1, 0.5, 1, 5, 10, 30, 60, 300, 600, 1800},
		}, []string{labelPlugin})
		Register().MustRegister(m.leaseHold)

		m.drainTotal = prometheus.NewCounterVec(prometheus.CounterOpts{
			Namespace: Namespace,
			Subsystem: PluginPoolSubSys,
			Name:      "drains_total",
			Help:      "the total process drains triggered when the pool has no free process.",
		}, []string{labelPlugin})
		Register().MustRegister(m.drainTotal)

		pluginPool = m
	})
}

// IncPluginPoolAcquire records one Acquire call.
func IncPluginPoolAcquire(plugin string, result PluginPoolAcquireResult) {
	initPluginPoolMetric()
	pluginPool.acquireTotal.WithLabelValues(plugin, string(result)).Inc()
}

// ObservePluginPoolLeaseHold records how long one lease was held.
func ObservePluginPoolLeaseHold(plugin string, hold time.Duration) {
	initPluginPoolMetric()
	pluginPool.leaseHold.WithLabelValues(plugin).Observe(hold.Seconds())
}

// IncPluginPoolDrain records one triggered process drain.
func IncPluginPoolDrain(plugin string) {
	initPluginPoolMetric()
	pluginPool.drainTotal.WithLabelValues(plugin).Inc()
}

// PluginPoolStats represents a point-in-time snapshot of a plugin process pool.
type PluginPoolStats struct {
	Processes           map[string]int
	DrainingProcesses   int
	InflightLeases      int
	MaxProcesses        int
	MaxLeasesPerProcess int
}

// RegisterPluginPoolStats registers a single gauge collector for all plugin process pools
// and returns an idempotent unregister function to be called when the registry closes.
func RegisterPluginPoolStats(stats func() map[string]PluginPoolStats) (func(), error) {
	c := newPluginPoolCollector(stats)
	reg := Register()
	if err := reg.Register(c); err != nil {
		return nil, err
	}
	var once sync.Once
	return func() {
		once.Do(func() {
			reg.Unregister(c)
		})
	}, nil
}

type pluginPoolCollector struct {
	stats func() map[string]PluginPoolStats

	processes      *prometheus.Desc
	draining       *prometheus.Desc
	inflightLeases *prometheus.Desc
	maxProcesses   *prometheus.Desc
	maxLeases      *prometheus.Desc
}

func newPluginPoolCollector(stats func() map[string]PluginPoolStats) *pluginPoolCollector {
	return &pluginPoolCollector{
		stats:          stats,
		processes:      newPluginPoolDesc("processes", "the number of plugin processes by state.", labelPlugin, LabelState),
		draining:       newPluginPoolDesc("draining_processes", "the number of processes being drained.", labelPlugin),
		inflightLeases: newPluginPoolDesc("inflight_leases", "the number of leases not yet released.", labelPlugin),
		maxProcesses:   newPluginPoolDesc("max_processes", "the configured max processes of the pool.", labelPlugin),
		maxLeases:      newPluginPoolDesc("max_leases_per_process", "the configured max leases per process.", labelPlugin),
	}
}

func newPluginPoolDesc(name, help string, labels ...string) *prometheus.Desc {
	return prometheus.NewDesc(prometheus.BuildFQName(Namespace, PluginPoolSubSys, name), help, labels, nil)
}

// Describe implements prometheus.Collector.
func (c *pluginPoolCollector) Describe(ch chan<- *prometheus.Desc) {
	ch <- c.processes
	ch <- c.draining
	ch <- c.inflightLeases
	ch <- c.maxProcesses
	ch <- c.maxLeases
}

// Collect implements prometheus.Collector.
func (c *pluginPoolCollector) Collect(ch chan<- prometheus.Metric) {
	for plugin, s := range c.stats() {
		for state, n := range s.Processes {
			ch <- prometheus.MustNewConstMetric(c.processes, prometheus.GaugeValue, float64(n), plugin, state)
		}
		ch <- prometheus.MustNewConstMetric(c.draining, prometheus.GaugeValue, float64(s.DrainingProcesses), plugin)
		ch <- prometheus.MustNewConstMetric(c.inflightLeases, prometheus.GaugeValue, float64(s.InflightLeases), plugin)
		ch <- prometheus.MustNewConstMetric(c.maxProcesses, prometheus.GaugeValue, float64(s.MaxProcesses), plugin)
		ch <- prometheus.MustNewConstMetric(c.maxLeases, prometheus.GaugeValue, float64(s.MaxLeasesPerProcess), plugin)
	}
}
