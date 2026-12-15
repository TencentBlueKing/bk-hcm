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
	corecvm "hcm/pkg/api/core/cloud/cvm"
	corelb "hcm/pkg/api/core/cloud/load-balancer"
	dataproto "hcm/pkg/api/data-service/cloud"
	hcproto "hcm/pkg/api/hc-service/load-balancer"
	ts "hcm/pkg/api/task-server"
	"hcm/pkg/async/action"
	"hcm/pkg/async/backend"
	"hcm/pkg/async/producer"
	"hcm/pkg/criteria/constant"
	"hcm/pkg/criteria/enumor"
	"hcm/pkg/criteria/errf"
	"hcm/pkg/dal/dao/tools"
	"hcm/pkg/dal/dao/types"
	tableasync "hcm/pkg/dal/table/async"
	"hcm/pkg/iam/meta"
	"hcm/pkg/kit"
	"hcm/pkg/logs"
	"hcm/pkg/rest"
	"hcm/pkg/tools/classifier"
	"hcm/pkg/tools/converter"
	"hcm/pkg/tools/counter"
	"hcm/pkg/tools/hooks/handler"
	"hcm/pkg/tools/maps"
	"hcm/pkg/tools/slice"
)

// BatchAddBizTargets create add biz targets.
func (svc *lbSvc) BatchAddBizTargets(cts *rest.Contexts) (any, error) {
	return svc.batchAddBizTarget(cts, handler.BizOperateAuth)
}

func (svc *lbSvc) batchAddBizTarget(cts *rest.Contexts, authHandler handler.ValidWithAuthHandler) (any, error) {
	req := new(cloudserver.ResourceCreateReq)
	if err := cts.DecodeInto(req); err != nil {
		logs.Errorf("batch add target request decode failed, err: %v, rid: %s", err, cts.Kit.Rid)
		return nil, errf.NewFromErr(errf.DecodeRequestFailed, err)
	}
	bizID, err := cts.PathParameter("bk_biz_id").Int64()
	if err != nil {
		return nil, err
	}

	// authorized instances
	basicInfo := &types.CloudResourceBasicInfo{
		AccountID: req.AccountID,
	}
	err = authHandler(cts, &handler.ValidWithAuthOption{Authorizer: svc.authorizer, ResType: meta.TargetGroup,
		Action: meta.Update, BasicInfo: basicInfo})
	if err != nil {
		logs.Errorf("batch add target auth failed, err: %v, rid: %s", err, cts.Kit.Rid)
		return nil, err
	}

	accountInfo, err := svc.client.DataService().Global.Cloud.GetResBasicInfo(
		cts.Kit, enumor.AccountCloudResType, req.AccountID)
	if err != nil {
		logs.Errorf("get account basic info failed, err: %v, rid: %s", err, cts.Kit.Rid)
		return nil, err
	}

	switch accountInfo.Vendor {
	case enumor.TCloud:
		return svc.buildAddTCloudTarget(cts.Kit, bizID, req.Data, accountInfo)
	default:
		return nil, fmt.Errorf("vendor: %s not support", accountInfo.Vendor)
	}
}

