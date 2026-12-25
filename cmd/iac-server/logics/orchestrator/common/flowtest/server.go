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

// Package flowtest provides an in-memory httptest stub for data-service and task-server endpoints
// shared by plan and apply flow dispatcher unit tests.
package flowtest

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"

	"hcm/pkg/api/core"
	coreasync "hcm/pkg/api/core/async"
	coreiac "hcm/pkg/api/core/iac"
	coretask "hcm/pkg/api/core/task"
	iacapi "hcm/pkg/api/data-service/iac"
	taskapi "hcm/pkg/api/data-service/task"
	apits "hcm/pkg/api/task-server"
	"hcm/pkg/async/producer"
	"hcm/pkg/cc"
	"hcm/pkg/client"
	"hcm/pkg/criteria/enumor"
	"hcm/pkg/criteria/errf"
	"hcm/pkg/serviced"

	"github.com/stretchr/testify/require"
)

// StubCall records one HTTP call observed by Server.
type StubCall struct {
	Name string
	Req  any
}

// fakeDiscover directs both data-service and task-server clients to the local httptest server.
type fakeDiscover struct{ addr string }

func (d fakeDiscover) Discover(cc.Name) ([]string, error) { return []string{d.addr}, nil }
func (d fakeDiscover) Services() []cc.Name {
	return []cc.Name{cc.DataServiceName, cc.TaskServerName}
}
func (d fakeDiscover) ByLabels([]string) serviced.Discover             { return d }
func (d fakeDiscover) GetServiceAllNodeKeys(cc.Name) ([]string, error) { return nil, nil }

// Server is a stateful httptest server simulating data-service and task-server for flow tests.
type Server struct {
	mu                      sync.Mutex
	server                  *httptest.Server
	Calls                   []StubCall
	FailAt                  string
	PendingTimeoutFalseFail bool
	FailCancelFlow          bool
	RunMissing              bool

	Run       coreiac.Run
	Mgmts     map[string]*coretask.Management
	Flows     map[string]*coreasync.AsyncFlow
	mgmtSeq   int
	flowSeq   int
	detailSeq int
}

// NewServer starts a stateful httptest server and registers t.Cleanup to close it.
func NewServer(t *testing.T, failAt string) *Server {
	t.Helper()
	s := &Server{
		FailAt: failAt,
		Run:    coreiac.Run{ID: "run-1", BkBizID: 213, RepoID: "repo-1"},
		Mgmts:  make(map[string]*coretask.Management),
		Flows:  make(map[string]*coreasync.AsyncFlow),
	}
	s.server = httptest.NewServer(http.HandlerFunc(s.handle))
	t.Cleanup(s.server.Close)
	return s
}

// ClientSet returns a client.ClientSet wired to this test server.
func (s *Server) ClientSet() *client.ClientSet {
	return client.NewClientSet(s.server.Client(), fakeDiscover{addr: s.server.URL})
}

// Names returns the ordered list of recorded call names.
func (s *Server) Names() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	names := make([]string, 0, len(s.Calls))
	for _, call := range s.Calls {
		names = append(names, call.Name)
	}
	return names
}

// ResetCalls clears recorded calls without resetting in-memory run/task/flow state.
func (s *Server) ResetCalls() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.Calls = nil
}

