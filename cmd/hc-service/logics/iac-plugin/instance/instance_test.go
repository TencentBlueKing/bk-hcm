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

package instance

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"
	"time"

	"hcm/cmd/hc-service/logics/iac-plugin/schema"
	"hcm/pkg/api/core"
	coreplugin "hcm/pkg/api/core/plugin"
	dataplugin "hcm/pkg/api/data-service/plugin"
	hcplugin "hcm/pkg/api/hc-service/iac-plugin"
	dataservice "hcm/pkg/client/data-service"
	"hcm/pkg/criteria/enumor"
	"hcm/pkg/criteria/errf"
	tableplugin "hcm/pkg/dal/table/plugin"
	tabletypes "hcm/pkg/dal/table/types"
	"hcm/pkg/kit"
	restcli "hcm/pkg/rest/client"

	tfjson "github.com/hashicorp/terraform-json"
	"github.com/zclconf/go-cty/cty"
)

// computeSchemaHash 使用默认算法（sha256）计算测试用 Schema 规范哈希。
func computeSchemaHash(plugin coreplugin.PluginInfo, detail *coreplugin.SchemaDetail) (string, error) {
	return coreplugin.ComputeSchemaHashByAlgo(enumor.DefaultSchemaHashAlgo, plugin, detail)
}

func buildTestProviderBlock() *tfjson.SchemaBlock {
	return &tfjson.SchemaBlock{
		Attributes: map[string]*tfjson.SchemaAttribute{
			"secret_id": {
				AttributeType: cty.String,
				Required:      true,
				Sensitive:     false,
			},
			"secret_key": {
				AttributeType: cty.String,
				Required:      true,
				Sensitive:     true,
			},
			"region": {
				AttributeType: cty.String,
				Optional:      true,
				Sensitive:     false,
			},
			"account_id": {
				AttributeType: cty.String,
				Computed:      true,
			},
		},
		NestedBlocks: map[string]*tfjson.SchemaBlockType{
			"assume_role": {
				NestingMode: tfjson.SchemaNestingModeList,
				Block: &tfjson.SchemaBlock{
					Attributes: map[string]*tfjson.SchemaAttribute{
						"role_arn": {
							AttributeType: cty.String,
							Required:      true,
							Sensitive:     false,
						},
						"session_name": {
							AttributeType: cty.String,
							Optional:      true,
							Sensitive:     false,
						},
						"external_id": {
							AttributeType: cty.String,
							Optional:      true,
							Sensitive:     true,
						},
					},
				},
			},
		},
	}
}

func TestSplitAndMergeProperties(t *testing.T) {
	block := buildTestProviderBlock()
	inputProps := map[string]any{
		"secret_id":  "AKID-001",
		"secret_key": "SK-001",
		"region":     "ap-guangzhou",
		"assume_role": []any{
			map[string]any{
				"role_arn":     "qcs::cam::uin/1:roleName/r1",
				"session_name": "s1",
			},
			map[string]any{
				"role_arn":    "qcs::cam::uin/1:roleName/r2",
				"external_id": "ext-secret-2",
			},
		},
	}

	attrs, secretAttrs, err := splitAndValidateProperties(block, inputProps)
	if err != nil {
		t.Fatalf("splitAndValidateProperties failed: %v", err)
	}

	wantAttrs := map[string]any{
		"secret_id": "AKID-001",
		"region":    "ap-guangzhou",
		"assume_role": []any{
			map[string]any{
				"role_arn":     "qcs::cam::uin/1:roleName/r1",
				"session_name": "s1",
			},
			map[string]any{
				"role_arn": "qcs::cam::uin/1:roleName/r2",
			},
		},
	}
	wantSecretAttrs := map[string]any{
		"secret_key": "SK-001",
		"assume_role": []any{
			map[string]any{},
			map[string]any{
				"external_id": "ext-secret-2",
			},
		},
	}

	if !reflect.DeepEqual(attrs, wantAttrs) {
		t.Fatalf("attrs mismatch:\ngot:  %#v\nwant: %#v", attrs, wantAttrs)
	}
	if !reflect.DeepEqual(secretAttrs, wantSecretAttrs) {
		t.Fatalf("secretAttrs mismatch:\ngot:  %#v\nwant: %#v", secretAttrs, wantSecretAttrs)
	}

	merged := mergeInstanceProperties(attrs, secretAttrs)
	if !reflect.DeepEqual(merged, inputProps) {
		t.Fatalf("merged properties mismatch:\ngot:  %#v\nwant: %#v", merged, inputProps)
	}
}

func TestSplitAndValidatePropertiesRejectInvalid(t *testing.T) {
	block := buildTestProviderBlock()

	// 1. Unknown top-level field
	_, _, err := splitAndValidateProperties(block, map[string]any{
		"secret_id":     "AKID",
		"secret_key":    "SK",
		"unknown_field": "val",
	})
	if err == nil || !strings.Contains(err.Error(), "unknown property") {
		t.Fatalf("expected unknown property error, got: %v", err)
	}

	// 2. Computed read-only field
	_, _, err = splitAndValidateProperties(block, map[string]any{
		"secret_id":  "AKID",
		"secret_key": "SK",
		"account_id": "10001",
	})
	if err == nil || !strings.Contains(err.Error(), "computed read-only") {
		t.Fatalf("expected computed read-only error, got: %v", err)
	}

	// 3. Missing required field
	_, _, err = splitAndValidateProperties(block, map[string]any{
		"secret_id": "AKID",
	})
	if err == nil || !strings.Contains(err.Error(), "required property") {
		t.Fatalf("expected required property error, got: %v", err)
	}

	// 4. Invalid attribute value type
	_, _, err = splitAndValidateProperties(block, map[string]any{
		"secret_id":  "AKID",
		"secret_key": "SK",
		"region":     12345,
	})
	if err == nil || !strings.Contains(err.Error(), "expects string") {
		t.Fatalf("expected type mismatch error, got: %v", err)
	}
}

