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

package orchestrator

import (
	"hcm/pkg/api/core"
	coreiac "hcm/pkg/api/core/iac"
	iacapi "hcm/pkg/api/data-service/iac"
	"hcm/pkg/cc"
	dataservice "hcm/pkg/client/data-service"
	"hcm/pkg/criteria/constant"
	"hcm/pkg/criteria/enumor"
	"hcm/pkg/dal/dao/tools"
	"hcm/pkg/kit"
	"hcm/pkg/logs"
)

// ProcessActiveRuns performs a single scan pass across all enabled tenants (or DefaultTenantID
// when multi-tenancy is disabled), paginating non-terminal iac_run rows and advancing them
// concurrently within Orchestrator.MaxConcurrency.
func (o *Orchestrator) ProcessActiveRuns(kt *kit.Kit) error {
	tenantIDs, err := listEnabledTenantIDs(kt, o.apiClient.DataService())
	if err != nil {
		return err
	}

	var firstErr error
	for _, tenantID := range tenantIDs {
		if kt.Ctx.Err() != nil {
			return kt.Ctx.Err()
		}

		tenantKt := kt.NewSubKitWithTenant(tenantID)
		runs, listErr := listNonTerminalRuns(tenantKt, o.apiClient.DataService())
		if listErr != nil {
			logs.Errorf("list non-terminal iac_runs failed, tenant_id: %s, err: %v, rid: %s",
				tenantID, listErr, tenantKt.Rid)
			if firstErr == nil {
				firstErr = listErr
			}
			continue
		}

		o.ProcessRuns(tenantKt, runs)
	}

	return firstErr
}

func listEnabledTenantIDs(kt *kit.Kit, ds *dataservice.Client) ([]string, error) {
	if !cc.TenantEnable() {
		return []string{constant.DefaultTenantID}, nil
	}

	req := &core.ListReq{
		Filter: tools.EqualExpression("status", enumor.TenantEnable),
		Page:   core.NewDefaultBasePage(),
	}

	tenantIDs := make([]string, 0)
	for {
		res, err := ds.Global.Tenant.List(kt, req)
		if err != nil {
			logs.Errorf("list enabled tenants failed, err: %v, rid: %s", err, kt.Rid)
			return nil, err
		}

		for _, item := range res.Details {
			tenantIDs = append(tenantIDs, item.TenantID)
		}

		if uint(len(res.Details)) < req.Page.Limit {
			break
		}
		req.Page.Start += uint32(len(res.Details))
	}

	return tenantIDs, nil
}

func listNonTerminalRuns(kt *kit.Kit, ds *dataservice.Client) ([]coreiac.Run, error) {
	req := &iacapi.IacRunListReq{
		Filter: tools.ContainersExpression("phase", enumor.NonTerminalRunPhases()),
		Page:   core.NewDefaultBasePage(),
	}

	var runs []coreiac.Run
	for {
		res, err := ds.Global.IacRun.List(kt, req)
		if err != nil {
			return nil, err
		}
		if res == nil || len(res.Details) == 0 {
			break
		}
		runs = append(runs, res.Details...)
		if uint(len(res.Details)) < req.Page.Limit {
			break
		}
		req.Page.Start += uint32(len(res.Details))
	}

	return runs, nil
}