func (s *Server) handle(w http.ResponseWriter, r *http.Request) {
	body, err := io.ReadAll(r.Body)
	if err != nil {
		writeTestError(w, fmt.Sprintf("read body failed: %v", err))
		return
	}

	switch {
	case r.Method == http.MethodPost && r.URL.Path == "/api/v1/data/iac_runs/list":
		var req core.ListReq
		if err := json.Unmarshal(body, &req); err != nil {
			writeTestError(w, fmt.Sprintf("decode ListReq failed: %v", err))
			return
		}
		if !s.recordAndCheck(w, "run.list", &req) {
			return
		}
		s.mu.Lock()
		var details []coreiac.Run
		if !s.RunMissing {
			details = []coreiac.Run{s.Run}
		}
		s.mu.Unlock()
		writeTestOK(w, &iacapi.IacRunListResult{Details: details})

	case r.Method == http.MethodPatch && r.URL.Path == "/api/v1/data/iac_runs/update":
		var req iacapi.IacRunBatchUpdateReq
		if err := json.Unmarshal(body, &req); err != nil {
			writeTestError(w, fmt.Sprintf("decode UpdateRunReq failed: %v", err))
			return
		}
		name := classifyRunUpdate(&req)
		if !s.recordAndCheck(w, name, &req) {
			return
		}
		s.mu.Lock()
		if len(req.Items) > 0 {
			s.applyRunUpdate(req.Items[0])
		}
		s.mu.Unlock()
		writeTestOK(w, nil)

	case r.Method == http.MethodPost && r.URL.Path == "/api/v1/data/task_managements/list":
		var req core.ListReq
		if err := json.Unmarshal(body, &req); err != nil {
			writeTestError(w, fmt.Sprintf("decode TaskManagement ListReq failed: %v", err))
			return
		}
		if !s.recordAndCheck(w, "mgmt.list", &req) {
			return
		}
		s.mu.Lock()
		details := make([]coretask.Management, 0, len(s.Mgmts))
		for _, m := range s.Mgmts {
			details = append(details, *m)
		}
		s.mu.Unlock()
		writeTestOK(w, &taskapi.ListManagementResult{Details: details})

	case r.Method == http.MethodPost && r.URL.Path == "/api/v1/data/task_managements/create":
		var req taskapi.CreateManagementReq
		if err := json.Unmarshal(body, &req); err != nil {
			writeTestError(w, fmt.Sprintf("decode CreateManagementReq failed: %v", err))
			return
		}
		if !s.recordAndCheck(w, "mgmt.create", &req) {
			return
		}
		s.mu.Lock()
		s.mgmtSeq++
		id := fmt.Sprintf("tm-%d", s.mgmtSeq)
		s.Mgmts[id] = &coretask.Management{
			ID:    id,
			State: req.Items[0].State,
		}
		s.mu.Unlock()
		writeTestOK(w, &core.BatchCreateResult{IDs: []string{id}})

	case r.Method == http.MethodPatch && r.URL.Path == "/api/v1/data/task_managements/update":
		var req taskapi.UpdateManagementReq
		if err := json.Unmarshal(body, &req); err != nil {
			writeTestError(w, fmt.Sprintf("decode UpdateManagementReq failed: %v", err))
			return
		}
		if !s.recordAndCheck(w, "mgmt.update", &req) {
			return
		}
		s.mu.Lock()
		for _, item := range req.Items {
			if m, ok := s.Mgmts[item.ID]; ok && len(item.FlowIDs) > 0 {
				m.FlowIDs = append([]string(nil), item.FlowIDs...)
			}
		}
		s.mu.Unlock()
		writeTestOK(w, nil)

	case r.Method == http.MethodPatch && r.URL.Path == "/api/v1/data/task_managements/cancel":
		var req taskapi.CancelReq
		if err := json.Unmarshal(body, &req); err != nil {
			writeTestError(w, fmt.Sprintf("decode CancelReq failed: %v", err))
			return
		}
		if !s.recordAndCheck(w, "mgmt.cancel", &req) {
			return
		}
		s.mu.Lock()
		for _, id := range req.IDs {
			if m, ok := s.Mgmts[id]; ok {
				m.State = enumor.TaskManagementCancel
			}
		}
		s.mu.Unlock()
		writeTestOK(w, nil)

	case r.Method == http.MethodPost && r.URL.Path == "/api/v1/data/task_details/create":
		var req taskapi.CreateDetailReq
		if err := json.Unmarshal(body, &req); err != nil {
			writeTestError(w, fmt.Sprintf("decode CreateDetailReq failed: %v", err))
			return
		}
		if !s.recordAndCheck(w, "detail.create", &req) {
			return
		}
		s.mu.Lock()
		ids := make([]string, len(req.Items))
		for i := range req.Items {
			s.detailSeq++
			ids[i] = fmt.Sprintf("td-%d", s.detailSeq)
		}
		s.mu.Unlock()
		writeTestOK(w, &core.BatchCreateResult{IDs: ids})

	case r.Method == http.MethodPatch && r.URL.Path == "/api/v1/data/task_details/update":
		var req taskapi.UpdateDetailReq
		if err := json.Unmarshal(body, &req); err != nil {
			writeTestError(w, fmt.Sprintf("decode UpdateDetailReq failed: %v", err))
			return
		}
		if !s.recordAndCheck(w, "detail.update", &req) {
			return
		}
		writeTestOK(w, nil)

	case r.Method == http.MethodPost && r.URL.Path == "/api/v1/task/custom_flows/create":
		var req apits.AddCustomFlowReq
		if err := json.Unmarshal(body, &req); err != nil {
			writeTestError(w, fmt.Sprintf("decode AddCustomFlowReq failed: %v", err))
			return
		}
		if !s.recordAndCheck(w, "flow.create", &req) {
			return
		}
		s.mu.Lock()
		s.flowSeq++
		id := fmt.Sprintf("flow-%d", s.flowSeq)
		state := enumor.FlowPending
		if req.IsInitState {
			state = enumor.FlowInit
		}
		s.Flows[id] = &coreasync.AsyncFlow{ID: id, Name: req.Name, State: state}
		s.mu.Unlock()
		writeTestOK(w, &core.CreateResult{ID: id})

	case r.Method == http.MethodPatch && r.URL.Path == "/api/v1/task/custom_flows/state/update":
		var req producer.UpdateCustomFlowStateOption
		if err := json.Unmarshal(body, &req); err != nil {
			writeTestError(w, fmt.Sprintf("decode UpdateCustomFlowStateOption failed: %v", err))
			return
		}
		name := "flow.pending"
		if len(req.FlowInfos) > 0 && req.FlowInfos[0].Target == enumor.FlowCancel {
			name = "flow.cancel"
		}
		s.mu.Lock()
		s.Calls = append(s.Calls, StubCall{Name: name, Req: &req})
		timeoutFalseFail := name == "flow.pending" && s.PendingTimeoutFalseFail
		failCancel := name == "flow.cancel" && s.FailCancelFlow
		shouldFail := s.FailAt == name
		if timeoutFalseFail {
			// Simulate server-side CAS succeeding before the response times out.
			for _, info := range req.FlowInfos {
				if fl, ok := s.Flows[info.ID]; ok && fl.State == info.Source {
					fl.State = info.Target
				}
			}
			s.PendingTimeoutFalseFail = false
		}
		if shouldFail || timeoutFalseFail || failCancel {
			s.mu.Unlock()
			writeTestError(w, fmt.Sprintf("stub failure: %s", name))
			return
		}
		for _, info := range req.FlowInfos {
			fl, ok := s.Flows[info.ID]
			if !ok || fl.State != info.Source {
				s.mu.Unlock()
				writeTestErrCode(w, errf.RecordNotUpdate, fmt.Sprintf("cas mismatch for flow %s: want %s", info.ID, info.Source))
				return
			}
			fl.State = info.Target
		}
		s.mu.Unlock()
		writeTestOK(w, nil)

	default:
		writeTestError(w, fmt.Sprintf("unexpected request: %s %s", r.Method, r.URL.Path))
	}
}

