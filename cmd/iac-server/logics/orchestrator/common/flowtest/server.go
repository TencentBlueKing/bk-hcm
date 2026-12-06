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
// shared by plan, apply, and orchestrator unit tests.
package flowtest

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"hcm/pkg/api/core"
	coreasync "hcm/pkg/api/core/async"
	coreiac "hcm/pkg/api/core/iac"
	coretask "hcm/pkg/api/core/task"
	coretenant "hcm/pkg/api/core/tenant"
	iacapi "hcm/pkg/api/data-service/iac"
	taskapi "hcm/pkg/api/data-service/task"
	apits "hcm/pkg/api/task-server"
	"hcm/pkg/async/producer"
	"hcm/pkg/cc"
	"hcm/pkg/client"
	"hcm/pkg/criteria/constant"
	"hcm/pkg/criteria/enumor"
	"hcm/pkg/criteria/errf"
	tableasync "hcm/pkg/dal/table/async"
	tabletypes "hcm/pkg/dal/table/types"
	"hcm/pkg/runtime/filter"
	"hcm/pkg/serviced"

	"github.com/stretchr/testify/require"
)

// StubCall records one HTTP call observed by Server.
type StubCall struct {
	Name     string
	TenantID string
	Req      any
}

// fakeDiscover directs both data-service and task-server clients to the local httptest server.
type fakeDiscover struct{ addr string }

func (d fakeDiscover) Discover(cc.Name) ([]string, error) { return []string{d.addr}, nil }
func (d fakeDiscover) Services() []cc.Name {
	return []cc.Name{cc.DataServiceName, cc.TaskServerName}
}
func (d fakeDiscover) ByLabels([]string) serviced.Discover             { return d }
func (d fakeDiscover) GetServiceAllNodeKeys(cc.Name) ([]string, error) { return nil, nil }

// Server is a stateful httptest server simulating data-service and task-server for flow and orchestrator tests.
type Server struct {
	mu                      sync.Mutex
	server                  *httptest.Server
	Calls                   []StubCall
	FailAt                  string
	TransientFailures       map[string]int
	PendingTimeoutFalseFail bool
	FailCancelFlow          bool
	RunMissing              bool

	// Legacy single-run field preserved for plan/flow_test.go and apply/flow_test.go.
	Run coreiac.Run

	// Multi-run state used by orchestrator tests when MultiRun is true.
	MultiRun bool
	Runs     map[string]*coreiac.Run
	RunOrder []string
	States   []coreiac.IacState
	Tenants  []coretenant.Tenant

	Mgmts map[string]*coretask.Management
	Flows map[string]*coreasync.AsyncFlow
	Tasks map[string][]coreasync.AsyncFlowTask

	runSeq    int
	mgmtSeq   int
	flowSeq   int
	taskSeq   int
	detailSeq int
}

// NewServer starts a stateful httptest server (legacy single-run mode by default) and registers t.Cleanup to close it.
func NewServer(t *testing.T, failAt string) *Server {
	t.Helper()
	s := &Server{
		FailAt:            failAt,
		TransientFailures: make(map[string]int),
		Run:               coreiac.Run{ID: "run-1", BkBizID: 213, RepoID: "repo-1"},
		Runs:              make(map[string]*coreiac.Run),
		Mgmts:             make(map[string]*coretask.Management),
		Flows:             make(map[string]*coreasync.AsyncFlow),
		Tasks:             make(map[string][]coreasync.AsyncFlowTask),
	}
	s.server = httptest.NewServer(http.HandlerFunc(s.handle))
	t.Cleanup(s.server.Close)
	return s
}

// NewMultiServer starts a stateful httptest server in multi-run mode.
func NewMultiServer(t *testing.T) *Server {
	t.Helper()
	s := NewServer(t, "")
	s.MultiRun = true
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

// CallTenants returns the TenantID header values recorded for calls matching name.
func (s *Server) CallTenants(name string) []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	var tenants []string
	for _, call := range s.Calls {
		if call.Name == name {
			tenants = append(tenants, call.TenantID)
		}
	}
	return tenants
}

// CountCalls returns how many recorded calls matched name.
func (s *Server) CountCalls(name string) int {
	s.mu.Lock()
	defer s.mu.Unlock()
	n := 0
	for _, call := range s.Calls {
		if call.Name == name {
			n++
		}
	}
	return n
}

