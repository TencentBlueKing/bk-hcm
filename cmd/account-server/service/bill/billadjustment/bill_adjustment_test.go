/*
 * TencentBlueKing is pleased to support the open source community by making
 * 蓝鲸智云 - 混合云管理平台 (BlueKing - Hybrid Cloud Management System) available.
 * Copyright (C) 2024 THL A29 Limited,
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

package billadjustment

import (
	"testing"

	"hcm/pkg/api/core"
	tablebill "hcm/pkg/dal/table/bill"
	"hcm/pkg/runtime/filter"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestBuildSummaryRootListReq(t *testing.T) {
	req := buildSummaryRootListReq("root-1")
	require.NotNil(t, req)
	require.NoError(t, req.Validate())
	require.NotNil(t, req.Filter)
	require.NotNil(t, req.Page)
	require.NoError(t, req.Filter.Validate(
		filter.NewExprOption(filter.RuleFields(tablebill.AccountBillSummaryRootColumns.ColumnTypes()))))
	require.NoError(t, req.Page.Validate(core.NewDefaultPageOption()))

	assert.Equal(t, filter.And, req.Filter.Op)
	require.Len(t, req.Filter.Rules, 2)

	rootRule, ok := req.Filter.Rules[0].(*filter.AtomRule)
	require.True(t, ok)
	assert.Equal(t, "root_account_id", rootRule.Field)
	assert.Equal(t, filter.Equal.Factory(), rootRule.Op)
	assert.Equal(t, "root-1", rootRule.Value)

	currencyRule, ok := req.Filter.Rules[1].(*filter.AtomRule)
	require.True(t, ok)
	assert.Equal(t, "currency", currencyRule.Field)
	assert.Equal(t, filter.NotEqual.Factory(), currencyRule.Op)
	assert.Equal(t, "", currencyRule.Value)

	assert.Equal(t, uint32(0), req.Page.Start)
	assert.Equal(t, uint(1), req.Page.Limit)
	assert.Equal(t, "created_at", req.Page.Sort)
	assert.Equal(t, core.Descending, req.Page.Order)
}
