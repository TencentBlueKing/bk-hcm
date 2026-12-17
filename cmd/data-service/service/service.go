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

// Package service ...
package service

import (
	"context"
	"fmt"
	"net"
	"net/http"
	"strconv"
	"time"

	mainaccount "hcm/cmd/data-service/service/account-set/main-account"
	rootaccount "hcm/cmd/data-service/service/account-set/root-account"
	"hcm/cmd/data-service/service/application"
	"hcm/cmd/data-service/service/audit"
	"hcm/cmd/data-service/service/auth"
	"hcm/cmd/data-service/service/bill/billadjustmentitem"
	"hcm/cmd/data-service/service/bill/billdailytask"
	"hcm/cmd/data-service/service/bill/billexchangerate"
	"hcm/cmd/data-service/service/bill/billitem"
	"hcm/cmd/data-service/service/bill/billmonthtask"
	"hcm/cmd/data-service/service/bill/billsummarydaily"
	"hcm/cmd/data-service/service/bill/billsummarymain"
	"hcm/cmd/data-service/service/bill/billsummaryroot"
	"hcm/cmd/data-service/service/bill/billsummaryversion"
	"hcm/cmd/data-service/service/bill/billsyncrecord"
	"hcm/cmd/data-service/service/bill/rawbill"
	"hcm/cmd/data-service/service/bill/rootaccountbillconfig"
	"hcm/cmd/data-service/service/capability"
	"hcm/cmd/data-service/service/cloud"
	cloudselection "hcm/cmd/data-service/service/cloud-selection"
	"hcm/cmd/data-service/service/cloud/account"
	accountbizrel "hcm/cmd/data-service/service/cloud/account-biz-rel"
	accountsecret "hcm/cmd/data-service/service/cloud/account-secret"
	argstpl "hcm/cmd/data-service/service/cloud/argument-template"
	"hcm/cmd/data-service/service/cloud/bill"
	"hcm/cmd/data-service/service/cloud/cert"
	"hcm/cmd/data-service/service/cloud/cvm"
	"hcm/cmd/data-service/service/cloud/disk"
	diskcvmrel "hcm/cmd/data-service/service/cloud/disk-cvm-rel"
	"hcm/cmd/data-service/service/cloud/eip"
	eipcvmrel "hcm/cmd/data-service/service/cloud/eip-cvm-rel"
	"hcm/cmd/data-service/service/cloud/image"
	loadbalancer "hcm/cmd/data-service/service/cloud/load-balancer"
	networkinterface "hcm/cmd/data-service/service/cloud/network-interface"
	networkcvmrel "hcm/cmd/data-service/service/cloud/network-interface-cvm-rel"
	permpolicylib "hcm/cmd/data-service/service/cloud/permission-policy-library"
	permissiontemplate "hcm/cmd/data-service/service/cloud/permission-template"
	"hcm/cmd/data-service/service/cloud/region"
	resusagebizrel "hcm/cmd/data-service/service/cloud/res-usage-biz-rel"
	resourcegroup "hcm/cmd/data-service/service/cloud/resource-group"
	routetable "hcm/cmd/data-service/service/cloud/route-table"
	securitygroup "hcm/cmd/data-service/service/cloud/security-group"
	sgcomrel "hcm/cmd/data-service/service/cloud/security-group-common-rel"
	sgcvmrel "hcm/cmd/data-service/service/cloud/security-group-cvm-rel"
	subaccount "hcm/cmd/data-service/service/cloud/sub-account"
	subaccountsecret "hcm/cmd/data-service/service/cloud/sub-account-secret"
	sync "hcm/cmd/data-service/service/cloud/sync"
	"hcm/cmd/data-service/service/cloud/zone"
	"hcm/cmd/data-service/service/cos"
	globalconfig "hcm/cmd/data-service/service/global-config"
	"hcm/cmd/data-service/service/iac"
	"hcm/cmd/data-service/service/plugin"
	recyclerecord "hcm/cmd/data-service/service/recycle-record"
	"hcm/cmd/data-service/service/task"
	"hcm/cmd/data-service/service/tenant"
	"hcm/cmd/data-service/service/user"
	"hcm/pkg/cc"
	"hcm/pkg/criteria/errf"
	"hcm/pkg/cryptography"
	"hcm/pkg/dal/dao"
	"hcm/pkg/dal/objectstore"
	"hcm/pkg/handler"
	"hcm/pkg/logs"
	"hcm/pkg/metrics"
	"hcm/pkg/rest"
	"hcm/pkg/runtime/shutdown"
	"hcm/pkg/serviced"
	"hcm/pkg/thirdparty/api-gateway/cmdb"
	"hcm/pkg/tools/ssl"

	"github.com/emicklei/go-restful/v3"
)

