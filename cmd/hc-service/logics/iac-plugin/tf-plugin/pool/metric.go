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
	"errors"

	"hcm/pkg/criteria/constant"
	"hcm/pkg/metrics"
)

func acquireFailure(err error) string {
	switch {
	case errors.Is(err, ErrPoolClosed):
		return constant.TFPluginAcquireClosed
	case errors.Is(err, ErrInvalidRequest):
		return constant.TFPluginAcquireInvalidRequest
	case isBusinessError(err):
		return constant.TFPluginAcquireBusinessError
	case err == ErrPoolBusy: //nolint:errorlint
		return constant.TFPluginAcquireBusy
	default:
		return constant.TFPluginAcquireProcessError
	}
}

func (p *PluginPool) stats() metrics.PluginPoolStats {
	s := metrics.PluginPoolStats{
		Processes: map[string]int{
			string(stateStarting): 0, string(stateConfiguring): 0, string(stateRunning): 0, string(stateClosing): 0,
		},
		MaxProcesses:        p.cfg.MaxProcesses,
		MaxLeasesPerProcess: p.cfg.MaxLeasesPerProcess,
	}

	p.poolLock.Lock()
	defer p.poolLock.Unlock()

	for _, proc := range p.procs {
		s.Processes[string(proc.state)]++
		s.InflightLeases += proc.inflight
		if proc.draining {
			s.DrainingProcesses++
		}
	}
	return s
}