func TestSplitAndValidateAttributeNestedTypeAndCtyComposite(t *testing.T) {
	block := &tfjson.SchemaBlock{
		Attributes: map[string]*tfjson.SchemaAttribute{
			"endpoints": {
				Required: true,
				AttributeNestedType: &tfjson.SchemaNestedAttributeType{
					NestingMode: tfjson.SchemaNestingModeSingle,
					Attributes: map[string]*tfjson.SchemaAttribute{
						"sts": {
							AttributeType: cty.String,
							Required:      true,
						},
						"token": {
							AttributeType: cty.String,
							Optional:      true,
							Sensitive:     true,
						},
					},
				},
			},
			"proxy_config": {
				Optional: true,
				AttributeType: cty.ObjectWithOptionalAttrs(map[string]cty.Type{
					"host": cty.String,
					"port": cty.Number,
				}, []string{"port"}),
			},
			"retry_tuple": {
				Optional:      true,
				AttributeType: cty.Tuple([]cty.Type{cty.String, cty.Number}),
			},
		},
	}

	input := map[string]any{
		"endpoints": map[string]any{
			"sts":   "https://sts.example.com",
			"token": "secret-token-01",
		},
		"proxy_config": map[string]any{
			"host": "127.0.0.1",
			"port": 8080,
		},
		"retry_tuple": []any{"exponential", 3},
	}

	attrs, secretAttrs, err := splitAndValidateProperties(block, input)
	if err != nil {
		t.Fatalf("splitAndValidateProperties failed: %v", err)
	}

	wantAttrs := map[string]any{
		"endpoints": map[string]any{
			"sts": "https://sts.example.com",
		},
		"proxy_config": map[string]any{
			"host": "127.0.0.1",
			"port": 8080,
		},
		"retry_tuple": []any{"exponential", 3},
	}
	wantSecretAttrs := map[string]any{
		"endpoints": map[string]any{
			"token": "secret-token-01",
		},
	}

	if !reflect.DeepEqual(attrs, wantAttrs) {
		t.Fatalf("attrs mismatch:\ngot:  %#v\nwant: %#v", attrs, wantAttrs)
	}
	if !reflect.DeepEqual(secretAttrs, wantSecretAttrs) {
		t.Fatalf("secretAttrs mismatch:\ngot:  %#v\nwant: %#v", secretAttrs, wantSecretAttrs)
	}
	if merged := mergeInstanceProperties(attrs, secretAttrs); !reflect.DeepEqual(merged, input) {
		t.Fatalf("merged mismatch:\ngot:  %#v\nwant: %#v", merged, input)
	}

	// Reject missing required sub-attribute in nested_type
	_, _, err = splitAndValidateProperties(block, map[string]any{
		"endpoints": map[string]any{"token": "secret-token-01"},
	})
	if err == nil || !strings.Contains(err.Error(), `required property "endpoints.sts" is missing`) {
		t.Fatalf("expected missing endpoints.sts error, got: %v", err)
	}

	// Reject unknown attribute in cty.Object
	_, _, err = splitAndValidateProperties(block, map[string]any{
		"endpoints":    map[string]any{"sts": "https://sts.example.com"},
		"proxy_config": map[string]any{"host": "127.0.0.1", "extra": "bad"},
	})
	if err == nil || !strings.Contains(err.Error(), `unknown property "proxy_config.extra"`) {
		t.Fatalf("expected unknown proxy_config.extra error, got: %v", err)
	}

	// Reject wrong tuple length
	_, _, err = splitAndValidateProperties(block, map[string]any{
		"endpoints":   map[string]any{"sts": "https://sts.example.com"},
		"retry_tuple": []any{"only-one"},
	})
	if err == nil || !strings.Contains(err.Error(), "expects 2 tuple elements") {
		t.Fatalf("expected tuple length error, got: %v", err)
	}
}

type mockDataServiceEnv struct {
	pluginsEnabled bool
	// plugins 非空时，/iac_plugins/list 直接返回该切片，用于模拟多版本与不同状态组合。
	plugins        []coreplugin.IaCPlugin
	instanceRecord *coreplugin.IacPluginInstance
	lastCreateReq  *dataplugin.IacPluginInstanceBatchCreateReq
	lastUpdateReq  *dataplugin.IacPluginInstanceBatchUpdateReq
	deleted        bool
	cipherListed   bool
	secretListed   bool
	// secretListNull 为 true 时，解密列表接口返回 data: null。
	secretListNull bool
}

type fakeDiscovery struct{}

func (fakeDiscovery) GetServers() ([]string, error) {
	return []string{"http://127.0.0.1"}, nil
}

type inMemoryHTTPClient struct {
	handler http.HandlerFunc
}

func (c *inMemoryHTTPClient) Do(req *http.Request) (*http.Response, error) {
	rec := httptest.NewRecorder()
	c.handler(rec, req)
	return rec.Result(), nil
}