// Service do all the data service's work
type Service struct {
	serve       *http.Server
	dao         dao.Set
	cipher      cryptography.Crypto
	objectStore objectstore.Storage
	cmdbClient  cmdb.Client
}

// NewService create a service instance.
func NewService() (*Service, error) {
	dao, err := dao.NewDaoSet(cc.DataService().Database)
	if err != nil {
		return nil, err
	}

	// 加解密器
	cipher, err := newCipherFromConfig(cc.DataService().Crypto)
	if err != nil {
		return nil, err
	}

	cmdbCfg := cc.DataService().Cmdb
	cmdbCli, err := cmdb.NewClient(&cmdbCfg, metrics.Register())
	if err != nil {
		return nil, err
	}

	// create object store
	oStore, err := objectstore.GetObjectStore(cc.DataService().Objectstore)
	if err != nil {
		return nil, err
	}

	svr := &Service{
		dao:         dao,
		cipher:      cipher,
		objectStore: oStore,
		cmdbClient:  cmdbCli,
	}
	return svr, nil
}

// newCipherFromConfig 根据配置文件里的加密配置，选择配置的算法并生成对应的加解密器
func newCipherFromConfig(cryptoConfig cc.Crypto) (cryptography.Crypto, error) {
	// TODO: 目前只支持国际加密，还未支持中国国家商业加密，待后续支持再调整
	cfg := cryptoConfig.AesGcm
	return cryptography.NewAESGcm([]byte(cfg.Key), []byte(cfg.Nonce))
}

// ListenAndServeRest listen and serve the restful server
func (s *Service) ListenAndServeRest() error {
	root := http.NewServeMux()
	root.HandleFunc("/", s.apiSet().ServeHTTP)
	root.HandleFunc("/healthz", s.Healthz)
	root.HandleFunc("/alivez", s.Alivez)
	handler.SetCommonHandler(root)

	network := cc.DataService().Network
	server := &http.Server{
		Addr:    net.JoinHostPort(network.BindIP, strconv.FormatUint(uint64(network.Port), 10)),
		Handler: root,
	}

	if network.TLS.Enable() {
		tls := network.TLS
		tlsC, err := ssl.ClientTLSConfVerify(tls.InsecureSkipVerify, tls.CAFile, tls.CertFile, tls.KeyFile,
			tls.Password)
		if err != nil {
			return fmt.Errorf("init restful tls config failed, err: %v", err)
		}

		server.TLSConfig = tlsC
	}

	logs.Infof("listen restful server on %s with secure(%v) now.", server.Addr, network.TLS.Enable())

	go func() {
		notifier := shutdown.AddNotifier()
		select {
		case <-notifier.Signal:
			defer notifier.Done()

			logs.Infof("start shutdown restful server gracefully...")

			ctx, cancel := context.WithTimeout(context.TODO(), 20*time.Second)
			defer cancel()
			if err := server.Shutdown(ctx); err != nil {
				logs.Errorf("shutdown restful server failed, err: %v", err)
				return
			}

			logs.Infof("shutdown restful server success...")
		}
	}()

	go func() {
		if err := server.ListenAndServe(); err != nil && err != http.ErrServerClosed {
			logs.Errorf("serve restful server failed, err: %v", err)
			shutdown.SignalShutdownGracefully()
		}
	}()

	s.serve = server

	return nil
}

func (s *Service) apiSet() *restful.Container {
	ws := new(restful.WebService)
	ws.Path("/api/v1/data")
	ws.Produces(restful.MIME_JSON)

	cap := &capability.Capability{
		WebService:  ws,
		Dao:         s.dao,
		Cipher:      s.cipher,
		ObjectStore: s.objectStore,
		CmdbClient:  s.cmdbClient,
	}

	initAccountService(cap)
	initNetworkService(cap)
	initComputeService(cap)
	initCloudMetaService(cap)
	initBillService(cap)
	initPlatformService(cap)
	initPermissionService(cap)
	initIacService(cap)

	return restful.NewContainer().Add(cap.WebService)
}

// initAccountService 注册账号、账号密钥与主子账号接口。
func initAccountService(cap *capability.Capability) {
	account.InitService(cap)
	accountbizrel.InitService(cap)
	accountsecret.InitService(cap)
	subaccountsecret.InitService(cap)
	subaccount.InitService(cap)
	mainaccount.InitService(cap)
	rootaccount.InitService(cap)
}

