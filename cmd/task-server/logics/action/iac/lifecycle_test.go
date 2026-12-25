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
	"testing"

	taskserver "hcm/pkg/api/task-server"
	"hcm/pkg/iac/iacstate"
	"hcm/pkg/iacparser"
	cvt "hcm/pkg/tools/converter"
	toolsjson "hcm/pkg/tools/json"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestApplyIgnoreChangesExactPrefixAllZeroAndDeepCopy(t *testing.T) {
	prior := &iacstate.StateObject{
		State: map[string]any{
			"description": "",
			"count":       0,
			"enabled":     false,
			"nullable":    nil,
			"tags": map[string]any{
				"owner": "alice",
				"env":   "prod",
			},
			"disks": []any{
				map[string]any{"size": 50},
			},
		},
	}
	baseEval := func() map[string]any {
		return map[string]any{
			"description": "new-desc",
			"count":       5,
			"enabled":     true,
			"nullable":    "non-null",
			"tags": map[string]any{
				"owner": "bob",
				"env":   "staging",
			},
			"disks": []any{
				map[string]any{"size": 200},
			},
		}
	}

	evalIn := baseEval()
	got, err := applyIgnoreChanges(prior, &iacparser.Lifecycle{
		IgnoreChanges: []string{"description", "count", "enabled", "nullable", "tags.owner", "disks[0].size"},
	}, evalIn)
	require.NoError(t, err)
	assert.Equal(t, "", got["description"])
	assert.Equal(t, 0, got["count"])
	assert.Equal(t, false, got["enabled"])
	val, exists := got["nullable"]
	assert.True(t, exists)
	assert.Nil(t, val)
	assert.Equal(t, "alice", got["tags"].(map[string]any)["owner"])
	assert.Equal(t, "staging", got["tags"].(map[string]any)["env"])
	assert.Equal(t, 50, got["disks"].([]any)[0].(map[string]any)["size"])
	assert.Equal(t, "bob", evalIn["tags"].(map[string]any)["owner"])

	prefixOut, err := applyIgnoreChanges(prior, &iacparser.Lifecycle{
		IgnoreChanges: []string{"tags"},
	}, baseEval())
	require.NoError(t, err)
	assert.Equal(t, map[string]any{"owner": "alice", "env": "prod"}, prefixOut["tags"])

	allOut, err := applyIgnoreChanges(prior, &iacparser.Lifecycle{
		IgnoreChanges: []string{"all"},
	}, baseEval())
	require.NoError(t, err)
	assert.True(t, toolsjson.DeepEqual(prior.State, allOut))
	allOut["tags"].(map[string]any)["owner"] = "mutated"
	assert.Equal(t, "alice", prior.State["tags"].(map[string]any)["owner"])
}

func TestApplyIgnoreChangesStructuredMapAndSlicePaths(t *testing.T) {
	prior := &iacstate.StateObject{
		State: map[string]any{
			"tags": map[string]any{
				"app.k8s.io/name": "old-app",
				"8080":            "old-port",
				`a"b\c`:           "old-escaped",
			},
			"labels_map": map[string]any{
				"app.k8s.io/instance": map[string]any{"tag_id": "tag-old", "env": "prod"},
				"中文.标签":               map[string]any{"value": "old-cn"},
			},
			"data_disks": []any{map[string]any{"kms_key_id": "kms-old"}},
		},
	}
	evalCfg := map[string]any{
		"tags": map[string]any{
			"app.k8s.io/name": "new-app",
			"8080":            "new-port",
			`a"b\c`:           "new-escaped",
			"extra.key":       "added",
		},
		"labels_map": map[string]any{
			"app.k8s.io/instance": map[string]any{"tag_id": "tag-new", "env": "staging"},
			"中文.标签":               map[string]any{"value": "new-cn"},
		},
		"data_disks": []any{map[string]any{"kms_key_id": "kms-new"}},
	}

	got, err := applyIgnoreChanges(prior, &iacparser.Lifecycle{
		IgnoreChanges: []string{
			`tags["app.k8s.io/name"]`,
			`tags["8080"]`,
			`tags["a\"b\\c"]`,
			`tags["extra.key"]`,
			`labels_map["app.k8s.io/instance"].tag_id`,
			`labels_map["中文.标签"]["value"]`,
			"data_disks[0].kms_key_id",
		},
	}, evalCfg)
	require.NoError(t, err)

	tags := got["tags"].(map[string]any)
	assert.Equal(t, "old-app", tags["app.k8s.io/name"])
	assert.Equal(t, "old-port", tags["8080"])
	assert.Equal(t, "old-escaped", tags[`a"b\c`])
	_, extraExists := tags["extra.key"]
	assert.False(t, extraExists)

	labelsMap := got["labels_map"].(map[string]any)
	assert.Equal(t, "tag-old", labelsMap["app.k8s.io/instance"].(map[string]any)["tag_id"])
	assert.Equal(t, "staging", labelsMap["app.k8s.io/instance"].(map[string]any)["env"])
	assert.Equal(t, "old-cn", labelsMap["中文.标签"].(map[string]any)["value"])
	assert.Equal(t, "kms-old", got["data_disks"].([]any)[0].(map[string]any)["kms_key_id"])
}