// ResetCalls clears recorded calls without resetting in-memory run/task/flow state.
func (s *Server) ResetCalls() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.Calls = nil
}

// InjectTransientFailure causes the next count calls matching callName to fail with a transient error.
func (s *Server) InjectTransientFailure(callName string, count int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.TransientFailures[callName] = count
}

// AddTenant registers a tenant record returned by /tenants/list.
func (s *Server) AddTenant(tenantID string, status enumor.TenantStatus) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.Tenants = append(s.Tenants, coretenant.Tenant{
		ID:       tenantID,
		TenantID: tenantID,
		Status:   status,
	})
}

// AddState appends an iac_state record.
func (s *Server) AddState(st coreiac.IacState) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.States = append(s.States, st)
}

// ListStates returns a copy of all stored iac_state rows.
func (s *Server) ListStates() []coreiac.IacState {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]coreiac.IacState, len(s.States))
	copy(out, s.States)
	return out
}

// AddRun inserts or overwrites a run in multi-run mode.
func (s *Server) AddRun(run coreiac.Run) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, exists := s.Runs[run.ID]; !exists {
		s.RunOrder = append(s.RunOrder, run.ID)
	}
	cp := run
	s.Runs[run.ID] = &cp
}

// GetRun returns a snapshot of the stored run by ID.
func (s *Server) GetRun(runID string) (coreiac.Run, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.MultiRun {
		if s.Run.ID == runID {
			return s.Run, true
		}
		return coreiac.Run{}, false
	}
	r, ok := s.Runs[runID]
	if !ok {
		return coreiac.Run{}, false
	}
	return *r, true
}

// AddManagement inserts a task_management row directly.
func (s *Server) AddManagement(mgmt coretask.Management) {
	s.mu.Lock()
	defer s.mu.Unlock()
	cp := mgmt
	s.Mgmts[mgmt.ID] = &cp
}

// GetManagement returns a snapshot of a task_management row by ID.
func (s *Server) GetManagement(id string) (coretask.Management, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	m, ok := s.Mgmts[id]
	if !ok {
		return coretask.Management{}, false
	}
	return *m, true
}

// AddFlow seeds a flow and optional tasks directly.
func (s *Server) AddFlow(flow coreasync.AsyncFlow, tasks []coreasync.AsyncFlowTask) {
	s.mu.Lock()
	defer s.mu.Unlock()
	cp := flow
	s.Flows[flow.ID] = &cp
	if tasks != nil {
		copied := make([]coreasync.AsyncFlowTask, len(tasks))
		copy(copied, tasks)
		s.Tasks[flow.ID] = copied
	}
}

// GetFlow returns a snapshot of a stored flow by ID.
func (s *Server) GetFlow(flowID string) (coreasync.AsyncFlow, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	f, ok := s.Flows[flowID]
	if !ok {
		return coreasync.AsyncFlow{}, false
	}
	return *f, true
}

// FlowsByName returns snapshots of all stored flows matching name.
func (s *Server) FlowsByName(name enumor.FlowName) []coreasync.AsyncFlow {
	s.mu.Lock()
	defer s.mu.Unlock()
	var out []coreasync.AsyncFlow
	for _, f := range s.Flows {
		if f.Name == name {
			out = append(out, *f)
		}
	}
	return out
}

// GetFlowTasks returns a copy of all tasks belonging to flowID.
func (s *Server) GetFlowTasks(flowID string) []coreasync.AsyncFlowTask {
	s.mu.Lock()
	defer s.mu.Unlock()
	tasks := s.Tasks[flowID]
	out := make([]coreasync.AsyncFlowTask, len(tasks))
	copy(out, tasks)
	return out
}

// SetFlowState updates the state and optional reason of a stored flow.
func (s *Server) SetFlowState(flowID string, state enumor.FlowState, reasonMsg string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if f, ok := s.Flows[flowID]; ok {
		f.State = state
		if reasonMsg != "" {
			f.Reason = &tableasync.Reason{Message: reasonMsg}
		}
	}
}

