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
	"sync/atomic"
	"time"

	"hcm/cmd/hc-service/logics/tfruntime/executor"
	"hcm/cmd/hc-service/types"
)

// ProviderIF defines the resource and data-source operations exposed by a Lease.
type ProviderIF interface {
	ValidateResourceTypeConfig(ctx context.Context, typeName string, config map[string]any) (
		*types.ValidateResult, error)
	ValidateDataSourceConfig(ctx context.Context, typeName string, config map[string]any) (
		*types.ValidateResult, error)
	UpgradeResourceState(ctx context.Context, typeName string, stateVersion int64, raw *types.RawState) (
		*types.UpgradeResult, error)
	ReadResource(ctx context.Context, typeName string, current map[string]any, private []byte) (
		*types.ReadResourceResult, error)
	PlanResourceChange(ctx context.Context, typeName string, prior, proposed, config map[string]any,
		priorPrivate []byte) (*types.PlanResult, error)
	ApplyResourceChange(ctx context.Context, typeName string, prior, planned, config map[string]any,
		plannedPrivate []byte) (*types.ApplyResult, error)
	ImportResourceState(ctx context.Context, typeName, id string) (*types.ImportResult, error)
	ReadDataSource(ctx context.Context, typeName string, config map[string]any) (*types.ReadDataSourceResult, error)
	Release()
}

var _ ProviderIF = (*Lease)(nil)

// Lease represents an acquired concurrency slot on a configured plugin process.
type Lease struct {
	pool       *PluginPool
	procID     uint64
	exec       executor.Executor
	acquiredAt time.Time
	released   atomic.Bool
}

// Release returns the lease slot to the pool.
func (l *Lease) Release() {
	if l == nil || !l.released.CompareAndSwap(false, true) {
		return
	}
	l.pool.release(l)
}

// ValidateResourceTypeConfig validates resource configuration.
func (l *Lease) ValidateResourceTypeConfig(ctx context.Context, typeName string, config map[string]any) (
	*types.ValidateResult, error) {

	if l.released.Load() {
		return nil, ErrLeaseReleased
	}
	return l.exec.ValidateResourceTypeConfig(ctx, typeName, config)
}

// ValidateDataSourceConfig validates data source configuration.
func (l *Lease) ValidateDataSourceConfig(ctx context.Context, typeName string, config map[string]any) (
	*types.ValidateResult, error) {

	if l.released.Load() {
		return nil, ErrLeaseReleased
	}
	return l.exec.ValidateDataSourceConfig(ctx, typeName, config)
}

// UpgradeResourceState upgrades resource state to the current schema version.
func (l *Lease) UpgradeResourceState(ctx context.Context, typeName string, stateVersion int64, raw *types.RawState) (
	*types.UpgradeResult, error) {

	if l.released.Load() {
		return nil, ErrLeaseReleased
	}
	return l.exec.UpgradeResourceState(ctx, typeName, stateVersion, raw)
}

// ReadResource reads current resource state.
func (l *Lease) ReadResource(ctx context.Context, typeName string, current map[string]any, private []byte) (
	*types.ReadResourceResult, error) {

	if l.released.Load() {
		return nil, ErrLeaseReleased
	}
	return l.exec.ReadResource(ctx, typeName, current, private)
}

// PlanResourceChange computes a resource change plan.
func (l *Lease) PlanResourceChange(ctx context.Context, typeName string, prior, proposed, config map[string]any,
	priorPrivate []byte) (*types.PlanResult, error) {

	if l.released.Load() {
		return nil, ErrLeaseReleased
	}
	return l.exec.PlanResourceChange(ctx, typeName, prior, proposed, config, priorPrivate)
}

// ApplyResourceChange applies a planned resource change.
func (l *Lease) ApplyResourceChange(ctx context.Context, typeName string, prior, planned, config map[string]any,
	plannedPrivate []byte) (*types.ApplyResult, error) {

	if l.released.Load() {
		return nil, ErrLeaseReleased
	}
	return l.exec.ApplyResourceChange(ctx, typeName, prior, planned, config, plannedPrivate)
}

// ImportResourceState imports an existing resource by ID.
func (l *Lease) ImportResourceState(ctx context.Context, typeName, id string) (*types.ImportResult, error) {
	if l.released.Load() {
		return nil, ErrLeaseReleased
	}
	return l.exec.ImportResourceState(ctx, typeName, id)
}

// ReadDataSource reads a data source.
func (l *Lease) ReadDataSource(ctx context.Context, typeName string, config map[string]any) (
	*types.ReadDataSourceResult, error) {

	if l.released.Load() {
		return nil, ErrLeaseReleased
	}
	return l.exec.ReadDataSource(ctx, typeName, config)
}