func TestApplyIgnoreChangesMissingKeysNewResourceAndErrors(t *testing.T) {
	// 新建节点跳过 ignore_changes
	newCfg := map[string]any{"tags": map[string]any{"owner": "bob"}}
	gotNew, err := applyIgnoreChanges(nil, &iacparser.Lifecycle{
		IgnoreChanges: []string{"tags.owner"},
	}, newCfg)
	require.NoError(t, err)
	assert.Equal(t, "bob", gotNew["tags"].(map[string]any)["owner"])

	// 存量节点中不存在的 key 应从结果中移除且不 panic
	prior := &iacstate.StateObject{
		State: map[string]any{
			"tags":  map[string]any{"owner": "alice", "0": "zero"},
			"disks": []any{map[string]any{"size": 50}},
		},
	}
	evalCfg := map[string]any{
		"tags":  map[string]any{"owner": "alice", "nonexistent": "added", "0": "new-zero"},
		"disks": []any{map[string]any{"size": 200}},
	}
	gotMissing, err := applyIgnoreChanges(prior, &iacparser.Lifecycle{
		IgnoreChanges: []string{"tags.nonexistent", "missing_top.sub"},
	}, evalCfg)
	require.NoError(t, err)
	_, stillExists := gotMissing["tags"].(map[string]any)["nonexistent"]
	assert.False(t, stillExists)

	// 非法路径与容器类型不匹配（如对 map 用 [0] 或对 slice 用 ["0"]）报错
	for _, badPath := range []string{
		"tags..owner",
		".tags",
		"tags. owner",
		`tags["unclosed`,
		"tags[0]",
		`disks["0"].size`,
	} {
		_, err = applyIgnoreChanges(prior, &iacparser.Lifecycle{IgnoreChanges: []string{badPath}}, evalCfg)
		require.Errorf(t, err, "expected error for path %q", badPath)
	}
	badPrior := &iacstate.StateObject{State: map[string]any{"tags": "scalar-string"}}
	_, err = applyIgnoreChanges(badPrior, &iacparser.Lifecycle{IgnoreChanges: []string{"tags.owner"}}, evalCfg)
	require.Error(t, err)
}

type replaceTriggeredCase struct {
	name     string
	refs     []string
	upstream map[string]*UpstreamPlanInfo
	wantHits []string
	wantErr  bool
}

func makeUpstreamPlan(blockID string, priorState, plannedState map[string]any,
	unknownPaths, triggeredBy []string, hasDiff *bool) map[string]*UpstreamPlanInfo {

	var prior *iacstate.StateObject
	if priorState != nil {
		prior = &iacstate.StateObject{State: priorState}
	}
	return map[string]*UpstreamPlanInfo{
		blockID: {
			Prior: prior,
			Result: &taskserver.PlanTaskResult{
				BlockID:      blockID,
				PlannedState: plannedState,
				UnknownPaths: unknownPaths,
				TriggeredBy:  triggeredBy,
				HasDiff:      hasDiff,
			},
		},
	}
}