func (svc *lbSvc) buildAddTCloudTarget(kt *kit.Kit, bkBizID int64, body json.RawMessage,
	accountInfo *types.CloudResourceBasicInfo) (interface{}, error) {

	req := new(cslb.TCloudTargetBatchCreateReq)
	if err := json.Unmarshal(body, req); err != nil {
		return nil, errf.NewFromErr(errf.DecodeRequestFailed, err)
	}

	if err := req.Validate(); err != nil {
		return nil, errf.NewFromErr(errf.InvalidParameter, err)
	}

	if err := svc.fillMissingCvmTargetIPs(kt, req, accountInfo.AccountID); err != nil {
		return nil, err
	}

	// 检查传入的Target是否已存在
	if err := svc.checkTargetExists(kt, req, accountInfo.AccountID); err != nil {
		return nil, err
	}

	targetIDs := make([]string, 0)
	lbIDs := make([]string, 0)
	targetGroupRsListMap := make(map[string][]*dataproto.TargetBaseReq, 0)

	groupIds := slice.Map(req.TargetGroups, func(tg *cslb.TCloudBatchAddTargetReq) string { return tg.TargetGroupID })

	// 根据目标组ID，获取目标组绑定的监听器、规则列表
	ruleRelReq := &core.ListReq{
		Filter: tools.ContainersExpression("target_group_id", groupIds),
		Page:   core.NewDefaultBasePage(),
	}
	ruleRelList, err := svc.client.DataService().Global.LoadBalancer.ListTargetGroupListenerRel(kt, ruleRelReq)
	if err != nil {
		logs.Errorf("list tcloud listener url rule failed, tgIds: %+v, err: %v, rid: %s", groupIds, err, kt.Rid)
		return nil, err
	}
	// 按目标组id分类
	targetGroupRuleRelMap := classifier.ClassifySlice(ruleRelList.Details,
		func(r corelb.BaseTargetListenerRuleRel) string { return r.TargetGroupID })

	for _, group := range req.TargetGroups {
		// 该目标组尚未绑定监听器及规则，不需要云端操作
		tgId := group.TargetGroupID
		relList := targetGroupRuleRelMap[tgId]
		if len(relList) == 0 {
			rsIDs, err := svc.batchCreateTargetDb(kt, group.Targets, tgId, accountInfo.AccountID)
			if err != nil {
				logs.Errorf("fail to insert target, err: %v, rid: %s", err, kt.Rid)
				return nil, err
			}
			targetIDs = append(targetIDs, rsIDs.IDs...)
		} else {
			for _, rel := range relList {
				lbIDs = append(lbIDs, rel.LbID)
			}
			targetGroupRsListMap[tgId] = append(targetGroupRsListMap[tgId], group.Targets...)
		}

	}
	// 都是未绑定监听器的目标组，不需要云端操作
	if len(targetGroupRsListMap) == 0 {
		return &corelb.TargetOperateResult{TargetIDs: targetIDs}, nil
	}

	// 目标组需要属于同一个负载均衡
	if len(slice.Unique(lbIDs)) > 1 {
		return nil, errf.New(errf.InvalidParameter, "target group need belong to the same load balancer")
	}

	return svc.buildAddTCloudTargetTasks(kt, bkBizID, accountInfo, lbIDs[0], targetGroupRsListMap)
}

// fillMissingCvmTargetIPs fills missing IP for CVM targets using the first private IPv4
// from local CVM records.
func (svc *lbSvc) fillMissingCvmTargetIPs(kt *kit.Kit, req *cslb.TCloudTargetBatchCreateReq, accountID string) error {
	missingTargets := make([]*dataproto.TargetBaseReq, 0)
	cloudIDs := make([]string, 0)
	for _, tgItem := range req.TargetGroups {
		for _, item := range tgItem.Targets {
			if len(item.IP) > 0 {
				continue
			}
			if item.InstType != enumor.CvmInstType {
				return errf.New(errf.InvalidParameter, "ip is required")
			}
			if len(item.CloudInstID) == 0 {
				return errf.New(errf.InvalidParameter, "cloud_inst_id or ip is required for CVM target")
			}
			missingTargets = append(missingTargets, item)
			cloudIDs = append(cloudIDs, item.CloudInstID)
		}
	}
	if len(missingTargets) == 0 {
		return nil
	}

	cvmIPMap, err := svc.listCvmPrimaryIPMap(kt, accountID, slice.Unique(cloudIDs))
	if err != nil {
		return err
	}
	for _, item := range missingTargets {
		ip, ok := cvmIPMap[item.CloudInstID]
		if !ok {
			return errf.Newf(errf.InvalidParameter,
				"cvm(%s) not found or has no private ipv4 address", item.CloudInstID)
		}
		item.IP = ip
	}
	return nil
}

func (svc *lbSvc) listCvmPrimaryIPMap(kt *kit.Kit, accountID string, cloudIDs []string) (map[string]string, error) {
	ipMap := make(map[string]string, len(cloudIDs))
	for _, batch := range slice.Split(cloudIDs, constant.BatchOperationMaxLimit) {
		cvmReq := &core.ListReq{
			Filter: tools.ExpressionAnd(
				tools.RuleEqual("account_id", accountID),
				tools.RuleIn("cloud_id", batch),
			),
			Fields: []string{"cloud_id", "private_ipv4_addresses"},
			Page:   core.NewDefaultBasePage(),
		}
		cvmList, err := svc.client.DataService().Global.Cvm.ListCvm(kt, cvmReq)
		if err != nil {
			logs.Errorf("list cvm failed, err: %v, accountID: %s, cloudIDs: %v, rid: %s",
				err, accountID, batch, kt.Rid)
			return nil, err
		}
		for _, cvm := range cvmList.Details {
			if len(cvm.PrivateIPv4Addresses) == 0 {
				continue
			}
			ipMap[cvm.CloudID] = cvm.PrivateIPv4Addresses[0]
		}
	}
	return ipMap, nil
}