// CompletePlanFlow sets every task in flowID to TaskSuccess with its corresponding PlanNodeTaskResult
// and marks the flow FlowSuccess.
func (s *Server) CompletePlanFlow(t *testing.T, flowID string, results map[string]coreiac.PlanNodeTaskResult) {
	t.Helper()
	s.mu.Lock()
	defer s.mu.Unlock()
	tasks := s.Tasks[flowID]
	for i := range tasks {
		tasks[i].State = enumor.TaskSuccess
		if res, ok := results[tasks[i].ActionID]; ok {
			raw, err := json.Marshal(res)
			require.NoError(t, err)
			tasks[i].Result = tabletypes.JsonField(raw)
		}
	}
	s.Tasks[flowID] = tasks
	if f, ok := s.Flows[flowID]; ok {
		f.State = enumor.FlowSuccess
	}
}

func (s *Server) handle(w http.ResponseWriter, r *http.Request) {
	body, err := io.ReadAll(r.Body)
	if err != nil {
		writeTestError(w, fmt.Sprintf("read body failed: %v", err))
		return
	}
	reqTenant := r.Header.Get(constant.TenantIDKey)

	switch {
	case r.Method == http.MethodPost && r.URL.Path == "/api/v1/data/iac_runs/create":
		var req iacapi.IacRunBatchCreateReq
		if err := json.Unmarshal(body, &req); err != nil {
			writeTestError(w, fmt.Sprintf("decode IacRunBatchCreateReq failed: %v", err))
			return
		}
		if !s.recordAndCheck(w, "run.create", reqTenant, &req) {
			return
		}
		s.mu.Lock()
		ids := make([]string, 0, len(req.Items))
		for _, item := range req.Items {
			s.runSeq++
			id := fmt.Sprintf("run-%d", s.runSeq)
			run := coreiac.Run{
				ID:                    id,
				BkBizID:               item.BkBizID,
				RepoID:                item.RepoID,
				SpecID:                item.SpecID,
				SpecVersion:           item.SpecVersion,
				Mode:                  item.Mode,
				Phase:                 item.Phase,
				PlanTaskManagementID:  item.PlanTaskManagementID,
				ApplyTaskManagementID: item.ApplyTaskManagementID,
				PlanFlowID:            item.PlanFlowID,
				ApplyFlowID:           item.ApplyFlowID,
				Reason:                item.Reason,
			}
			if len(item.PlanGraph) > 0 {
				run.PlanGraph = json.RawMessage(item.PlanGraph)
			}
			if len(item.PlanResults) > 0 {
				run.PlanResults = json.RawMessage(item.PlanResults)
			}
			if len(item.ApplyGraph) > 0 {
				run.ApplyGraph = json.RawMessage(item.ApplyGraph)
			}
			if s.MultiRun {
				s.Runs[id] = &run
				s.RunOrder = append(s.RunOrder, id)
			} else {
				s.Run = run
			}
			ids = append(ids, id)
		}
		s.mu.Unlock()
		writeTestOK(w, &core.BatchCreateResult{IDs: ids})

	case r.Method == http.MethodPost && r.URL.Path == "/api/v1/data/iac_runs/list":
		var req core.ListReq
		if err := json.Unmarshal(body, &req); err != nil {
			writeTestError(w, fmt.Sprintf("decode ListReq failed: %v", err))
			return
		}
		if !s.recordAndCheck(w, "run.list", reqTenant, &req) {
			return
		}
		s.mu.Lock()
		var details []coreiac.Run
		if !s.MultiRun {
			if !s.RunMissing {
				details = []coreiac.Run{s.Run}
			}
		} else {
			matched := make([]coreiac.Run, 0, len(s.RunOrder))
			for _, id := range s.RunOrder {
				if run, ok := s.Runs[id]; ok && matchRunFilter(run, req.Filter) {
					matched = append(matched, *run)
				}
			}
			details = paginateSlice(matched, req.Page)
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
		if !s.recordAndCheck(w, name, reqTenant, &req) {
			return
		}
		s.mu.Lock()
		if !s.MultiRun {
			if len(req.Items) > 0 {
				applyRunUpdateTo(&s.Run, req.Items[0])
			}
		} else {
			for _, item := range req.Items {
				run, ok := s.Runs[item.ID]
				if !ok {
					s.mu.Unlock()
					writeTestError(w, fmt.Sprintf("run not found: %s", item.ID))
					return
				}
				applyRunUpdateTo(run, item)
			}
		}
		s.mu.Unlock()
		writeTestOK(w, nil)

	case r.Method == http.MethodPost && r.URL.Path == "/api/v1/data/iac_state/list":
		var req iacapi.IacStateListReq
		if err := json.Unmarshal(body, &req); err != nil {
			writeTestError(w, fmt.Sprintf("decode IacStateListReq failed: %v", err))
			return
		}
		if !s.recordAndCheck(w, "state.list", reqTenant, &req) {
			return
		}
		s.mu.Lock()
		matched := make([]coreiac.IacState, 0, len(s.States))
		for i := range s.States {
			if matchStateFilter(&s.States[i], req.Filter) {
				matched = append(matched, s.States[i])
			}
		}
		pageRows := paginateSlice(matched, req.Page)
		s.mu.Unlock()
		writeTestOK(w, &iacapi.IacStateListResult{Details: pageRows})

	case r.Method == http.MethodPost && r.URL.Path == "/api/v1/data/tenants/list":
		var req core.ListReq
		if err := json.Unmarshal(body, &req); err != nil {
			writeTestError(w, fmt.Sprintf("decode Tenant ListReq failed: %v", err))
			return
		}
		if !s.recordAndCheck(w, "tenant.list", reqTenant, &req) {
			return
		}
		s.mu.Lock()
		matched := make([]coretenant.Tenant, 0, len(s.Tenants))
		for _, ten := range s.Tenants {
			if matchTenantFilter(ten, req.Filter) {
				matched = append(matched, ten)
			}
		}
		pageRows := paginateSlice(matched, req.Page)
		s.mu.Unlock()
		writeTestOK(w, &core.ListResultT[coretenant.Tenant]{Details: pageRows})

	case r.Method == http.MethodPost && r.URL.Path == "/api/v1/data/task_managements/list":
		var req core.ListReq
		if err := json.Unmarshal(body, &req); err != nil {
			writeTestError(w, fmt.Sprintf("decode TaskManagement ListReq failed: %v", err))
			return
		}
		if !s.recordAndCheck(w, "mgmt.list", reqTenant, &req) {
			return
		}
		s.mu.Lock()
		details := make([]coretask.Management, 0, len(s.Mgmts))
		for _, m := range s.Mgmts {
			if matchMgmtFilter(m, req.Filter) {
				details = append(details, *m)
			}
		}
		s.mu.Unlock()
		writeTestOK(w, &taskapi.ListManagementResult{Details: details})

	case r.Method == http.MethodPost && r.URL.Path == "/api/v1/data/task_managements/create":
		var req taskapi.CreateManagementReq
		if err := json.Unmarshal(body, &req); err != nil {
			writeTestError(w, fmt.Sprintf("decode CreateManagementReq failed: %v", err))
			return
		}
		if !s.recordAndCheck(w, "mgmt.create", reqTenant, &req) {
			return
		}
		s.mu.Lock()
		s.mgmtSeq++
		id := fmt.Sprintf("tm-%d", s.mgmtSeq)
		s.Mgmts[id] = &coretask.Management{
			ID:      id,
			BkBizID: req.Items[0].BkBizID,
			State:   req.Items[0].State,
		}
		s.mu.Unlock()
		writeTestOK(w, &core.BatchCreateResult{IDs: []string{id}})

	case r.Method == http.MethodPatch && r.URL.Path == "/api/v1/data/task_managements/update":
		var req taskapi.UpdateManagementReq
		if err := json.Unmarshal(body, &req); err != nil {
			writeTestError(w, fmt.Sprintf("decode UpdateManagementReq failed: %v", err))
			return
		}
		if !s.recordAndCheck(w, "mgmt.update", reqTenant, &req) {
			return
		}
		s.mu.Lock()
		for _, item := range req.Items {
			if m, ok := s.Mgmts[item.ID]; ok {
				if len(item.FlowIDs) > 0 {
					m.FlowIDs = append([]string(nil), item.FlowIDs...)
				}
				if item.State != "" {
					m.State = item.State
				}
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
		if !s.recordAndCheck(w, "mgmt.cancel", reqTenant, &req) {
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
		if !s.recordAndCheck(w, "detail.create", reqTenant, &req) {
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
		if !s.recordAndCheck(w, "detail.update", reqTenant, &req) {
			return
		}
		writeTestOK(w, nil)

	case r.Method == http.MethodPost && r.URL.Path == "/api/v1/task/custom_flows/create":
		var req apits.AddCustomFlowReq
		if err := json.Unmarshal(body, &req); err != nil {
			writeTestError(w, fmt.Sprintf("decode AddCustomFlowReq failed: %v", err))
			return
		}
		if !s.recordAndCheck(w, "flow.create", reqTenant, &req) {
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
		flowTasks := make([]coreasync.AsyncFlowTask, 0, len(req.Tasks))
		for _, task := range req.Tasks {
			s.taskSeq++
			rawParams, _ := json.Marshal(task.Params)
			dependOn := make(tabletypes.StringArray, len(task.DependOn))
			for i, d := range task.DependOn {
				dependOn[i] = string(d)
			}
			flowTasks = append(flowTasks, coreasync.AsyncFlowTask{
				ID:         fmt.Sprintf("task-%d", s.taskSeq),
				FlowID:     id,
				FlowName:   req.Name,
				ActionID:   string(task.ActionID),
				ActionName: task.ActionName,
				Params:     tabletypes.JsonField(rawParams),
				DependOn:   dependOn,
				State:      enumor.TaskPending,
			})
		}
		s.Tasks[id] = flowTasks
		s.mu.Unlock()
		writeTestOK(w, &core.CreateResult{ID: id})

	case r.Method == http.MethodGet && strings.HasPrefix(r.URL.Path, "/api/v1/task/flows/"):
		flowID := strings.TrimPrefix(r.URL.Path, "/api/v1/task/flows/")
		if !s.recordAndCheck(w, "flow.get", reqTenant, flowID) {
			return
		}
		s.mu.Lock()
		flow, ok := s.Flows[flowID]
		var respFlow *coreasync.AsyncFlow
		if ok {
			cp := *flow
			respFlow = &cp
		}
		s.mu.Unlock()
		if !ok {
			writeTestErrCode(w, errf.RecordNotFound, fmt.Sprintf("flow not found: %s", flowID))
			return
		}
		writeTestOK(w, respFlow)

	case r.Method == http.MethodPost && r.URL.Path == "/api/v1/task/tasks/list":
		var req core.ListReq
		if err := json.Unmarshal(body, &req); err != nil {
			writeTestError(w, fmt.Sprintf("decode Task ListReq failed: %v", err))
			return
		}
		if !s.recordAndCheck(w, "task.list", reqTenant, &req) {
			return
		}
		s.mu.Lock()
		flowID := extractEqualStringRule(req.Filter, "flow_id")
		var matched []coreasync.AsyncFlowTask
		if flowID != "" {
			matched = append(matched, s.Tasks[flowID]...)
		} else {
			for _, list := range s.Tasks {
				matched = append(matched, list...)
			}
		}
		pageRows := paginateSlice(matched, req.Page)
		s.mu.Unlock()
		writeTestOK(w, &apits.ListTaskResult{Details: pageRows})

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
		s.Calls = append(s.Calls, StubCall{Name: name, TenantID: reqTenant, Req: &req})
		timeoutFalseFail := name == "flow.pending" && s.PendingTimeoutFalseFail
		failCancel := name == "flow.cancel" && s.FailCancelFlow
		shouldFail := s.FailAt == name || s.consumeTransientFailureLocked(name)
		if timeoutFalseFail {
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

func applyRunUpdateTo(run *coreiac.Run, item iacapi.IacRunUpdateField) {
	if item.Phase != "" {
		run.Phase = item.Phase
	}
	if item.PlanFlowID != "" {
		run.PlanFlowID = item.PlanFlowID
	}
	if item.ApplyFlowID != "" {
		run.ApplyFlowID = item.ApplyFlowID
	}
	if item.PlanTaskManagementID != "" {
		run.PlanTaskManagementID = item.PlanTaskManagementID
	}
	if item.ApplyTaskManagementID != "" {
		run.ApplyTaskManagementID = item.ApplyTaskManagementID
	}
	if jsonFieldSet(string(item.PlanGraph)) {
		run.PlanGraph = json.RawMessage(item.PlanGraph)
	}
	if jsonFieldSet(string(item.ApplyGraph)) {
		run.ApplyGraph = json.RawMessage(item.ApplyGraph)
	}
	if jsonFieldSet(string(item.PlanResults)) {
		run.PlanResults = json.RawMessage(item.PlanResults)
	}
	if item.Reason != nil {
		run.Reason = *item.Reason
	}
}

func (s *Server) consumeTransientFailureLocked(name string) bool {
	if n := s.TransientFailures[name]; n > 0 {
		s.TransientFailures[name] = n - 1
		return true
	}
	return false
}

func (s *Server) recordAndCheck(w http.ResponseWriter, name, tenantID string, req any) bool {
	s.mu.Lock()
	s.Calls = append(s.Calls, StubCall{Name: name, TenantID: tenantID, Req: req})
	shouldFail := s.FailAt == name || s.consumeTransientFailureLocked(name)
	s.mu.Unlock()

	if shouldFail {
		writeTestError(w, fmt.Sprintf("stub failure: %s", name))
		return false
	}
	return true
}

func matchRunFilter(run *coreiac.Run, expr *filter.Expression) bool {
	if expr == nil || len(expr.Rules) == 0 {
		return true
	}
	for _, rule := range expr.Rules {
		atom, ok := rule.(*filter.AtomRule)
		if !ok {
			continue
		}
		switch atom.Field {
		case "id":
			if !matchAtomString(run.ID, atom) {
				return false
			}
		case "phase":
			if !matchAtomString(string(run.Phase), atom) {
				return false
			}
		}
	}
	return true
}

func matchStateFilter(st *coreiac.IacState, expr *filter.Expression) bool {
	if expr == nil || len(expr.Rules) == 0 {
		return true
	}
	for _, rule := range expr.Rules {
		atom, ok := rule.(*filter.AtomRule)
		if !ok {
			continue
		}
		switch atom.Field {
		case "repository_id":
			if !matchAtomString(st.RepositoryID, atom) {
				return false
			}
		case "import_from_spec_id":
			if !matchAtomString(st.ImportFromSpecID, atom) {
				return false
			}
		}
	}
	return true
}

func matchTenantFilter(ten coretenant.Tenant, expr *filter.Expression) bool {
	if expr == nil || len(expr.Rules) == 0 {
		return true
	}
	for _, rule := range expr.Rules {
		atom, ok := rule.(*filter.AtomRule)
		if ok && atom.Field == "status" && !matchAtomString(string(ten.Status), atom) {
			return false
		}
	}
	return true
}

func matchMgmtFilter(m *coretask.Management, expr *filter.Expression) bool {
	if expr == nil || len(expr.Rules) == 0 {
		return true
	}
	for _, rule := range expr.Rules {
		atom, ok := rule.(*filter.AtomRule)
		if ok && atom.Field == "id" && !matchAtomString(m.ID, atom) {
			return false
		}
	}
	return true
}

func matchAtomString(actual string, atom *filter.AtomRule) bool {
	switch atom.Op {
	case filter.Equal.Factory():
		return fmt.Sprint(atom.Value) == actual
	case filter.In.Factory():
		if vals, ok := atom.Value.([]any); ok {
			for _, v := range vals {
				if fmt.Sprint(v) == actual {
					return true
				}
			}
			return false
		}
	}
	return true
}

func extractEqualStringRule(expr *filter.Expression, field string) string {
	if expr == nil {
		return ""
	}
	for _, rule := range expr.Rules {
		atom, ok := rule.(*filter.AtomRule)
		if ok && atom.Field == field && atom.Op == filter.Equal.Factory() {
			return fmt.Sprint(atom.Value)
		}
	}
	return ""
}

func paginateSlice[T any](items []T, page *core.BasePage) []T {
	if page == nil || page.Limit == 0 {
		return items
	}
	start := int(page.Start)
	if start >= len(items) {
		return []T{}
	}
	end := start + int(page.Limit)
	if end > len(items) {
		end = len(items)
	}
	return items[start:end]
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
	case *iacapi.IacRunBatchCreateReq:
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