func newMockPluginInstanceLogic(t *testing.T, env *mockDataServiceEnv) *PluginInstanceManager {
	t.Helper()

	pluginInfo := coreplugin.PluginInfo{
		Name:    "tencentcloud",
		Version: "1.81.5",
	}
	schemaDetail := coreplugin.SchemaDetail{
		ProviderSchema: tfjson.ProviderSchema{
			ConfigSchema: &tfjson.Schema{
				Version: 0,
				Block:   buildTestProviderBlock(),
			},
		},
		ProtocolVersion: "1.0",
		Capabilities: coreplugin.Capabilities{
			Apply:   true,
			Plan:    true,
			Refresh: true,
		},
	}
	schemaHash, err := computeSchemaHash(pluginInfo, &schemaDetail)
	if err != nil {
		t.Fatalf("compute schema hash failed: %v", err)
	}
	schemaDetailBytes, err := json.Marshal(schemaDetail)
	if err != nil {
		t.Fatalf("marshal schema detail failed: %v", err)
	}

	handler := &mockDataServiceHandler{
		env:               env,
		schemaHash:        schemaHash,
		schemaDetailBytes: schemaDetailBytes,
	}
	cap := &restcli.Capability{
		Client:   &inMemoryHTTPClient{handler: handler.serveHTTP},
		Discover: fakeDiscovery{},
	}
	dataCli := dataservice.NewClient(cap, "v1")
	schemaMgr := schema.NewSchemaManager(dataCli, time.Minute)
	mgr, err := NewPluginInstanceManager(dataCli, schemaMgr)
	if err != nil {
		t.Fatalf("new plugin instance manager failed: %v", err)
	}
	return mgr
}

func writeOKResp(w http.ResponseWriter, data any) {
	_ = json.NewEncoder(w).Encode(map[string]any{
		"code":    errf.OK,
		"message": "",
		"data":    data,
	})
}

// mockDataServiceHandler 在内存中模拟 data-service 的插件、Schema 与实例接口。
type mockDataServiceHandler struct {
	env *mockDataServiceEnv
	// schemaHash 是测试 Schema 的规范哈希。
	schemaHash string
	// schemaDetailBytes 是测试 SchemaDetail 的 JSON。
	schemaDetailBytes []byte
}

// serveHTTP 按请求路径分发到对应的内存数据接口。未注册路径不写响应体。
func (h *mockDataServiceHandler) serveHTTP(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	switch path := r.URL.Path; {
	case strings.HasSuffix(path, "/iac_plugins/list"):
		h.listPlugins(w)
	case strings.HasSuffix(path, "/iac_plugin_schema/list"):
		h.listPluginSchemas(w)
	case strings.HasSuffix(path, "/iac_plugin_instance/batch/create"):
		h.createPluginInstances(w, r)
	case strings.HasSuffix(path, "/iac_plugin_instance/batch/update"):
		h.updatePluginInstances(w, r)
	case strings.HasSuffix(path, "/iac_plugin_instance/batch"):
		h.deletePluginInstances(w)
	case strings.HasSuffix(path, "/iac_plugin_instance/cipher/list"):
		h.listPluginInstanceCiphers(w)
	case strings.HasSuffix(path, "/iac_plugin_instance/list"):
		h.listPluginInstances(w)
	default:
		return
	}
}

// listPlugins 返回调用方预置的插件列表；未预置时，pluginsEnabled 为 true 则返回一个已启用插件。
func (h *mockDataServiceHandler) listPlugins(w http.ResponseWriter) {
	var details []coreplugin.IaCPlugin
	if h.env.plugins != nil {
		details = h.env.plugins
	} else if h.env.pluginsEnabled {
		details = []coreplugin.IaCPlugin{{
			ID:            "p-1",
			PluginName:    "tencentcloud",
			PluginVersion: "1.81.5",
			Protocol:      enumor.IaCPluginProtocolHTTP,
			State:         enumor.IaCPluginStateEnabled,
		}}
	}
	writeOKResp(w, &dataplugin.IaCPluginListResult{Details: details})
}

// listPluginSchemas 返回与测试 Schema 哈希对应的一条 Schema 记录。
func (h *mockDataServiceHandler) listPluginSchemas(w http.ResponseWriter) {
	writeOKResp(w, &dataplugin.IacPluginSchemaListResult{
		Details: []tableplugin.IacPluginSchemaTable{{
			ID:            "ps-1",
			PluginName:    "tencentcloud",
			PluginVersion: "1.81.5",
			SchemaHash:    h.schemaHash,
			SchemaDetail:  tabletypes.JsonField(h.schemaDetailBytes),
		}},
	})
}

// createPluginInstances 记录创建请求，并在有条目时写入固定 ID 的内存实例。
func (h *mockDataServiceHandler) createPluginInstances(w http.ResponseWriter, r *http.Request) {
	req := new(dataplugin.IacPluginInstanceBatchCreateReq)
	_ = json.NewDecoder(r.Body).Decode(req)
	h.env.lastCreateReq = req
	if len(req.Items) > 0 {
		item := req.Items[0]
		h.env.instanceRecord = &coreplugin.IacPluginInstance{
			ID:          "pi-001",
			PluginName:  item.PluginName,
			Name:        item.Name,
			Attrs:       item.Attrs,
			SecretAttrs: item.SecretAttrs,
			Extension:   item.Extension,
			Memo:        item.Memo,
			TenantID:    "default",
		}
	}
	writeOKResp(w, &core.BatchCreateResult{IDs: []string{"pi-001"}})
}

// updatePluginInstances 记录更新请求，并按非空字段覆盖内存实例，空字段保持原值。
func (h *mockDataServiceHandler) updatePluginInstances(w http.ResponseWriter, r *http.Request) {
	req := new(dataplugin.IacPluginInstanceBatchUpdateReq)
	_ = json.NewDecoder(r.Body).Decode(req)
	h.env.lastUpdateReq = req
	if h.env.instanceRecord != nil && len(req.Items) > 0 {
		h.applyInstanceUpdate(req.Items[0])
	}
	writeOKResp(w, nil)
}

