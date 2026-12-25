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
	"fmt"
	"strconv"
	"strings"

	coreplugin "hcm/pkg/api/core/plugin"
	"hcm/pkg/iac/iacstate"
	cvt "hcm/pkg/tools/converter"

	tfjson "github.com/hashicorp/terraform-json"
)

const redactedPlaceholder = "[REDACTED]"

// sanitizeSensitive 将文本中的敏感内容替换为占位符，避免在日志和 task_detail 中泄露原文。
func sanitizeSensitive(text string, secrets ...string) string {
	if text == "" || len(secrets) == 0 {
		return text
	}
	result := text
	for _, secret := range secrets {
		if secret == "" {
			continue
		}
		result = strings.ReplaceAll(result, secret, redactedPlaceholder)
	}
	return result
}

// formatDiagnosticsReason 拼接错误信息与插件诊断（优先取 error 级）并做敏感信息脱敏。
func formatDiagnosticsReason(cause error, diags []coreplugin.Diagnostic, secrets ...string) string {
	parts := make([]string, 0, len(diags)+1)
	if cause != nil && strings.TrimSpace(cause.Error()) != "" {
		parts = append(parts, strings.TrimSpace(cause.Error()))
	}

	errDiags, otherDiags := splitDiagnosticsBySeverity(diags)
	selected := errDiags
	if len(selected) == 0 {
		selected = otherDiags
	}
	for _, d := range selected {
		if formatted := formatSingleDiagnostic(d); formatted != "" {
			parts = append(parts, formatted)
		}
	}

	joined := strings.Join(parts, "; ")
	if joined == "" {
		joined = "iac node execution failed"
	}
	return sanitizeSensitive(joined, secrets...)
}

func splitDiagnosticsBySeverity(diags []coreplugin.Diagnostic) ([]coreplugin.Diagnostic, []coreplugin.Diagnostic) {
	errDiags := make([]coreplugin.Diagnostic, 0)
	otherDiags := make([]coreplugin.Diagnostic, 0)
	for _, d := range diags {
		if d.EffectiveSeverity() == tfjson.DiagnosticSeverityError {
			errDiags = append(errDiags, d)
			continue
		}
		otherDiags = append(otherDiags, d)
	}
	return errDiags, otherDiags
}

func formatSingleDiagnostic(d coreplugin.Diagnostic) string {
	pathStr := formatDiagnosticPath(d.Path)
	segments := make([]string, 0, 3)
	if s := strings.TrimSpace(d.Summary); s != "" {
		segments = append(segments, s)
	}
	if m := strings.TrimSpace(d.Message); m != "" {
		segments = append(segments, m)
	}
	if det := strings.TrimSpace(d.Detail); det != "" && det != strings.TrimSpace(d.Message) {
		segments = append(segments, det)
	}
	body := strings.Join(segments, ": ")
	if body == "" {
		return ""
	}
	if pathStr != "" {
		return fmt.Sprintf("[%s] %s", pathStr, body)
	}
	return body
}

func formatDiagnosticPath(steps []coreplugin.PathStep) string {
	if len(steps) == 0 {
		return ""
	}
	parts := make([]string, 0, len(steps))
	for _, step := range steps {
		if step.Attribute != nil {
			parts = append(parts, cvt.PtrToVal(step.Attribute))
			continue
		}
		if step.Key != nil {
			parts = append(parts, fmt.Sprintf("[%s]", strconv.Quote(cvt.PtrToVal(step.Key))))
			continue
		}
		if step.Index != nil {
			parts = append(parts, fmt.Sprintf("[%d]", cvt.PtrToVal(step.Index)))
		}
	}
	return strings.Join(parts, ".")
}

func hasErrorDiagnostics(diags []coreplugin.Diagnostic) bool {
	for _, d := range diags {
		if d.EffectiveSeverity() == tfjson.DiagnosticSeverityError {
			return true
		}
	}
	return false
}

func extractPriorPrivateSecrets(prior *iacstate.StateObject) []string {
	if prior == nil || prior.Private == "" {
		return nil
	}
	return []string{prior.Private}
}
