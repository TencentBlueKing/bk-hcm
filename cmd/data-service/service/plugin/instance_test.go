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

package plugin

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"

	"hcm/pkg/cryptography"
	tableplugin "hcm/pkg/dal/table/plugin"
	tabletypes "hcm/pkg/dal/table/types"
)

func newTestCipher(t *testing.T) cryptography.Crypto {
	t.Helper()
	key := []byte("0123456789abcdef0123456789abcdef") // 32 bytes
	nonce := []byte("0123456789ab")                   // 12 bytes
	c, err := cryptography.NewAESGcm(key, nonce)
	if err != nil {
		t.Fatalf("create test AESGcm failed: %v", err)
	}
	return c
}

func TestEncryptAndDecryptSecretAttrsRoundTrip(t *testing.T) {
	cipher := newTestCipher(t)

	input := map[string]any{
		"secret_key": "SK-top-secret",
		"pin_code":   float64(8848),
		"strict_tls": true,
		"secret_headers": map[string]any{
			"X-Token": "tk-99",
		},
		"auth": []any{
			map[string]any{}, // 稀疏数组下标 0 占位符
			map[string]any{
				"password": "s3cret-password-02",
			},
		},
	}

	encryptedJSON, err := encryptSecretAttrs(input, cipher)
	if err != nil {
		t.Fatalf("encryptSecretAttrs failed: %v", err)
	}

	rawStr := string(encryptedJSON)
	// 验证明文敏感值不会出现在密文 JSON 中，而嵌套结构 key 与空对象占位符保留
	for _, secretPlain := range []string{"SK-top-secret", "8848", "tk-99", "s3cret-password-02"} {
		if strings.Contains(rawStr, secretPlain) {
			t.Fatalf("expected encrypted JSON not to contain plaintext %q, got: %s", secretPlain, rawStr)
		}
	}
	for _, structuralKey := range []string{"secret_key", "secret_headers", "X-Token", "auth", "password", "{}"} {
		if !strings.Contains(rawStr, structuralKey) {
			t.Fatalf("expected encrypted JSON to preserve structural key/placeholder %q, got: %s",
				structuralKey, rawStr)
		}
	}

	var storedTree map[string]any
	if err := json.Unmarshal([]byte(encryptedJSON), &storedTree); err != nil {
		t.Fatalf("unmarshal storedTree failed: %v", err)
	}
	authSlice, ok := storedTree["auth"].([]any)
	if !ok || len(authSlice) != 2 {
		t.Fatalf("expected auth slice of len 2, got: %v", storedTree["auth"])
	}
	elem0, ok := authSlice[0].(map[string]any)
	if !ok || len(elem0) != 0 {
		t.Fatalf("expected index 0 placeholder {} to remain empty map, got: %v", authSlice[0])
	}

	// 解密还原并验证标量类型（string、float64、bool）完全一致
	decrypted, err := decryptSecretAttrs(encryptedJSON, cipher)
	if err != nil {
		t.Fatalf("decryptSecretAttrs failed: %v", err)
	}

	if !reflect.DeepEqual(decrypted, input) {
		t.Fatalf("round-trip mismatch:\ngot:  %#v\nwant: %#v", decrypted, input)
	}
}

func TestEncryptAndDecryptEmptySecretAttrs(t *testing.T) {
	cipher := newTestCipher(t)

	enc, err := encryptSecretAttrs(nil, cipher)
	if err != nil {
		t.Fatalf("encrypt nil secretAttrs failed: %v", err)
	}
	if string(enc) != "{}" {
		t.Fatalf("expected {}, got %s", enc)
	}

	dec, err := decryptSecretAttrs(enc, cipher)
	if err != nil {
		t.Fatalf("decrypt empty secretAttrs failed: %v", err)
	}
	if len(dec) != 0 {
		t.Fatalf("expected empty map, got %v", dec)
	}
}

func TestSanitizeIacPluginInstanceCipherFieldsKeepsCipherColumns(t *testing.T) {
	got, err := sanitizeIacPluginInstanceCipherFields([]string{"id", "attrs", "secret_attrs", "name", "id"})
	if err != nil {
		t.Fatalf("sanitize cipher fields failed: %v", err)
	}
	want := []string{"id", "attrs", "secret_attrs", "name"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("cipher fields mismatch:\ngot:  %#v\nwant: %#v", got, want)
	}

	all, err := sanitizeIacPluginInstanceCipherFields(nil)
	if err != nil {
		t.Fatalf("sanitize empty cipher fields failed: %v", err)
	}
	if !reflect.DeepEqual(all, iacPluginInstanceCipherFields) {
		t.Fatalf("empty fields mismatch:\ngot:  %#v\nwant: %#v", all, iacPluginInstanceCipherFields)
	}

	_, err = sanitizeIacPluginInstanceCipherFields([]string{"id", "properties"})
	if err == nil || !strings.Contains(err.Error(), "properties") {
		t.Fatalf("expected properties to be rejected, got: %v", err)
	}
}

func TestConvertTableToPluginInstanceCipherKeepsCiphertext(t *testing.T) {
	memo := "prod"
	row := &tableplugin.IacPluginInstanceTable{
		ID:          "pi-001",
		PluginName:  "tencentcloud",
		Name:        "prod-gz",
		Attrs:       tabletypes.JsonField(`{"region":"ap-guangzhou"}`),
		SecretAttrs: tabletypes.JsonField(`{"secret_key":"cipher-text"}`),
		Extension:   tabletypes.JsonField(`{"bk_biz_id":1001}`),
		Memo:        &memo,
		TenantID:    "default",
		Creator:     "user",
		Reviser:     "user",
	}

	got, err := convertTableToPluginInstanceCipher(row)
	if err != nil {
		t.Fatalf("convert basic instance failed: %v", err)
	}
	if got.ID != row.ID || got.PluginName != row.PluginName || got.Name != row.Name || got.Memo == nil ||
		*got.Memo != memo {
		t.Fatalf("basic instance mismatch: %+v", got)
	}
	if got.Extension["bk_biz_id"] != float64(1001) {
		t.Fatalf("extension mismatch: %#v", got.Extension)
	}
	if got.Attrs["region"] != "ap-guangzhou" {
		t.Fatalf("attrs mismatch: %#v", got.Attrs)
	}
	if got.SecretAttrs["secret_key"] != "cipher-text" {
		t.Fatalf("secret_attrs should stay ciphertext, got: %#v", got.SecretAttrs)
	}
}
