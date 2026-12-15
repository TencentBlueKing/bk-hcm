/*
 *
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

package loadbalancer

import (
	"encoding/json"
	"fmt"

	actionlb "hcm/cmd/task-server/logics/action/load-balancer"
	cloudserver "hcm/pkg/api/cloud-server"
	cslb "hcm/pkg/api/cloud-server/load-balancer"
	"hcm/pkg/api/cloud-server/task"
	"hcm/pkg/api/core"
	corelb "hcm/pkg/api/core/cloud/load-balancer"
	dataproto "hcm/pkg/api/data-service/cloud"
	hcproto "hcm/pkg/api/hc-service/load-balancer"
	ts "hcm/pkg/api/task-server"
	"hcm/pkg/async/action"
	"hcm/pkg/criteria/constant"
	"hcm/pkg/criteria/enumor"
	"hcm/pkg/criteria/errf"
	"hcm/pkg/dal/dao/tools"
	tableasync "hcm/pkg/dal/table/async"
	"hcm/pkg/iam/meta"
	"hcm/pkg/kit"
	"hcm/pkg/logs"
	"hcm/pkg/rest"
	cvt "hcm/pkg/tools/converter"
	"hcm/pkg/tools/counter"
	"hcm/pkg/tools/hooks/handler"
	"hcm/pkg/tools/maps"
	"hcm/pkg/tools/slice"
)

// BatchModifyBizTargetsPort batch modify biz targets port.
func (svc *lbSvc) BatchModifyBizTargetsPort(cts *rest.Contexts) (any, error) {
	return svc.batchModifyTargetPort(cts, handler.BizOperateAuth)
}

func (svc *lbSvc) batchModifyTargetPort(cts *rest.Contexts,
	authHandler handler.ValidWithAuthHandler) (any, error) {

	tgID := cts.PathParameter("target_group_id").String()
	if len(tgID) == 0 {
		return nil, errf.New(errf.InvalidParameter, "target_group_id is required")
	}

	bkBizID, err := cts.PathParameter("bk_biz_id").Int64()
	if err != nil {
		return nil, err
	}

	req := new(cloudserver.ResourceCreateReq)
	if err := cts.DecodeInto(req); err != nil {
		logs.Errorf("batch modify target port request decode failed, err: %v, rid: %s", err, cts.Kit.Rid)
		return nil, errf.NewFromErr(errf.DecodeRequestFailed, err)
	}

	baseInfo, err := svc.client.DataService().Global.Cloud.GetResBasicInfo(
		cts.Kit, enumor.TargetGroupCloudResType, tgID)
	if err != nil {
		logs.Errorf("get target group resource info failed, id: %s, err: %s, rid: %s", tgID, err, cts.Kit.Rid)
		return nil, err
	}

	// authorized instances
	err = authHandler(cts, &handler.ValidWithAuthOption{Authorizer: svc.authorizer, ResType: meta.TargetGroup,
		Action: meta.Update, BasicInfo: baseInfo})
	if err != nil {
		logs.Errorf("batch modify target port auth failed, err: %v, rid: %s", err, cts.Kit.Rid)
		return nil, err
	}

	switch baseInfo.Vendor {
	case enumor.TCloud:
		return svc.buildModifyTCloudTargetPort(cts.Kit, req.Data, tgID, baseInfo.AccountID, baseInfo.Vendor, bkBizID)
	default:
		return nil, fmt.Errorf("vendor: %s not support", baseInfo.Vendor)
	}
}

func (svc *lbSvc) buildModifyTCloudTargetPort(kt *kit.Kit, body json.RawMessage, tgID, accountID string,
	vendor enumor.Vendor, bkBizID int64) (interface{}, error) {

	req := new(cslb.TCloudBatchModifyTargetPortReq)
	if err := json.Unmarshal(body, req); err != nil {
		return nil, errf.NewFromErr(errf.DecodeRequestFailed, err)
	}

	if err := req.Validate(); err != nil {
		return nil, errf.NewFromErr(errf.InvalidParameter, err)
	}

	targets, err := svc.validateModifyTargetPort(kt, tgID, req)
	if err != nil {
		return nil, err
	}

	// 根据目标组ID，获取目标组绑定的监听器、规则列表
	ruleRelReq := &core.ListReq{
		Filter: tools.EqualExpression("target_group_id", tgID),
		Page:   core.NewDefaultBasePage(),
	}
	ruleRelList, err := svc.client.DataService().Global.LoadBalancer.ListTargetGroupListenerRel(kt, ruleRelReq)
	if err != nil {
		logs.Errorf("list tcloud listener url rule failed, tgID: %s, err: %v, rid: %s", tgID, err, kt.Rid)
		return nil, err
	}

	// 该目标组尚未绑定监听器及规则，不需要云端操作
	if len(ruleRelList.Details) == 0 {
		if err = svc.batchUpdateTargetPortDb(kt, targets, req.NewPort); err != nil {
			return nil, err
		}
		return &core.FlowStateResult{State: enumor.FlowSuccess}, nil
	}

	return svc.buildModifyTCloudTargetTasksPort(kt, req, ruleRelList.Details[0].LbID, tgID, accountID, bkBizID, vendor)
}

func (svc *lbSvc) validateModifyTargetPort(kt *kit.Kit, tgID string, req *cslb.TCloudBatchModifyTargetPortReq) (
	[]corelb.BaseTarget, error) {

	uniqueIDs := slice.Unique(req.TargetIDs)
	targets, err := svc.listTargetsByIDs(kt, uniqueIDs)
	if err != nil {
		return nil, err
	}
	if len(targets) != len(uniqueIDs) {
		return nil, errf.Newf(errf.RecordNotFound, "target_ids: %v some records not found", uniqueIDs)
	}

	modifyingIDSet := make(map[string]struct{}, len(targets))
	seenIP := make(map[string]struct{}, len(targets))
	for _, t := range targets {
		if t.TargetGroupID != tgID {
			return nil, errf.Newf(errf.InvalidParameter,
				"target_id: %s does not belong to target_group_id: %s", t.ID, tgID)
		}
		if _, dup := seenIP[t.IP]; dup {
			conflict := formatTargetConflict(t.IP, t.CloudInstID, req.NewPort)
			return nil, errf.Newf(errf.RecordDuplicated,
				"targetGroupID: %s, duplicate modify same host to port: %s", tgID, conflict)
		}
		modifyingIDSet[t.ID] = struct{}{}
		seenIP[t.IP] = struct{}{}
	}

	if err := svc.checkModifyPortExistingDup(kt, tgID, maps.Keys(seenIP), req.NewPort, modifyingIDSet); err != nil {
		return nil, err
	}
	return targets, nil
}

func (svc *lbSvc) checkModifyPortExistingDup(kt *kit.Kit, tgID string, ips []string, newPort int64,
	modifyingIDSet map[string]struct{}) error {

	for _, ipBatch := range slice.Split(ips, constant.BatchOperationMaxLimit) {
		expr := tools.ExpressionAnd(
			tools.RuleEqual("target_group_id", tgID),
			tools.RuleIn("ip", ipBatch),
			tools.RuleEqual("port", newPort),
		)
		existingTargets, err := svc.listAllTargetsByFilter(kt, expr)
		if err != nil {
			return err
		}
		for _, exist := range existingTargets {
			if _, isSelf := modifyingIDSet[exist.ID]; isSelf {
				continue
			}
			conflict := formatTargetConflict(exist.IP, exist.CloudInstID, newPort)
			return errf.Newf(errf.RecordDuplicated,
				"targetGroupID: %s, target already exists at port: %s", tgID, conflict)
		}
	}
	return nil
}

func (svc *lbSvc) batchUpdateTargetPortDb(kt *kit.Kit, targets []corelb.BaseTarget, newPort int64) error {
	updateTargets := make([]*dataproto.TargetUpdate, 0, len(targets))
	for _, item := range targets {
		updateTargets = append(updateTargets, &dataproto.TargetUpdate{
			ID:   item.ID,
			Port: newPort,
		})
	}

	// 分批更新，每批最多500个，避免超过API限制
	for _, targetBatch := range slice.Split(updateTargets, int(core.DefaultMaxPageLimit)) {
		batchReq := &dataproto.TargetBatchUpdateReq{
			Targets: targetBatch,
		}
		if err := svc.client.DataService().Global.LoadBalancer.BatchUpdateTarget(kt, batchReq); err != nil {
			logs.Errorf("fail to batch update targets port, err: %v, rid: %s", err, kt.Rid)
			return err
		}
	}
	return nil
}

func (svc *lbSvc) buildModifyTCloudTargetTasksPort(kt *kit.Kit, req *cslb.TCloudBatchModifyTargetPortReq, lbID, tgID,
	accountID string, bkBizID int64, vendor enumor.Vendor) (interface{}, error) {

	// 预检测
	_, err := svc.checkResFlowRel(kt, lbID, enumor.LoadBalancerCloudResType)
	if err != nil {
		return nil, err
	}

	taskManagementID, err := svc.createTaskManagement(kt, bkBizID, vendor, accountID,
		enumor.TaskManagementSourceAPI, enumor.TaskTargetGroupModifyPort)
	if err != nil {
		logs.Errorf("create task management failed, err: %v, rid: %s", err, kt.Rid)
		return "", err
	}
	// 创建Flow跟Task的初始化数据
	flowID, err := svc.initFlowTargetPort(kt, req, vendor, lbID, tgID, accountID, bkBizID, taskManagementID)
	if err != nil {
		return nil, err
	}

	// 锁定资源跟Flow的状态
	err = svc.lockResFlowStatus(kt, lbID, enumor.LoadBalancerCloudResType, flowID, enumor.ModifyPortTaskType)
	if err != nil {
		return nil, err
	}

	return task.CreateTaskManagementResp{TaskManagementID: taskManagementID}, nil
}

func (svc *lbSvc) initFlowTargetPort(kt *kit.Kit, req *cslb.TCloudBatchModifyTargetPortReq, vendor enumor.Vendor,
	lbID, tgID, accountID string, bkBizID int64, taskManagementID string) (string, error) {

	var taskDetails []*taskManagementDetail
	var err error
	defer func() {
		if err == nil {
			return
		}
		// update task management state to failed
		if err := svc.updateTaskManagementState(kt, taskManagementID, enumor.TaskManagementFailed); err != nil {
			logs.Errorf("update task management state to failed failed, err: %v, taskManagementID: %s, rid: %s",
				err, taskManagementID, kt.Rid)
		}
		// update task details state to failed
		taskDetailIDs := slice.Map(taskDetails, func(item *taskManagementDetail) string {
			return item.taskDetailID
		})
		if err := svc.updateTaskDetailState(kt, enumor.TaskDetailFailed, taskDetailIDs, err.Error()); err != nil {
			logs.Errorf("update task details state to failed failed, err: %v, taskDetails: %+v, rid: %s",
				err, taskDetails, kt.Rid)
		}
	}()

	tasks, taskDetails, err := svc.buildModifyPortFlowTasks(kt, req, lbID, tgID, accountID, taskManagementID,
		bkBizID, vendor)
	if err != nil {
		logs.Errorf("build modify port flow tasks failed, err: %v, lbID: %s, tgID: %s, accountID: %s, "+
			"taskManagementID: %s, bkBizID: %d, req: %+v, rid: %s", err, lbID, tgID, accountID, taskManagementID,
			bkBizID, req, kt.Rid)
		return "", err
	}

	shareData := tableasync.NewShareData(map[string]string{
		"lb_id": lbID,
	})
	flowID, err := svc.buildFlow(kt, enumor.FlowTargetGroupModifyPort, shareData, tasks)
	if err != nil {
		return "", err
	}
	for _, detail := range taskDetails {
		detail.flowID = flowID
	}
	if err = svc.updateTaskDetails(kt, taskDetails); err != nil {
		logs.Errorf("update task details failed, err: %v, flowID: %s, rid: %s", err, flowID, kt.Rid)
		return "", err
	}
	if err = svc.updateTaskManagement(kt, taskManagementID, flowID); err != nil {
		logs.Errorf("update task management failed, err: %v, taskManagementID: %s, rid: %s",
			err, taskManagementID, kt.Rid)
		return "", err
	}

	if err = svc.buildSubFlow(kt, flowID, lbID, []string{tgID}, enumor.TargetGroupCloudResType,
		enumor.ModifyPortTaskType); err != nil {
		return "", err
	}
	return flowID, nil
}

func (svc *lbSvc) buildModifyPortFlowTasks(kt *kit.Kit, req *cslb.TCloudBatchModifyTargetPortReq, lbID, tgID,
	accountID, taskManagementID string, bkBizID int64, vendor enumor.Vendor) ([]ts.CustomFlowTask,
	[]*taskManagementDetail, error) {

	tasks := make([]ts.CustomFlowTask, 0)
	elems := slice.Split(req.TargetIDs, constant.BatchModifyTargetPortCloudMaxLimit)
	getActionID := counter.NewNumStringCounter(1, 10)
	var lastActionID action.ActIDType
	taskDetails := make([]*taskManagementDetail, 0)
	for _, parts := range elems {
		targets, err := svc.listTargetsByIDs(kt, parts)
		if err != nil {
			return nil, nil, err
		}
		rsPortParams, err := svc.convTCloudOperateTargetReq(targets, lbID, tgID, accountID, cvt.ValToPtr(req.NewPort),
			nil)
		if err != nil {
			return nil, nil, err
		}
		details, err := svc.createTargetGroupModifyPortTaskDetails(kt, taskManagementID, bkBizID, rsPortParams)
		if err != nil {
			return nil, nil, err
		}
		actionID := action.ActIDType(getActionID())
		tmpTask := ts.CustomFlowTask{
			ActionID:   actionID,
			ActionName: enumor.ActionTargetGroupModifyPort,
			Params: &actionlb.OperateRsOption{
				Vendor:                      vendor,
				TCloudBatchOperateTargetReq: *rsPortParams,
				ManagementDetailIDs: slice.Map(details, func(item *taskManagementDetail) string {
					return item.taskDetailID
				}),
			},
			Retry: &tableasync.Retry{
				Enable: true,
				Policy: &tableasync.RetryPolicy{
					Count:        3,
					SleepRangeMS: [2]uint{100, 200},
				},
			},
		}
		if len(lastActionID) > 0 {
			tmpTask.DependOn = []action.ActIDType{lastActionID}
		}
		tasks = append(tasks, tmpTask)
		lastActionID = actionID
		for _, detail := range details {
			detail.actionID = string(actionID)
		}
		taskDetails = append(taskDetails, details...)
	}

	return tasks, taskDetails, nil
}

func (svc *lbSvc) createTargetGroupModifyPortTaskDetails(kt *kit.Kit, taskManagementID string, bkBizID int64,
	addRsParams *hcproto.TCloudBatchOperateTargetReq) ([]*taskManagementDetail, error) {

	details := make([]*taskManagementDetail, 0)
	for _, one := range addRsParams.RsList {
		details = append(details, &taskManagementDetail{
			param: one,
		})
	}
	details, err := svc.createTaskDetails(kt, taskManagementID, bkBizID,
		enumor.TaskTargetGroupModifyPort, details)
	if err != nil {
		logs.Errorf("create task details failed, err: %v, taskManagementID: %s, bkBizID: %d, rid: %s", err,
			taskManagementID, bkBizID, kt.Rid)
		return nil, err
	}
	return details, nil
}