// applyInstanceUpdate 只覆盖请求中显式给出的名称、备注、属性与扩展字段。
func (h *mockDataServiceHandler) applyInstanceUpdate(item dataplugin.IacPluginInstanceUpdateField) {
	if len(item.Name) > 0 {
		h.env.instanceRecord.Name = item.Name
	}
	if item.Memo != nil {
		h.env.instanceRecord.Memo = item.Memo
	}
	if item.Attrs != nil {
		h.env.instanceRecord.Attrs = item.Attrs
	}
	if item.SecretAttrs != nil {
		h.env.instanceRecord.SecretAttrs = item.SecretAttrs
	}
	if item.Extension != nil {
		h.env.instanceRecord.Extension = item.Extension
	}
}

// deletePluginInstances 标记实例已删除并清空内存记录。
func (h *mockDataServiceHandler) deletePluginInstances(w http.ResponseWriter) {
	h.env.deleted = true
	h.env.instanceRecord = nil
	writeOKResp(w, nil)
}

// listPluginInstanceCiphers 返回未解密的实例副本，且不包含修订信息。
func (h *mockDataServiceHandler) listPluginInstanceCiphers(w http.ResponseWriter) {
	h.env.cipherListed = true
	var details []coreplugin.IacPluginInstance
	if h.env.instanceRecord != nil {
		record := h.env.instanceRecord
		details = append(details, coreplugin.IacPluginInstance{
			ID:          record.ID,
			PluginName:  record.PluginName,
			Name:        record.Name,
			Attrs:       record.Attrs,
			SecretAttrs: record.SecretAttrs,
			Extension:   record.Extension,
			Memo:        record.Memo,
			TenantID:    record.TenantID,
		})
	}
	writeOKResp(w, &dataplugin.IacPluginInstanceListResult{
		Count:   uint64(len(details)),
		Details: details,
	})
}

// listPluginInstances 返回解密后的实例列表。secretListNull 为 true 时 data 为 null。
func (h *mockDataServiceHandler) listPluginInstances(w http.ResponseWriter) {
	h.env.secretListed = true
	if h.env.secretListNull {
		writeOKResp(w, nil)
		return
	}
	var details []coreplugin.IacPluginInstance
	if h.env.instanceRecord != nil {
		details = append(details, *h.env.instanceRecord)
	}
	writeOKResp(w, &dataplugin.IacPluginInstanceListResult{
		Count:   uint64(len(details)),
		Details: details,
	})
}

func TestCreatePluginInstanceRejectDisabledPlugin(t *testing.T) {
	t.Run("plugin not found", func(t *testing.T) {
		env := &mockDataServiceEnv{pluginsEnabled: false}
		logic := newMockPluginInstanceLogic(t, env)
		kt := kit.New()

		_, err := logic.CreatePluginInstance(kt, &hcplugin.PluginInstanceCreateReq{
			PluginName: "tencentcloud",
			Name:       "prod",
			Properties: map[string]any{
				"secret_id":  "AKID",
				"secret_key": "SK",
			},
		})
		if !errf.IsRecordNotFound(err) {
			t.Fatalf("expected plugin not found error, got: %v", err)
		}
	})

	t.Run("latest version disabled even if older version enabled", func(t *testing.T) {
		env := &mockDataServiceEnv{
			plugins: []coreplugin.IaCPlugin{
				{
					ID:            "p-1",
					PluginName:    "tencentcloud",
					PluginVersion: "1.81.5",
					Protocol:      enumor.IaCPluginProtocolHTTP,
					State:         enumor.IaCPluginStateEnabled,
				},
				{
					ID:            "p-2",
					PluginName:    "tencentcloud",
					PluginVersion: "1.82.0",
					Protocol:      enumor.IaCPluginProtocolHTTP,
					State:         enumor.IaCPluginStateDisabled,
				},
			},
		}
		logic := newMockPluginInstanceLogic(t, env)
		kt := kit.New()

		_, err := logic.CreatePluginInstance(kt, &hcplugin.PluginInstanceCreateReq{
			PluginName: "tencentcloud",
			Name:       "prod",
			Properties: map[string]any{
				"secret_id":  "AKID",
				"secret_key": "SK",
			},
		})
		if err == nil || !strings.Contains(err.Error(), "1.82.0 is in disabled state") {
			t.Fatalf("expected latest version disabled error, got: %v", err)
		}
	})

	t.Run("latest version failed even if older version enabled", func(t *testing.T) {
		env := &mockDataServiceEnv{
			plugins: []coreplugin.IaCPlugin{
				{
					ID:            "p-1",
					PluginName:    "tencentcloud",
					PluginVersion: "1.81.5",
					Protocol:      enumor.IaCPluginProtocolHTTP,
					State:         enumor.IaCPluginStateEnabled,
				},
				{
					ID:            "p-2",
					PluginName:    "tencentcloud",
					PluginVersion: "1.82.0",
					Protocol:      enumor.IaCPluginProtocolHTTP,
					State:         enumor.IaCPluginStateFailed,
				},
			},
		}
		logic := newMockPluginInstanceLogic(t, env)
		kt := kit.New()

		_, err := logic.CreatePluginInstance(kt, &hcplugin.PluginInstanceCreateReq{
			PluginName: "tencentcloud",
			Name:       "prod",
			Properties: map[string]any{
				"secret_id":  "AKID",
				"secret_key": "SK",
			},
		})
		if err == nil || !strings.Contains(err.Error(), "1.82.0 is in failed state") {
			t.Fatalf("expected latest version failed error, got: %v", err)
		}
	})

	t.Run("latest version enabled when older version disabled", func(t *testing.T) {
		env := &mockDataServiceEnv{
			plugins: []coreplugin.IaCPlugin{
				{
					ID:            "p-0",
					PluginName:    "tencentcloud",
					PluginVersion: "1.80.0",
					Protocol:      enumor.IaCPluginProtocolHTTP,
					State:         enumor.IaCPluginStateDisabled,
				},
				{
					ID:            "p-1",
					PluginName:    "tencentcloud",
					PluginVersion: "1.81.5",
					Protocol:      enumor.IaCPluginProtocolHTTP,
					State:         enumor.IaCPluginStateEnabled,
				},
			},
		}
		logic := newMockPluginInstanceLogic(t, env)
		kt := kit.New()

		res, err := logic.CreatePluginInstance(kt, &hcplugin.PluginInstanceCreateReq{
			PluginName: "tencentcloud",
			Name:       "prod",
			Properties: map[string]any{
				"secret_id":  "AKID",
				"secret_key": "SK",
			},
		})
		if err != nil || res == nil || res.ID != "pi-001" {
			t.Fatalf("expected create to succeed with latest enabled version, res=%+v, err=%v", res, err)
		}
	})
}

