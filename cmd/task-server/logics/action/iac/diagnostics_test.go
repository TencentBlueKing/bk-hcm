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

package actioniac

import (
	"errors"
	"testing"

	coreplugin "hcm/pkg/api/core/plugin"
	cvt "hcm/pkg/tools/converter"

	tfjson "github.com/hashicorp/terraform-json"
	"github.com/stretchr/testify/assert"
)

func TestFormatDiagnosticsReasonPriorityAndRedaction(t *testing.T) {
	maskedVal := "sample-val-001"
	diags := []coreplugin.Diagnostic{
		{Diagnostic: tfjson.Diagnostic{Severity: tfjson.DiagnosticSeverityWarning, Summary: "deprecated attr"}},
		{
			Diagnostic: tfjson.Diagnostic{Severity: tfjson.DiagnosticSeverityError, Summary: "quota exceeded",
				Detail: "raw=" + maskedVal},
			Path: []coreplugin.PathStep{{Attribute: cvt.ValToPtr("tags")}, {Index: cvt.ValToPtr(0)}},
		},
	}
	reason := formatDiagnosticsReason(errors.New("plan failed"), diags, maskedVal)
	assert.Contains(t, reason, "[tags.[0]]")
	assert.Contains(t, reason, "quota exceeded")
	assert.NotContains(t, reason, "deprecated attr")
	assert.NotContains(t, reason, maskedVal)
	assert.Contains(t, reason, redactedPlaceholder)
}