func (s *Server) applyRunUpdate(item iacapi.IacRunUpdateField) {
	if item.Phase != "" {
		s.Run.Phase = item.Phase
	}
	if item.PlanFlowID != "" {
		s.Run.PlanFlowID = item.PlanFlowID
	}
	if item.ApplyFlowID != "" {
		s.Run.ApplyFlowID = item.ApplyFlowID
	}
	if item.PlanTaskManagementID != "" {
		s.Run.PlanTaskManagementID = item.PlanTaskManagementID
	}
	if item.ApplyTaskManagementID != "" {
		s.Run.ApplyTaskManagementID = item.ApplyTaskManagementID
	}
	if jsonFieldSet(string(item.PlanGraph)) {
		s.Run.PlanGraph = json.RawMessage(item.PlanGraph)
	}
	if jsonFieldSet(string(item.ApplyGraph)) {
		s.Run.ApplyGraph = json.RawMessage(item.ApplyGraph)
	}
	if jsonFieldSet(string(item.PlanResults)) {
		s.Run.PlanResults = json.RawMessage(item.PlanResults)
	}
	if item.Reason != nil {
		s.Run.Reason = *item.Reason
	}
}

func (s *Server) recordAndCheck(w http.ResponseWriter, name string, req any) bool {
	s.mu.Lock()
	s.Calls = append(s.Calls, StubCall{Name: name, Req: req})
	shouldFail := s.FailAt == name
	s.mu.Unlock()

	if shouldFail {
		writeTestError(w, fmt.Sprintf("stub failure: %s", name))
		return false
	}
	return true
}