func TestUpdatePluginInstanceRejectsMissingInstance(t *testing.T) {
	env := &mockDataServiceEnv{pluginsEnabled: true}
	logic := newMockPluginInstanceLogic(t, env)
	kt := kit.New()

	memo := "memo"
	err := logic.UpdatePluginInstance(kt, "pi-missing", &hcplugin.PluginInstanceUpdateReq{
		Name: "renamed",
		Memo: &memo,
	})
	if !errf.IsRecordNotFound(err) {
		t.Fatalf("metadata update of missing instance: expected record not found, got: %v", err)
	}
	if env.lastUpdateReq != nil {
		t.Fatalf("missing instance should not call batch update, got: %+v", env.lastUpdateReq)
	}

	err = logic.UpdatePluginInstance(kt, "pi-missing", &hcplugin.PluginInstanceUpdateReq{
		Properties: map[string]any{
			"secret_id":  "AKID",
			"secret_key": "SK",
		},
	})
	if !errf.IsRecordNotFound(err) {
		t.Fatalf("properties update of missing instance: expected record not found, got: %v", err)
	}
	if env.lastUpdateReq != nil {
		t.Fatalf("missing instance should not call batch update, got: %+v", env.lastUpdateReq)
	}
}

func TestListPluginInstanceAcceptsNullData(t *testing.T) {
	env := &mockDataServiceEnv{pluginsEnabled: true, secretListNull: true}
	logic := newMockPluginInstanceLogic(t, env)
	kt := kit.New()

	res, err := logic.ListPluginInstance(kt, &hcplugin.PluginInstanceListReq{})
	if err != nil {
		t.Fatalf("ListPluginInstance with null data failed: %v", err)
	}
	if res == nil || res.Count != 0 || len(res.Details) != 0 {
		t.Fatalf("expected empty list result, got: %+v", res)
	}
}

func TestPluginInstanceCRUDFullOverwriteAndMetadataPartialUpdate(t *testing.T) {
	env := &mockDataServiceEnv{pluginsEnabled: true}
	logic := newMockPluginInstanceLogic(t, env)
	kt := kit.New()

	assertInstanceCreated(t, logic, kt)
	assertInstancePropertiesMerged(t, logic, kt)
	assertMetadataUpdateOmitsAttrs(t, logic, env, kt)
	assertPropertiesFullOverwrite(t, logic, kt)
	assertCipherQuerySkipsDecrypt(t, logic, env, kt)
	assertInstanceDeleted(t, logic, env, kt)
}

// assertInstanceCreated 创建带敏感与非敏感属性的插件实例。
func assertInstanceCreated(t *testing.T, logic *PluginInstanceManager, kt *kit.Kit) {
	createRes, err := logic.CreatePluginInstance(kt, &hcplugin.PluginInstanceCreateReq{
		PluginName: "tencentcloud",
		Name:       "prod-gz",
		Properties: map[string]any{
			"secret_id":  "AKID-1",
			"secret_key": "SK-1",
			"region":     "ap-guangzhou",
		},
		Extension: map[string]any{"bk_biz_id": float64(1001)},
	})
	if err != nil || createRes.ID != "pi-001" {
		t.Fatalf("CreatePluginInstance failed: res=%+v, err=%v", createRes, err)
	}
}

// assertInstancePropertiesMerged 校验读取时 attrs 与 secretAttrs 合并为完整 properties。
func assertInstancePropertiesMerged(t *testing.T, logic *PluginInstanceManager, kt *kit.Kit) {
	got, err := logic.GetPluginInstance(kt, "pi-001")
	if err != nil {
		t.Fatalf("GetPluginInstance failed: %v", err)
	}
	if got.Properties["secret_id"] != "AKID-1" ||
		got.Properties["secret_key"] != "SK-1" ||
		got.Properties["region"] != "ap-guangzhou" {
		t.Fatalf("unexpected merged properties on Get: %#v", got.Properties)
	}
}

// assertMetadataUpdateOmitsAttrs 校验仅更新名称与备注时不提交 attrs 与 secretAttrs。
func assertMetadataUpdateOmitsAttrs(t *testing.T, logic *PluginInstanceManager, env *mockDataServiceEnv, kt *kit.Kit) {
	newMemo := "updated-memo"
	if err := logic.UpdatePluginInstance(kt, "pi-001", &hcplugin.PluginInstanceUpdateReq{
		Name: "prod-gz-renamed",
		Memo: &newMemo,
	}); err != nil {
		t.Fatalf("partial metadata UpdatePluginInstance failed: %v", err)
	}
	if len(env.lastUpdateReq.Items) == 0 ||
		env.lastUpdateReq.Items[0].Attrs != nil ||
		env.lastUpdateReq.Items[0].SecretAttrs != nil {
		t.Fatalf("metadata-only update should not send attrs/secret_attrs, got: %+v", env.lastUpdateReq)
	}
}