func replaceTriggeredCases() []replaceTriggeredCase {
	return []replaceTriggeredCase{
		{
			name: "attribute value changed",
			refs: []string{"tencentcloud_security_group.sg.id"},
			upstream: makeUpstreamPlan("tencentcloud_security_group.sg", map[string]any{"id": "sg-1"},
				map[string]any{"id": "sg-2"}, nil, nil, nil),
			wantHits: []string{"tencentcloud_security_group.sg.id"},
		},
		{
			name: "attribute in unknown_paths",
			refs: []string{"module.net.tencentcloud_subnet.sub[0].id"},
			upstream: makeUpstreamPlan("module.net.tencentcloud_subnet.sub[0]", map[string]any{"id": "sub-1"},
				map[string]any{"id": nil}, []string{"id"}, nil, nil),
			wantHits: []string{"module.net.tencentcloud_subnet.sub[0].id"},
		},
		{
			name: "for_each string key whole instance HasDiff true",
			refs: []string{`tencentcloud_subnet.sub["gz"]`},
			upstream: makeUpstreamPlan(`tencentcloud_subnet.sub["gz"]`, map[string]any{"cidr": "10.0.0.0/24"},
				map[string]any{"cidr": "10.0.1.0/24"}, nil, nil, cvt.ValToPtr(true)),
			wantHits: []string{`tencentcloud_subnet.sub["gz"]`},
		},
		{
			name: "cascade trigger via upstream TriggeredBy",
			refs: []string{"tencentcloud_security_group.sg.id"},
			upstream: makeUpstreamPlan("tencentcloud_security_group.sg", map[string]any{"id": "sg-1"},
				map[string]any{"id": "sg-1"}, nil, []string{"tencentcloud_vpc.main.id"}, nil),
			wantHits: []string{"tencentcloud_security_group.sg.id"},
		},
		{
			name: "both null and not unknown does not false-trigger",
			refs: []string{"tencentcloud_security_group.sg.memo"},
			upstream: makeUpstreamPlan("tencentcloud_security_group.sg", map[string]any{"memo": nil},
				map[string]any{"memo": nil}, nil, nil, nil),
			wantHits: []string{},
		},
		{
			name: "numeric normalization int vs float64 equal does not trigger",
			refs: []string{"tencentcloud_security_group.sg.port"},
			upstream: makeUpstreamPlan("tencentcloud_security_group.sg", map[string]any{"port": int64(80)},
				map[string]any{"port": float64(80)}, nil, nil, nil),
			wantHits: []string{},
		},
		{
			name: "structured map key and slice index attribute change triggers",
			refs: []string{`tencentcloud_instance.web.tags["app.k8s.io/name"]`, "tencentcloud_instance.web.disks[0].size"},
			upstream: makeUpstreamPlan("tencentcloud_instance.web",
				map[string]any{
					"tags":  map[string]any{"app.k8s.io/name": "v1"},
					"disks": []any{map[string]any{"size": 50}},
				},
				map[string]any{
					"tags":  map[string]any{"app.k8s.io/name": "v2"},
					"disks": []any{map[string]any{"size": 100}},
				}, nil, nil, nil),
			wantHits: []string{`tencentcloud_instance.web.tags["app.k8s.io/name"]`, "tencentcloud_instance.web.disks[0].size"},
		},
		{
			name: "structured unknown_paths parent and child prefix match",
			refs: []string{
				"tencentcloud_instance.web.disks",
				`tencentcloud_instance.web.labels_map["app.k8s.io/name"].tag_id`,
			},
			upstream: makeUpstreamPlan("tencentcloud_instance.web",
				map[string]any{
					"disks":      []any{map[string]any{"size": 50}},
					"labels_map": map[string]any{"app.k8s.io/name": map[string]any{"tag_id": "t-1"}},
				},
				map[string]any{
					"disks":      []any{map[string]any{"size": 50}},
					"labels_map": map[string]any{"app.k8s.io/name": map[string]any{"tag_id": "t-1"}},
				},
				[]string{"disks[0].size", `labels_map["app.k8s.io/name"]`}, nil, nil),
			wantHits: []string{
				"tencentcloud_instance.web.disks",
				`tencentcloud_instance.web.labels_map["app.k8s.io/name"].tag_id`,
			},
		},
		{
			name: "slice index does not false-match map key with same digits in unknown_paths",
			refs: []string{"tencentcloud_instance.web.disks[0]"},
			upstream: makeUpstreamPlan("tencentcloud_instance.web",
				map[string]any{"disks": []any{"d-1"}},
				map[string]any{"disks": []any{"d-1"}},
				[]string{`disks["0"]`}, nil, nil),
			wantHits: []string{},
		},
		{
			name: "attr step does not false-match map key step in unknown_paths",
			refs: []string{"tencentcloud_instance.web.tags.env"},
			upstream: makeUpstreamPlan("tencentcloud_instance.web",
				map[string]any{"tags": map[string]any{"env": "prod"}},
				map[string]any{"tags": map[string]any{"env": "prod"}},
				[]string{`tags["env"]`}, nil, nil),
			wantHits: []string{},
		},
		{
			name:     "missing upstream reference returns error",
			refs:     []string{"tencentcloud_security_group.missing.id"},
			upstream: map[string]*UpstreamPlanInfo{},
			wantErr:  true,
		},
	}
}

func TestEvalReplaceTriggeredByAllConditions(t *testing.T) {
	selfPrior := &iacstate.StateObject{State: map[string]any{"id": "web-1"}}

	hits, err := evalReplaceTriggeredBy(nil, &iacparser.Lifecycle{
		ReplaceTriggeredBy: []string{"tencentcloud_security_group.sg.id"},
	}, map[string]*UpstreamPlanInfo{})
	require.NoError(t, err)
	assert.Empty(t, hits)

	for _, tc := range replaceTriggeredCases() {
		t.Run(tc.name, func(t *testing.T) {
			got, evalErr := evalReplaceTriggeredBy(selfPrior, &iacparser.Lifecycle{
				ReplaceTriggeredBy: tc.refs,
			}, tc.upstream)
			if tc.wantErr {
				require.Error(t, evalErr)
				return
			}
			require.NoError(t, evalErr)
			assert.Equal(t, tc.wantHits, got)
		})
	}
}