// initNetworkService 注册网络、安全组及其关联资源接口。
func initNetworkService(cap *capability.Capability) {
	securitygroup.InitSecurityGroupService(cap)
	securitygroup.InitGcpFirewallRuleService(cap)
	cloud.InitVpcService(cap)
	cloud.InitSubnetService(cap)
	eip.InitEipService(cap)
	sgcvmrel.InitService(cap)
	routetable.InitRouteTableService(cap)
	eipcvmrel.InitService(cap)
	networkinterface.InitNetInterfaceService(cap)
	networkcvmrel.InitService(cap)
	argstpl.InitService(cap)
	sgcomrel.InitService(cap)
}

// initComputeService 注册主机、磁盘、镜像、证书与负载均衡接口。
func initComputeService(cap *capability.Capability) {
	disk.InitService(cap)
	image.InitService(cap)
	cvm.InitService(cap)
	diskcvmrel.InitService(cap)
	cert.InitService(cap)
	loadbalancer.InitService(cap)
	loadbalancer.InitExclusiveClusterService(cap)
}

// initCloudMetaService 注册地域、资源归属、同步与云选型接口。
func initCloudMetaService(cap *capability.Capability) {
	cloud.InitCloudService(cap)
	region.InitRegionService(cap)
	resourcegroup.InitAzureResourceGroupService(cap)
	zone.InitZoneService(cap)
	sync.InitService(cap)
	cloudselection.InitService(cap)
	resusagebizrel.InitService(cap)
}

// initBillService 注册账单配置、汇总、明细与对象存储账单接口。
func initBillService(cap *capability.Capability) {
	bill.InitBillConfigService(cap)
	billmonthtask.InitService(cap)
	billsummarymain.InitService(cap)
	billsummaryversion.InitService(cap)
	billitem.InitService(cap)
	billdailytask.InitService(cap)
	billadjustmentitem.InitService(cap)
	billsummaryroot.InitService(cap)
	billsummarydaily.InitService(cap)
	rootaccountbillconfig.InitService(cap)
	if cap.ObjectStore != nil {
		rawbill.InitService(cap)
		cos.InitService(cap)
	}
	billexchangerate.InitService(cap)
	billsyncrecord.InitService(cap)
}

// initPlatformService 注册鉴权、审计、单据、用户与平台配置接口。
func initPlatformService(cap *capability.Capability) {
	auth.InitAuthService(cap)
	audit.InitAuditService(cap)
	application.InitApplicationService(cap)
	application.InitApprovalProcessService(cap)
	recyclerecord.InitRecycleRecordService(cap)
	user.InitService(cap)
	globalconfig.InitService(cap)
	task.InitService(cap)
	tenant.InitService(cap)
}

// initPermissionService 注册权限模板与权限策略库接口。
func initPermissionService(cap *capability.Capability) {
	permissiontemplate.InitService(cap)
	permpolicylib.InitService(cap)
}

// initIacService 注册插件与 IaC 接口。
func initIacService(cap *capability.Capability) {
	plugin.InitService(cap)
	iac.InitService(cap)
}

// Healthz check whether the service is healthy.
func (s *Service) Healthz(w http.ResponseWriter, r *http.Request) {
	if shutdown.IsShuttingDown() {
		logs.Errorf("service healthz check failed, current service is shutting down")
		w.WriteHeader(http.StatusServiceUnavailable)
		rest.WriteResp(w, rest.NewBaseResp(errf.UnHealthy, "current service is shutting down"))
		return
	}

	if err := serviced.Healthz(r.Context(), cc.DataService().Service); err != nil {
		logs.Errorf("etcd healthz check failed, err: %v", err)
		rest.WriteResp(w, rest.NewBaseResp(errf.UnHealthy, "etcd healthz error, "+err.Error()))
		return
	}

	rest.WriteResp(w, rest.NewBaseResp(errf.OK, "healthy"))
	return
}

// Alivez simply returns OK to indicate the service is alive.
func (s *Service) Alivez(w http.ResponseWriter, r *http.Request) {
	if shutdown.IsShuttingDown() {
		logs.Errorf("service %s alivez check failed, current service is shutting down", cc.ServiceName())
		w.WriteHeader(http.StatusServiceUnavailable)
		rest.WriteResp(w, rest.NewBaseResp(errf.UnHealthy,
			fmt.Sprintf("service %s is shutting down", cc.ServiceName())))
		return
	}

	rest.WriteResp(w, rest.NewBaseResp(errf.OK, "alive"))
	return
}