// assertPropertiesFullOverwrite 校验属性全量覆盖时，请求中省略的 region 会从结果中移除。
func assertPropertiesFullOverwrite(t *testing.T, logic *PluginInstanceManager, kt *kit.Kit) {
	if err := logic.UpdatePluginInstance(kt, "pi-001", &hcplugin.PluginInstanceUpdateReq{
		Properties: map[string]any{
			"secret_id":  "AKID-2",
			"secret_key": "SK-2",
		},
	}); err != nil {
		t.Fatalf("full properties UpdatePluginInstance failed: %v", err)
	}
	gotAfterUpdate, err := logic.GetPluginInstance(kt, "pi-001")
	if err != nil {
		t.Fatalf("GetPluginInstance after update failed: %v", err)
	}
	if _, hasRegion := gotAfterUpdate.Properties["region"]; hasRegion {
		t.Fatalf("expected region to be removed after full overwrite, got: %#v", gotAfterUpdate.Properties)
	}
	if gotAfterUpdate.Properties["secret_key"] != "SK-2" || gotAfterUpdate.Name != "prod-gz-renamed" {
		t.Fatalf("unexpected instance state after full overwrite: %+v", gotAfterUpdate)
	}
}

// assertCipherQuerySkipsDecrypt 校验密文列表与单条查询不走解密列表，且返回覆盖后的密文属性。
func assertCipherQuerySkipsDecrypt(t *testing.T, logic *PluginInstanceManager, env *mockDataServiceEnv, kt *kit.Kit) {
	env.secretListed = false
	cipher, err := logic.ListPluginInstanceCipher(kt, &hcplugin.PluginInstanceListReq{})
	if err != nil {
		t.Fatalf("ListPluginInstanceCipher failed: %v", err)
	}
	if !env.cipherListed || env.secretListed {
		t.Fatalf("cipher list should not query decrypted instances, cipher=%v, secret=%v",
			env.cipherListed, env.secretListed)
	}
	if len(cipher.Details) != 1 || cipher.Details[0].Name != "prod-gz-renamed" ||
		cipher.Details[0].Properties["secret_key"] != "SK-2" {
		t.Fatalf("unexpected cipher list result: %+v", cipher)
	}

	gotCipher, err := logic.GetPluginInstanceCipher(kt, "pi-001")
	if err != nil {
		t.Fatalf("GetPluginInstanceCipher failed: %v", err)
	}
	if gotCipher.ID != "pi-001" || gotCipher.Name != "prod-gz-renamed" ||
		gotCipher.Properties["secret_key"] != "SK-2" || gotCipher.Properties["region"] != nil {
		t.Fatalf("unexpected cipher get result: %+v", gotCipher)
	}
}

// assertInstanceDeleted 删除插件实例并确认删除请求已发出。
func assertInstanceDeleted(t *testing.T, logic *PluginInstanceManager, env *mockDataServiceEnv, kt *kit.Kit) {
	if err := logic.DeletePluginInstance(kt, "pi-001"); err != nil || !env.deleted {
		t.Fatalf("DeletePluginInstance failed: err=%v, deleted=%v", err, env.deleted)
	}
}

func buildEmptyStructureTestBlock() *tfjson.SchemaBlock {
	return &tfjson.SchemaBlock{
		Attributes: map[string]*tfjson.SchemaAttribute{
			"subscription_id": {AttributeType: cty.String, Required: true},
			"sensitive_list": {
				Optional:  true,
				Sensitive: true,
				AttributeNestedType: &tfjson.SchemaNestedAttributeType{
					NestingMode: tfjson.SchemaNestingModeList,
					Attributes: map[string]*tfjson.SchemaAttribute{
						"token": {AttributeType: cty.String, Optional: true},
					},
				},
			},
		},
		NestedBlocks: map[string]*tfjson.SchemaBlockType{
			"features": {
				NestingMode: tfjson.SchemaNestingModeList,
				Block: &tfjson.SchemaBlock{
					Attributes: map[string]*tfjson.SchemaAttribute{
						"name": {AttributeType: cty.String, Optional: true},
					},
				},
			},
			"empty_list": {
				NestingMode: tfjson.SchemaNestingModeList,
				Block: &tfjson.SchemaBlock{
					Attributes: map[string]*tfjson.SchemaAttribute{
						"name": {AttributeType: cty.String, Optional: true},
					},
				},
			},
			"blocks": {
				NestingMode: tfjson.SchemaNestingModeList,
				Block: &tfjson.SchemaBlock{
					NestedBlocks: map[string]*tfjson.SchemaBlockType{
						"child": {
							NestingMode: tfjson.SchemaNestingModeList,
							Block: &tfjson.SchemaBlock{
								Attributes: map[string]*tfjson.SchemaAttribute{
									"k": {AttributeType: cty.String, Optional: true},
								},
							},
						},
					},
				},
			},
			"single_block": {
				NestingMode: tfjson.SchemaNestingModeSingle,
				Block: &tfjson.SchemaBlock{
					Attributes: map[string]*tfjson.SchemaAttribute{
						"opt": {AttributeType: cty.String, Optional: true},
					},
				},
			},
			"map_block": {
				NestingMode: tfjson.SchemaNestingModeMap,
				Block: &tfjson.SchemaBlock{
					Attributes: map[string]*tfjson.SchemaAttribute{
						"opt": {AttributeType: cty.String, Optional: true},
					},
				},
			},
			"secret_only_single": {
				NestingMode: tfjson.SchemaNestingModeSingle,
				Block: &tfjson.SchemaBlock{
					Attributes: map[string]*tfjson.SchemaAttribute{
						"token": {AttributeType: cty.String, Optional: true, Sensitive: true},
					},
				},
			},
		},
	}
}

