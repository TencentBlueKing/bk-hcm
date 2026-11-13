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
			Help:      "the total drain attempts triggered when the pool has no free process, by result.",
		}, []string{labelPlugin, labelResult})
		Register().MustRegister(m.drainTotal)

		pluginPool = m
	})
}

// IncPluginPoolAcquire records one Acquire call.
func IncPluginPoolAcquire(plugin, result string) {
	initPluginPoolMetric()
	pluginPool.acquireTotal.WithLabelValues(plugin, result).Inc()
}

// ObservePluginPoolLeaseHold records how long one lease was held.
func ObservePluginPoolLeaseHold(plugin string, hold time.Duration) {
	initPluginPoolMetric()
	pluginPool.leaseHold.WithLabelValues(plugin).Observe(hold.Seconds())
}

// IncPluginPoolDrain records one drain attempt.
func IncPluginPoolDrain(plugin, result string) {
	initPluginPoolMetric()
	pluginPool.drainTotal.WithLabelValues(plugin, result).Inc()
}

// PluginPoolStats represents a point-in-time snapshot of a plugin process pool.
type PluginPoolStats struct {
	Processes           map[string]int
	DrainingProcesses   int
	InflightLeases      int
	MaxProcesses        int
	MaxLeasesPerProcess int
}

// RegisterPluginPoolStats registers gauge collector metrics for a plugin process pool.
func RegisterPluginPoolStats(plugin string, stats func() PluginPoolStats) error {
	c := newPluginPoolCollector(plugin, stats)
	return Register().Register(c)
}

type pluginPoolCollector struct {
	stats func() PluginPoolStats

	processes      *prometheus.Desc
	draining       *prometheus.Desc
	inflightLeases *prometheus.Desc
	maxProcesses   *prometheus.Desc
	maxLeases      *prometheus.Desc
}

func newPluginPoolCollector(plugin string, stats func() PluginPoolStats) *pluginPoolCollector {
	l := prometheus.Labels{labelPlugin: plugin}
	return &pluginPoolCollector{
		stats:          stats,
		processes:      newPluginPoolDesc("processes", "the number of plugin processes by state.", l, LabelState),
		draining:       newPluginPoolDesc("draining_processes", "the number of processes being drained.", l),
		inflightLeases: newPluginPoolDesc("inflight_leases", "the number of leases not yet released.", l),
		maxProcesses:   newPluginPoolDesc("max_processes", "the configured max processes of the pool.", l),
		maxLeases:      newPluginPoolDesc("max_leases_per_process", "the configured max leases per process.", l),
	}
}

func newPluginPoolDesc(name, help string, constLabels prometheus.Labels, labels ...string) *prometheus.Desc {
	return prometheus.NewDesc(prometheus.BuildFQName(Namespace, PluginPoolSubSys, name), help, labels, constLabels)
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
	s := c.stats()

	for state, n := range s.Processes {
		ch <- prometheus.MustNewConstMetric(c.processes, prometheus.GaugeValue, float64(n), state)
	}
	ch <- prometheus.MustNewConstMetric(c.draining, prometheus.GaugeValue, float64(s.DrainingProcesses))
	ch <- prometheus.MustNewConstMetric(c.inflightLeases, prometheus.GaugeValue, float64(s.InflightLeases))
	ch <- prometheus.MustNewConstMetric(c.maxProcesses, prometheus.GaugeValue, float64(s.MaxProcesses))
	ch <- prometheus.MustNewConstMetric(c.maxLeases, prometheus.GaugeValue, float64(s.MaxLeasesPerProcess))
}