func jsonFieldSet(raw string) bool {
	return len(raw) > 0 && raw != "null"
}

func classifyRunUpdate(req *iacapi.IacRunBatchUpdateReq) string {
	if len(req.Items) == 0 {
		return "run.update"
	}
	item := req.Items[0]
	switch {
	case item.Phase == enumor.RunPhaseFailed:
		return "run.failed"
	case item.Phase == enumor.RunPhasePlanRunning:
		return "run.plan_running"
	case item.Phase == enumor.RunPhaseApplyRunning:
		return "run.apply_running"
	case item.ApplyTaskManagementID != "":
		return "run.apply_task_id"
	case item.PlanTaskManagementID != "":
		return "run.task_id"
	case item.Phase == enumor.RunPhaseApplyBuilding && jsonFieldSet(string(item.ApplyGraph)):
		return "run.apply_graph"
	case item.Phase == enumor.RunPhaseSucceeded && jsonFieldSet(string(item.ApplyGraph)):
		return "run.apply_succeeded"
	case item.Phase == enumor.RunPhaseSucceeded || item.Phase == enumor.RunPhaseApplyBuilding:
		return "run.complete"
	case item.Phase == enumor.RunPhasePlanBuilding:
		return "run.plan_graph"
	default:
		return "run.update"
	}
}

func writeTestOK(w http.ResponseWriter, data any) {
	w.Header().Set("Content-Type", "application/json")
	resp := map[string]any{"code": errf.OK, "message": "ok"}
	if data != nil {
		resp["data"] = data
	}
	_ = json.NewEncoder(w).Encode(resp)
}

func writeTestError(w http.ResponseWriter, msg string) {
	writeTestErrCode(w, errf.Unknown, msg)
}

func writeTestErrCode(w http.ResponseWriter, code int32, msg string) {
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(map[string]any{"code": code, "message": msg})
}

// ValidateCall runs request validation on a recorded StubCall.
func ValidateCall(call StubCall) error {
	switch req := call.Req.(type) {
	case *core.ListReq:
		return req.Validate()
	case *iacapi.IacRunBatchUpdateReq:
		return req.Validate()
	case *taskapi.CreateManagementReq:
		return req.Validate()
	case *taskapi.CreateDetailReq:
		return req.Validate()
	case *taskapi.UpdateManagementReq:
		return req.Validate()
	case *taskapi.UpdateDetailReq:
		return req.Validate()
	case *taskapi.CancelReq:
		return req.Validate()
	case *apits.AddCustomFlowReq:
		return req.Validate()
	case *producer.UpdateCustomFlowStateOption:
		return req.Validate()
	default:
		return errors.New("unknown request")
	}
}

// MustJSON marshals v to JSON or fails the test.
func MustJSON(t *testing.T, v any) []byte {
	t.Helper()
	raw, err := json.Marshal(v)
	require.NoError(t, err)
	return raw
}

// Remarshal round-trips src through JSON into dst.
func Remarshal(src any, dst any) error {
	raw, err := json.Marshal(src)
	if err != nil {
		return err
	}
	return json.Unmarshal(raw, dst)
}