func (svc *lbSvc) checkTargetExists(kt *kit.Kit, req *cslb.TCloudTargetBatchCreateReq, accountID string) error {
	for _, tgItem := range req.TargetGroups {
		reqKeySet := make(map[targetIPPortKey]struct{}, len(tgItem.Targets))
		ipSet := make(map[string]struct{}, len(tgItem.Targets))
		for _, item := range tgItem.Targets {
			if len(item.IP) == 0 {
				return errf.New(errf.InvalidParameter, "ip is required")
			}
			key := targetIPPortKey{ip: item.IP, port: item.Port}
			if _, exists := reqKeySet[key]; exists {
				conflict := formatTargetConflict(item.IP, item.CloudInstID, item.Port)
				return errf.Newf(errf.RecordDuplicated,
					"targetGroupID: %s, duplicate target in request: %s", tgItem.TargetGroupID, conflict)
			}
			reqKeySet[key] = struct{}{}
			ipSet[item.IP] = struct{}{}
		}
		if err := svc.checkExistingTargetsDup(kt, accountID, tgItem.TargetGroupID,
			maps.Keys(ipSet), reqKeySet); err != nil {
			return err
		}
	}
	return nil
}

func (svc *lbSvc) checkExistingTargetsDup(kt *kit.Kit, accountID, tgID string, uniqueIPs []string,
	reqKeySet map[targetIPPortKey]struct{}) error {

	for _, ipBatch := range slice.Split(uniqueIPs, constant.BatchOperationMaxLimit) {
		expr := tools.ExpressionAnd(
			tools.RuleEqual("account_id", accountID),
			tools.RuleEqual("target_group_id", tgID),
			tools.RuleIn("ip", ipBatch),
		)
		existingTargets, err := svc.listAllTargetsByFilter(kt, expr)
		if err != nil {
			return err
		}
		conflicts := make([]string, 0)
		for _, exist := range existingTargets {
			key := targetIPPortKey{ip: exist.IP, port: exist.Port}
			if _, dup := reqKeySet[key]; !dup {
				continue
			}
			conflicts = append(conflicts, formatTargetConflict(exist.IP, exist.CloudInstID, exist.Port))
		}
		if len(conflicts) > 0 {
			return errf.Newf(errf.RecordDuplicated, "targetGroupID: %s, duplicate targets: %v already exist",
				tgID, conflicts)
		}
	}
	return nil
}

func (svc *lbSvc) batchCreateTargetDb(kt *kit.Kit, targets []*dataproto.TargetBaseReq, tgID, accountID string) (
	*core.BatchCreateResult, error) {

	addRsParams, err := svc.convTCloudAddTargetReq(kt, targets, "", tgID, accountID)
	if err != nil {
		return nil, err
	}

	rsReq := &dataproto.TargetBatchCreateReq{}
	for _, item := range addRsParams.RsList {
		rsReq.Targets = append(rsReq.Targets, &dataproto.TargetBaseReq{
			AccountID:         accountID,
			TargetGroupID:     item.TargetGroupID,
			InstType:          item.InstType,
			CloudInstID:       item.CloudInstID,
			IP:                item.IP,
			Port:              item.Port,
			Weight:            item.Weight,
			TargetGroupRegion: item.TargetGroupRegion,
		})
	}
	return svc.client.DataService().Global.LoadBalancer.BatchCreateTCloudTarget(kt, rsReq)
}

