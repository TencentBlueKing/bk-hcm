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

package state

import (
	"encoding/json"
	"strings"
	"testing"

	"hcm/pkg/criteria/constant"
	"hcm/pkg/iac/iacstate"

	tfjson "github.com/hashicorp/terraform-json"
)

func TestMaskStateObject_RecursiveNestedTypesAndBlocks(t *testing.T) {
	block := &tfjson.SchemaBlock{
		Attributes: map[string]*tfjson.SchemaAttribute{
			"id":       {Sensitive: false},
			"password": {Sensitive: true},
			"nil_sec":  {Sensitive: true},
			"auth_cfg": {
				AttributeNestedType: &tfjson.SchemaNestedAttributeType{
					NestingMode: tfjson.SchemaNestingModeSingle,
					Attributes: map[string]*tfjson.SchemaAttribute{
						"user":  {Sensitive: false},
						"token": {Sensitive: true},
					},
				},
			},
			"secrets_map": {
				AttributeNestedType: &tfjson.SchemaNestedAttributeType{
					NestingMode: tfjson.SchemaNestingModeMap,
					Attributes: map[string]*tfjson.SchemaAttribute{
						"key":    {Sensitive: false},
						"secret": {Sensitive: true},
					},
				},
			},
		},
		NestedBlocks: map[string]*tfjson.SchemaBlockType{
			"data_disks": {
				NestingMode: tfjson.SchemaNestingModeList,
				Block: &tfjson.SchemaBlock{
					Attributes: map[string]*tfjson.SchemaAttribute{
						"size":        {Sensitive: false},
						"encrypt_key": {Sensitive: true},
					},
				},
			},
		},
	}

	orig := &iacstate.StateObject{
		Plugin:           "tcloud",
		PluginInstanceID: "inst-1",
		Type:             "tencentcloud_instance",
		DependsOn:        []string{"tencentcloud_vpc.main"},
		Private:          "base64-private-data",
		Identity:         map[string]any{"instance_id": "ins-123"},
		ProviderConfig:   map[string]any{"region": "ap-guangzhou"},
		State: map[string]any{
			"id":       "ins-123",
			"password": "plain-password",
			"nil_sec":  nil,
			"auth_cfg": map[string]any{
				"user":  "root",
				"token": "top-secret-token",
			},
			"secrets_map": map[string]any{
				"db": map[string]any{"key": "k1", "secret": "s1"},
			},
			"data_disks": []any{
				map[string]any{"size": 100, "encrypt_key": "kms-key-1"},
			},
		},
	}

	masked, err := MaskStateObject(orig, block)
	if err != nil {
		t.Fatalf("MaskStateObject failed: %v", err)
	}

	// 验证原对象未被修改
	if orig.State["password"] != "plain-password" {
		t.Fatalf("original state map was mutated")
	}

	// 验证脱敏结果
	if masked.State["id"] != "ins-123" {
		t.Fatalf("non-sensitive id changed: %v", masked.State["id"])
	}
	if masked.State["password"] != constant.IacStateSensitiveValueMask {
		t.Fatalf("expected password masked, got %v", masked.State["password"])
	}
	if masked.State["nil_sec"] != nil {
		t.Fatalf("expected nil sensitive field to stay nil, got %v", masked.State["nil_sec"])
	}

	authCfg := masked.State["auth_cfg"].(map[string]any)
	if authCfg["user"] != "root" || authCfg["token"] != constant.IacStateSensitiveValueMask {
		t.Fatalf("unexpected auth_cfg: %+v", authCfg)
	}

	secMap := masked.State["secrets_map"].(map[string]any)["db"].(map[string]any)
	if secMap["key"] != "k1" || secMap["secret"] != constant.IacStateSensitiveValueMask {
		t.Fatalf("unexpected secrets_map: %+v", secMap)
	}

	disks := masked.State["data_disks"].([]any)
	disk0 := disks[0].(map[string]any)
	if disk0["size"] != 100 || disk0["encrypt_key"] != constant.IacStateSensitiveValueMask {
		t.Fatalf("unexpected data_disks: %+v", disk0)
	}

	// 验证 plugin_instance_id、depends_on、identity、provider_config 原样保留且序列化不包含 private 与 schema_version 字段
	if masked.PluginInstanceID != "inst-1" {
		t.Fatalf("expected plugin_instance_id preserved, got %q", masked.PluginInstanceID)
	}
	if len(masked.DependsOn) != 1 || masked.DependsOn[0] != "tencentcloud_vpc.main" {
		t.Fatalf("expected depends_on preserved, got %+v", masked.DependsOn)
	}
	if masked.Identity["instance_id"] != "ins-123" {
		t.Fatalf("expected identity preserved, got %+v", masked.Identity)
	}
	if masked.ProviderConfig["region"] != "ap-guangzhou" {
		t.Fatalf("expected provider_config preserved, got %+v", masked.ProviderConfig)
	}
	rawJSON, _ := json.Marshal(masked)
	if strings.Contains(string(rawJSON), "private") || strings.Contains(string(rawJSON), "base64-private-data") ||
		strings.Contains(string(rawJSON), "schema_version") {
		t.Fatalf("masked json must not contain private or schema_version field: %s", string(rawJSON))
	}
}
