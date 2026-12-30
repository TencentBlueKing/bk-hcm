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

package cc

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestIacOrchestratorConfigTrySetDefault(t *testing.T) {
	cfg := new(IacOrchestratorConfig)
	cfg.trySetDefault()

	assert.Equal(t, 2, cfg.WatchIntervalSec)
	assert.Equal(t, 64, cfg.MaxConcurrency)
	require.NoError(t, cfg.validate())
}

func TestIacOrchestratorConfigValidate(t *testing.T) {
	cases := []struct {
		name    string
		cfg     IacOrchestratorConfig
		wantErr string
	}{
		{
			name:    "watchIntervalSec is zero",
			cfg:     IacOrchestratorConfig{WatchIntervalSec: 0, MaxConcurrency: 64},
			wantErr: "orchestrator.watchIntervalSec",
		},
		{
			name:    "watchIntervalSec is negative",
			cfg:     IacOrchestratorConfig{WatchIntervalSec: -1, MaxConcurrency: 64},
			wantErr: "orchestrator.watchIntervalSec",
		},
		{
			name:    "maxConcurrency is zero",
			cfg:     IacOrchestratorConfig{WatchIntervalSec: 2, MaxConcurrency: 0},
			wantErr: "orchestrator.maxConcurrency",
		},
		{
			name:    "maxConcurrency is negative",
			cfg:     IacOrchestratorConfig{WatchIntervalSec: 2, MaxConcurrency: -5},
			wantErr: "orchestrator.maxConcurrency",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			err := tc.cfg.validate()
			require.Error(t, err)
			assert.Contains(t, err.Error(), tc.wantErr)
		})
	}
}
