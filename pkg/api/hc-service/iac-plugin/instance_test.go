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

package iacplugin

import (
	"strings"
	"testing"

	"hcm/pkg/api/core"
	"hcm/pkg/runtime/filter"
)

func TestPluginInstanceReqValidate(t *testing.T) {
	validCreate := &PluginInstanceCreateReq{
		PluginName: "tencentcloud",
		Name:       "prod-gz",
		Properties: map[string]any{"region": "ap-guangzhou"},
	}
	if err := validCreate.Validate(); err != nil {
		t.Fatalf("expected valid create req, got err: %v", err)
	}

	invalidCreate := &PluginInstanceCreateReq{
		PluginName: "",
		Name:       "prod-gz",
	}
	if err := invalidCreate.Validate(); err == nil {
		t.Fatalf("expected error for empty plugin_name")
	}

	emptyUpdate := &PluginInstanceUpdateReq{}
	if err := emptyUpdate.Validate(); err == nil {
		t.Fatalf("expected error for empty update req")
	}

	validUpdate := &PluginInstanceUpdateReq{Name: "new-name"}
	if err := validUpdate.Validate(); err != nil {
		t.Fatalf("expected valid update req, got err: %v", err)
	}
}

func TestPluginInstanceListReqRejectsDeniedFilterFields(t *testing.T) {
	page := &core.BasePage{Limit: 10}
	allowed := &PluginInstanceListReq{
		ListReq: core.ListReq{
			Filter: &filter.Expression{
				Op: filter.And,
				Rules: []filter.RuleFactory{
					filter.AtomRule{Field: "plugin_name", Op: filter.Equal.Factory(), Value: "tencentcloud"},
				},
			},
			Page: page,
		},
	}
	if err := allowed.Validate(); err != nil {
		t.Fatalf("expected plugin_name filter to pass, got: %v", err)
	}

	for _, field := range []string{"attrs", "attrs.region"} {
		req := &PluginInstanceListReq{
			ListReq: core.ListReq{
				Filter: &filter.Expression{
					Op: filter.And,
					Rules: []filter.RuleFactory{
						filter.AtomRule{Field: field, Op: filter.Equal.Factory(), Value: "ap-guangzhou"},
					},
				},
				Page: page,
			},
		}
		if err := req.Validate(); err != nil {
			t.Fatalf("expected filter field %s to pass, got: %v", field, err)
		}
	}

	deniedFields := []string{"properties", "properties.region", "secret_attrs", "secret_attrs.secret_key"}
	for _, field := range deniedFields {
		req := &PluginInstanceListReq{
			ListReq: core.ListReq{
				Filter: &filter.Expression{
					Op: filter.Or,
					Rules: []filter.RuleFactory{
						&filter.Expression{
							Op: filter.And,
							Rules: []filter.RuleFactory{
								filter.AtomRule{Field: field, Op: filter.Equal.Factory(), Value: "x"},
							},
						},
					},
				},
				Page: page,
			},
		}
		err := req.Validate()
		if err == nil || !strings.Contains(err.Error(), "not allowed") {
			t.Fatalf("expected filter field %s to be rejected, got: %v", field, err)
		}
	}
}
