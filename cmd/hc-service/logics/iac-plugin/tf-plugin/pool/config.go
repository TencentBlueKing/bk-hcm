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
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"hcm/pkg/criteria/constant"
)

// PoolConfig defines plugin process pool configuration.
type PoolConfig struct {
	MaxProcesses        int
	MaxLeasesPerProcess int
	MinIdleProcesses    int
	StartTimeout        time.Duration
	ConfigureTimeout    time.Duration
	IdleReclaimTimeout  time.Duration
	MaxConfigAge        time.Duration
	PoolCheckInterval   time.Duration
}

func (c *PoolConfig) trySetDefault() {
	if c.MaxLeasesPerProcess == 0 {
		c.MaxLeasesPerProcess = constant.DefaultTFPluginPoolMaxLeasesPerProcess
	}
	if c.MinIdleProcesses == 0 {
		c.MinIdleProcesses = constant.DefaultTFPluginPoolMinIdleProcesses
	}
	if c.StartTimeout == 0 {
		c.StartTimeout = constant.DefaultTFPluginPoolStartTimeout
	}
	if c.ConfigureTimeout == 0 {
		c.ConfigureTimeout = constant.DefaultTFPluginPoolConfigureTimeout
	}
	if c.IdleReclaimTimeout == 0 {
		c.IdleReclaimTimeout = constant.DefaultTFPluginPoolIdleReclaimTimeout
	}
	if c.MaxConfigAge == 0 {
		c.MaxConfigAge = constant.DefaultTFPluginPoolMaxConfigAge
	}
	if c.PoolCheckInterval == 0 {
		c.PoolCheckInterval = constant.DefaultTFPluginPoolCheckInterval
	}
}

// Validate validates pool configuration after applying defaults.
func (c PoolConfig) Validate() error {
	if c.MaxProcesses <= 0 {
		return errors.New("maxProcesses should be greater than 0")
	}
	if c.MaxLeasesPerProcess <= 0 {
		return errors.New("maxLeasesPerProcess should be greater than 0")
	}
	if c.MinIdleProcesses < 0 || c.MinIdleProcesses > c.MaxProcesses {
		return errors.New("minIdleProcesses should be between 0 and maxProcesses")
	}
	if c.StartTimeout <= 0 || c.ConfigureTimeout <= 0 || c.IdleReclaimTimeout <= 0 || c.MaxConfigAge <= 0 ||
		c.PoolCheckInterval <= 0 {
		return errors.New("timeouts and intervals should be greater than 0")
	}
	return nil
}

// PoolOverride defines per-plugin pool parameter overrides.
type PoolOverride struct {
	MaxProcesses        int
	MaxLeasesPerProcess int
	MinIdleProcesses    int
}

// Override applies non-zero fields of o onto c.
func (c PoolConfig) Override(o PoolOverride) PoolConfig {
	if o.MaxProcesses != 0 {
		c.MaxProcesses = o.MaxProcesses
	}
	if o.MaxLeasesPerProcess != 0 {
		c.MaxLeasesPerProcess = o.MaxLeasesPerProcess
	}
	if o.MinIdleProcesses != 0 {
		c.MinIdleProcesses = o.MinIdleProcesses
	}
	return c
}

func (c PoolConfig) drainLimit() int {
	return max(1, c.MaxProcesses/2)
}

func newBinding(instanceID string, config map[string]any) (*binding, error) {
	if instanceID == "" {
		return nil, fmt.Errorf("%w: plugin instance id should not be empty", ErrInvalidRequest)
	}
	hash, err := configHash(config)
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrInvalidRequest, err)
	}
	return &binding{
		config:     config,
		identity:   instanceID,
		configHash: hash,
		key:        instanceID + "/" + hash,
	}, nil
}

func configHash(config map[string]any) (string, error) {
	raw, err := json.Marshal(config)
	if err != nil {
		return "", fmt.Errorf("provider config cannot be encoded: %T", err)
	}

	sum := sha256.Sum256(raw)
	return hex.EncodeToString(sum[:]), nil
}