func (svc *lbSvc) buildAddTCloudTargetTasks(kt *kit.Kit, bkBizID int64, accountInfo *types.CloudResourceBasicInfo,
	lbID string, tgMap map[string][]*dataproto.TargetBaseReq) (interface{}, error) {

	// 预检测
	_, err := svc.checkResFlowRel(kt, lbID, enumor.LoadBalancerCloudResType)
	if err != nil {
		logs.Errorf("check resource flow relation failed, err: %v, lbID: %s, rid: %s", err, lbID, kt.Rid)
		return nil, err
	}

	taskManagementID, err := svc.createTaskManagement(kt, bkBizID, accountInfo.Vendor, accountInfo.AccountID,
		enumor.TaskManagementSourceAPI, enumor.TaskTargetGroupAddRS)
	if err != nil {
		logs.Errorf("create task management failed, err: %v, rid: %s", err, kt.Rid)
		return "", err
	}

	// 创建Flow跟Task的初始化数据
	flowID, err := svc.initFlowAddTargetByLbID(kt, accountInfo, lbID, taskManagementID, bkBizID, tgMap)
	if err != nil {
		logs.Errorf("init flow batch add target failed, err: %v, rid: %s", err, kt.Rid)
		return nil, err
	}

	// 锁定资源跟Flow的状态
	err = svc.lockResFlowStatus(kt, lbID, enumor.LoadBalancerCloudResType, flowID, enumor.AddRSTaskType)
	if err != nil {
		logs.Errorf("lock resource flow status failed, err: %v, rid: %s", err, kt.Rid)
		return nil, err
	}

	return task.CreateTaskManagementResp{TaskManagementID: taskManagementID}, nil
}

func (svc *lbSvc) initFlowAddTargetByLbID(kt *kit.Kit, accountInfo *types.CloudResourceBasicInfo,
	lbID, taskManagementID string, bkBizID int64, tgMap map[string][]*dataproto.TargetBaseReq) (string, error) {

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

	tasks, taskDetails, err := svc.buildAddTargetTasks(kt, accountInfo, lbID, taskManagementID, bkBizID, tgMap)
	if err != nil {
		logs.Errorf("build add target tasks failed, err: %v, accountID: %s, lbID: %s, bkBizID: %d, rid: %s", err,
			accountInfo.AccountID, lbID, bkBizID, kt.Rid)
		return "", err
	}

	shareData := tableasync.NewShareData(map[string]string{
		"lb_id": lbID,
	})
	flowID, err := svc.buildFlow(kt, enumor.FlowTargetGroupAddRS, shareData, tasks)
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

	if err = svc.buildSubFlow(kt, flowID, lbID, converter.MapKeyToSlice(tgMap), enumor.TargetGroupCloudResType,
		enumor.AddRSTaskType); err != nil {
		return "", err
	}
	return flowID, nil
}