func TestSplitAndMergePropertiesPreservesEmptyStructures(t *testing.T) {
	block := buildEmptyStructureTestBlock()
	input := map[string]any{
		"subscription_id": "sub-123",
		"features":        []any{map[string]any{}, map[string]any{"name": "a"}},
		"empty_list":      []any{},
		"blocks":          []any{map[string]any{"child": []any{}}},
		"single_block":    map[string]any{},
		"map_block":       map[string]any{"a": map[string]any{}},
		"sensitive_list":  []any{map[string]any{}},
		"secret_only_single": map[string]any{
			"token": "sec-1",
		},
	}

	attrs, secretAttrs, err := splitAndValidateProperties(block, input)
	if err != nil {
		t.Fatalf("splitAndValidateProperties failed: %v", err)
	}

	wantAttrs := map[string]any{
		"subscription_id":    "sub-123",
		"features":           []any{map[string]any{}, map[string]any{"name": "a"}},
		"empty_list":         []any{},
		"blocks":             []any{map[string]any{"child": []any{}}},
		"single_block":       map[string]any{},
		"map_block":          map[string]any{"a": map[string]any{}},
		"secret_only_single": map[string]any{},
	}
	wantSecrets := map[string]any{
		"sensitive_list":     []any{map[string]any{}},
		"secret_only_single": map[string]any{"token": "sec-1"},
	}

	if !reflect.DeepEqual(attrs, wantAttrs) {
		t.Fatalf("attrs mismatch:\ngot:  %#v\nwant: %#v", attrs, wantAttrs)
	}
	if !reflect.DeepEqual(secretAttrs, wantSecrets) {
		t.Fatalf("secretAttrs mismatch:\ngot:  %#v\nwant: %#v", secretAttrs, wantSecrets)
	}
	if merged := mergeInstanceProperties(attrs, secretAttrs); !reflect.DeepEqual(merged, input) {
		t.Fatalf("merged mismatch:\ngot:  %#v\nwant: %#v", merged, input)
	}

	// Single empty object in list [{}], multiple [{}, {}], empty map {}, and nil omission.
	input2 := map[string]any{
		"subscription_id": "sub-123",
		"features":        []any{map[string]any{}},
		"empty_list":      []any{map[string]any{}, map[string]any{}},
		"map_block":       map[string]any{},
		"single_block":    nil,
	}
	attrs2, secretAttrs2, err := splitAndValidateProperties(block, input2)
	if err != nil {
		t.Fatalf("splitAndValidateProperties input2 failed: %v", err)
	}
	merged2 := mergeInstanceProperties(attrs2, secretAttrs2)
	wantMerged2 := map[string]any{
		"subscription_id": "sub-123",
		"features":        []any{map[string]any{}},
		"empty_list":      []any{map[string]any{}, map[string]any{}},
		"map_block":       map[string]any{},
	}
	if !reflect.DeepEqual(merged2, wantMerged2) {
		t.Fatalf("merged2 mismatch:\ngot:  %#v\nwant: %#v", merged2, wantMerged2)
	}
	if len(secretAttrs2) != 0 {
		t.Fatalf("input2 should not produce secret attrs, got: %#v", secretAttrs2)
	}
}

func TestSplitPropertiesRejectsDisallowedEmptyStructures(t *testing.T) {
	block := &tfjson.SchemaBlock{
		NestedBlocks: map[string]*tfjson.SchemaBlockType{
			"min_one_list": {
				NestingMode: tfjson.SchemaNestingModeList,
				MinItems:    1,
				Block: &tfjson.SchemaBlock{
					Attributes: map[string]*tfjson.SchemaAttribute{
						"name": {AttributeType: cty.String, Optional: true},
					},
				},
			},
			"req_field_list": {
				NestingMode: tfjson.SchemaNestingModeList,
				Block: &tfjson.SchemaBlock{
					Attributes: map[string]*tfjson.SchemaAttribute{
						"name": {AttributeType: cty.String, Required: true},
					},
				},
			},
			"req_field_single": {
				NestingMode: tfjson.SchemaNestingModeSingle,
				Block: &tfjson.SchemaBlock{
					Attributes: map[string]*tfjson.SchemaAttribute{
						"name": {AttributeType: cty.String, Required: true},
					},
				},
			},
		},
	}

	if _, _, err := splitAndValidateProperties(block, map[string]any{
		"min_one_list": []any{},
	}); err == nil || !strings.Contains(err.Error(), "requires at least 1 items") {
		t.Fatalf("expected min_items error for [], got: %v", err)
	}

	if _, _, err := splitAndValidateProperties(block, map[string]any{
		"min_one_list":   []any{map[string]any{}},
		"req_field_list": []any{map[string]any{}},
	}); err == nil || !strings.Contains(err.Error(), `required property "req_field_list[0].name" is missing`) {
		t.Fatalf("expected missing required field error for [{}], got: %v", err)
	}

	if _, _, err := splitAndValidateProperties(block, map[string]any{
		"min_one_list":     []any{map[string]any{}},
		"req_field_single": map[string]any{},
	}); err == nil || !strings.Contains(err.Error(), `required property "req_field_single.name" is missing`) {
		t.Fatalf("expected missing required field error for {}, got: %v", err)
	}
}