func (svc *lbSvc) buildAddTargetTasks(kt *kit.Kit, accountInfo *types.CloudResourceBasicInfo, lbID,
	taskManagementID string, bkBizID int64, tgMap map[string][]*dataproto.TargetBaseReq) ([]ts.CustomFlowTask,
	[]*taskManagementDetail, error) {

	tasks := make([]ts.CustomFlowTask, 0)
	getActionID := counter.NewNumStringCounter(1, 10)
	var lastActionID action.ActIDType
	taskDetails := make([]*taskManagementDetail, 0)
	for tgID, rsList := range tgMap {
		for _, parts := range slice.Split(rsList, constant.BatchAddRSCloudMaxLimit) {
			addRsParams, err := svc.convTCloudAddTargetReq(kt, parts, lbID, tgID, accountInfo.AccountID)
			if err != nil {
				logs.Errorf("add target build tcloud request failed, err: %v, tgID: %s, parts: %+v, rid: %s",
					err, tgID, parts, kt.Rid)
				return nil, nil, err
			}

			details, err := svc.createTargetGroupAddRsTaskDetails(kt, taskManagementID, bkBizID, addRsParams)
			if err != nil {
				return nil, nil, err
			}

			actionID := action.ActIDType(getActionID())
			tmpTask := ts.CustomFlowTask{
				ActionID:   actionID,
				ActionName: enumor.ActionTargetGroupAddRS,
				Params: &actionlb.OperateRsOption{
					Vendor: accountInfo.Vendor,
					ManagementDetailIDs: slice.Map(details, func(item *taskManagementDetail) string {
						return item.taskDetailID
					}),
					TCloudBatchOperateTargetReq: *addRsParams,
				},
				Retry: tableasync.NewRetryWithPolicy(3, 100, 200),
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
	}

	return tasks, taskDetails, nil
}

func (svc *lbSvc) createTargetGroupAddRsTaskDetails(kt *kit.Kit, taskManagementID string, bkBizID int64,
	addRsParams *hcproto.TCloudBatchOperateTargetReq) ([]*taskManagementDetail, error) {

	details := make([]*taskManagementDetail, 0)
	for _, one := range addRsParams.RsList {
		details = append(details, &taskManagementDetail{
			param: one,
		})
	}
	details, err := svc.createTaskDetails(kt, taskManagementID, bkBizID,
		enumor.TaskTargetGroupAddRS, details)
	if err != nil {
		logs.Errorf("create task details failed, err: %v, taskManagementID: %s, bkBizID: %d, rid: %s", err,
			taskManagementID, bkBizID, kt.Rid)
		return nil, err
	}
	return details, nil
}

// convTCloudAddTargetReq conv tcloud add target req.
func (svc *lbSvc) convTCloudAddTargetReq(kt *kit.Kit, targets []*dataproto.TargetBaseReq, lbID, targetGroupID,
	accountID string) (*hcproto.TCloudBatchOperateTargetReq, error) {

	instMap, err := svc.getInstWithTargetMap(kt, targets)
	if err != nil {
		return nil, err
	}

	tgReq := &core.ListReq{
		Filter: tools.EqualExpression("id", targetGroupID),
		Fields: []string{"region"},
		Page:   core.NewDefaultBasePage(),
	}
	tgResult, err := svc.client.DataService().Global.LoadBalancer.ListTargetGroup(kt, tgReq)
	if err != nil {
		logs.Errorf("fail to get target group, err: %v, target group id: %s, rid: %s", err, targetGroupID, kt.Rid)
		return nil, err
	}
	if len(tgResult.Details) != 1 {
		logs.Errorf("can not find target group, target group id: %s, rid: %s", targetGroupID, kt.Rid)
		return nil, fmt.Errorf("can not find target group, target group id: %s", targetGroupID)
	}

	rsReq := &hcproto.TCloudBatchOperateTargetReq{TargetGroupID: targetGroupID, LbID: lbID}
	for _, item := range targets {
		item.TargetGroupID = targetGroupID
		item.AccountID = accountID
		item.InstName = instMap[item.CloudInstID].Name
		item.PrivateIPAddress = instMap[item.CloudInstID].PrivateIPv4Addresses
		item.PublicIPAddress = instMap[item.CloudInstID].PublicIPv4Addresses
		item.CloudVpcIDs = instMap[item.CloudInstID].CloudVpcIDs
		item.Zone = instMap[item.CloudInstID].Zone
		item.TargetGroupRegion = tgResult.Details[0].Region
		rsReq.RsList = append(rsReq.RsList, item)
	}
	return rsReq, nil
}

func (svc *lbSvc) getInstWithTargetMap(kt *kit.Kit, targets []*dataproto.TargetBaseReq) (
	map[string]corecvm.BaseCvm, error) {

	cloudCvmIDs := make([]string, 0)
	for _, item := range targets {
		if item.InstType == enumor.CvmInstType {
			cloudCvmIDs = append(cloudCvmIDs, item.CloudInstID)
		}
	}

	// 查询Cvm信息
	cvmMap := make(map[string]corecvm.BaseCvm)
	if len(cloudCvmIDs) > 0 {
		cvmReq := &core.ListReq{
			Filter: tools.ContainersExpression("cloud_id", cloudCvmIDs),
			Page:   core.NewDefaultBasePage(),
		}
		cvmList, err := svc.client.DataService().Global.Cvm.ListCvm(kt, cvmReq)
		if err != nil {
			logs.Errorf("failed to list cvm by cloudIDs, cloudIDs: %v, err: %v, rid: %s", cloudCvmIDs, err, kt.Rid)
			return nil, err
		}

		for _, item := range cvmList.Details {
			cvmMap[item.CloudID] = item
		}
	}

	return cvmMap, nil
}

func (svc *lbSvc) lockResFlowStatus(kt *kit.Kit, resID string, resType enumor.CloudResourceType, flowID string,
	taskType enumor.TaskType) error {

	// 锁定资源跟Flow的状态
	opt := &dataproto.ResFlowLockReq{
		ResID:    resID,
		ResType:  resType,
		FlowID:   flowID,
		Status:   enumor.ExecutingResFlowStatus,
		TaskType: taskType,
	}
	err := svc.client.DataService().Global.LoadBalancer.ResFlowLock(kt, opt)
	if err != nil {
		logs.Errorf("call dataservice to lock res and flow failed, err: %v, opt: %+v, rid: %s", err, opt, kt.Rid)
		return err
	}

	// 更新Flow状态为pending
	flowStateReq := &producer.UpdateCustomFlowStateOption{
		FlowInfos: []backend.UpdateFlowInfo{{
			ID:     flowID,
			Source: enumor.FlowInit,
			Target: enumor.FlowPending,
		}},
	}
	err = svc.client.TaskServer().UpdateCustomFlowState(kt, flowStateReq)
	if err != nil {
		logs.Errorf("call taskserver to update flow state failed, err: %v, flowID: %s, rid: %s", err, flowID, kt.Rid)
		return err
	}

	logs.Infof("lock res flow success, resID: %s, resType: %s, owner: %s, taskType: %s, rid: %s",
		resID, resType, flowID, taskType, kt.Rid)

	return nil
}

func (svc *lbSvc) checkResFlowRel(kt *kit.Kit, resID string, resType enumor.CloudResourceType) (
	*corelb.BaseResFlowLock, error) {

	// 预检测-当前资源是否有锁定中的数据
	lockReq := &core.ListReq{
		Filter: tools.ExpressionAnd(
			tools.RuleEqual("res_id", resID),
			tools.RuleEqual("res_type", resType),
		),
		Page: core.NewDefaultBasePage(),
	}
	lockRet, err := svc.client.DataService().Global.LoadBalancer.ListResFlowLock(kt, lockReq)
	if err != nil {
		logs.Errorf("list res flow lock failed, err: %v, resID: %s, resType: %s, rid: %s", err, resID, resType,
			kt.Rid)
		return nil, err
	}
	if len(lockRet.Details) > 0 {
		lock := lockRet.Details[0]
		// 锁仍被持有，owner 即持锁的flow，用于定位是哪个flow未释放锁
		logs.Errorf("res is locked by another flow, resID: %s, resType: %s, owner: %s, lockCreatedAt: %s, rid: %s",
			resID, resType, lock.Owner, converter.PtrToVal(lock.Revision).CreatedAt, kt.Rid)
		return &lock, errf.Newf(errf.LoadBalancerTaskExecuting, "resID: %s is processing", resID)
	}

	// 预检测-当前资源是否有未终态的状态
	flowRelReq := &core.ListReq{
		Filter: tools.ExpressionAnd(
			tools.RuleEqual("res_id", resID),
			tools.RuleEqual("res_type", resType),
			tools.RuleEqual("status", enumor.ExecutingResFlowStatus),
		),
		Page: core.NewDefaultBasePage(),
	}
	flowRelRet, err := svc.client.DataService().Global.LoadBalancer.ListResFlowRel(kt, flowRelReq)
	if err != nil {
		logs.Errorf("list res flow rel failed, err: %v, resID: %s, resType: %s, rid: %s", err, resID, resType, kt.Rid)
		return nil, err
	}
	if len(flowRelRet.Details) > 0 {
		// 锁已释放但关联记录未收尾，与上面的持锁分支根因不同，需要区分
		logs.Errorf("res flow rel is still executing while lock released, resID: %s, resType: %s, flowID: %s, "+
			"rid: %s", resID, resType, flowRelRet.Details[0].FlowID, kt.Rid)
		return &corelb.BaseResFlowLock{
				ResID:   resID,
				ResType: resType,
				Owner:   flowRelRet.Details[0].FlowID,
			},
			errf.Newf(errf.LoadBalancerTaskExecuting, "%s of resID: %s is processing", resType, resID)
	}

	// 资源未被持锁且无执行中的关联记录，说明上一个flow已完成解锁，记录该时刻用于对比解锁延迟
	logs.Infof("res flow check passed, no lock held, resID: %s, resType: %s, rid: %s", resID, resType, kt.Rid)

	return nil, nil
}