func TestMergeAndValidateProviderConfig(t *testing.T) {
	block := buildTestProviderBlock()
	newBaseProps := func() map[string]any {
		return map[string]any{
			"secret_id":  "AKID-001",
			"secret_key": "SK-001-SECRET",
			"region":     "ap-guangzhou",
			"assume_role": []any{
				map[string]any{"role_arn": "arn:old-1", "session_name": "s1"},
				map[string]any{"role_arn": "arn:old-2", "external_id": "ext-old-2"},
			},
		}
	}

	cases := []struct {
		name           string
		block          *tfjson.SchemaBlock
		baseProps      map[string]any
		providerConfig map[string]any
		want           map[string]any
		wantErrSubstr  string
		forbidInErr    []string
	}{
		{
			name:           "nil provider_config returns baseProps without schema re-check",
			block:          nil,
			baseProps:      newBaseProps(),
			providerConfig: nil,
			want:           newBaseProps(),
		},
		{
			name:           "empty provider_config returns baseProps without schema re-check",
			block:          nil,
			baseProps:      newBaseProps(),
			providerConfig: map[string]any{},
			want:           newBaseProps(),
		},
		{
			name:      "override normal and sensitive fields, replace nested slice, delete nil key",
			block:     block,
			baseProps: newBaseProps(),
			providerConfig: map[string]any{
				"secret_key":  "SK-002-OVERRIDE",
				"region":      nil,
				"assume_role": []any{map[string]any{"role_arn": "arn:new-1"}},
			},
			want: map[string]any{
				"secret_id":   "AKID-001",
				"secret_key":  "SK-002-OVERRIDE",
				"assume_role": []any{map[string]any{"role_arn": "arn:new-1"}},
			},
		},
		{
			name:      "nil baseProps with valid provider_config and nil optional key",
			block:     block,
			baseProps: nil,
			providerConfig: map[string]any{
				"secret_id":  "AKID-NEW",
				"secret_key": "SK-NEW",
				"region":     nil,
			},
			want: map[string]any{
				"secret_id":  "AKID-NEW",
				"secret_key": "SK-NEW",
			},
		},
		{
			name:           "reject unknown field without leaking sensitive value",
			block:          block,
			baseProps:      newBaseProps(),
			providerConfig: map[string]any{"secret_key": "SK-SENSITIVE-VAL", "unknown_opt": "bad"},
			wantErrSubstr:  `unknown property "unknown_opt"`,
			forbidInErr:    []string{"SK-SENSITIVE-VAL", "SK-001-SECRET"},
		},
		{
			name:           "reject type mismatch",
			block:          block,
			baseProps:      newBaseProps(),
			providerConfig: map[string]any{"region": 12345},
			wantErrSubstr:  `property "region" expects string value`,
		},
		{
			name:           "reject computed read-only property",
			block:          block,
			baseProps:      newBaseProps(),
			providerConfig: map[string]any{"account_id": "10001"},
			wantErrSubstr:  `property "account_id" is computed read-only`,
		},
		{
			name:           "reject explicit nil clearing required property",
			block:          block,
			baseProps:      newBaseProps(),
			providerConfig: map[string]any{"secret_id": nil},
			wantErrSubstr:  `required property "secret_id" is missing`,
		},
		{
			name:           "reject nested block missing required sub-field without leaking secret",
			block:          block,
			baseProps:      newBaseProps(),
			providerConfig: map[string]any{"assume_role": []any{map[string]any{"external_id": "EXT-SECRET-999"}}},
			wantErrSubstr:  `required property "assume_role[0].role_arn" is missing`,
			forbidInErr:    []string{"EXT-SECRET-999", "SK-001-SECRET"},
		},
		{
			name:           "reject nil schema block when provider_config is non-empty",
			block:          nil,
			baseProps:      newBaseProps(),
			providerConfig: map[string]any{"region": "ap-shanghai"},
			wantErrSubstr:  "provider schema block is nil",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var baseSnapshot map[string]any
			if tc.baseProps != nil {
				raw, _ := json.Marshal(tc.baseProps)
				_ = json.Unmarshal(raw, &baseSnapshot)
			}

			got, err := MergeAndValidateProviderConfig(tc.block, tc.baseProps, tc.providerConfig)
			if tc.wantErrSubstr != "" {
				if err == nil {
					t.Fatalf("expected error containing %q, got nil", tc.wantErrSubstr)
				}
				if errf.Error(err).Code != errf.InvalidParameter {
					t.Fatalf("expected InvalidParameter code, got %d (%v)", errf.Error(err).Code, err)
				}
				if !strings.Contains(err.Error(), tc.wantErrSubstr) {
					t.Fatalf("expected error containing %q, got: %v", tc.wantErrSubstr, err)
				}
				for _, secret := range tc.forbidInErr {
					if strings.Contains(err.Error(), secret) {
						t.Fatalf("error message leaked sensitive value %q: %v", secret, err)
					}
				}
				return
			}

			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if !reflect.DeepEqual(got, tc.want) {
				t.Fatalf("merged properties mismatch:\n got: %#v\nwant: %#v", got, tc.want)
			}
			// Verify baseProps was not mutated.
			if tc.baseProps != nil {
				var baseAfter map[string]any
				raw, _ := json.Marshal(tc.baseProps)
				_ = json.Unmarshal(raw, &baseAfter)
				if !reflect.DeepEqual(baseAfter, baseSnapshot) {
					t.Fatalf("baseProps was mutated:\nbefore: %#v\n after: %#v", baseSnapshot, baseAfter)
				}
			}
		})
	}
}
