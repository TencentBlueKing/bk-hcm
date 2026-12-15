## Context

前端已在需求 `1069995598122618707` 中放开目标组「同主机多端口添加 RS」及跨域 2.0 `ENI`（`cloud_inst_id=""`，以 `ip` 区分主机）能力。后端数据库表 `load_balancer_target` 的既有唯一索引 `idx_uk_cloud_target_group_id_ip_port_target_group_region (cloud_target_group_id, ip, port, target_group_region)`、同步 diff 唯一键（`ip-port`）及腾讯云 CLB 适配器（`setTargetInstanceIDOrEniIP`）本身已支持同主机多端口与跨域 2.0 `ENI`。

但后端 `cloud-server` 与 `hc-service` 中多处 RS 业务校验仍残留旧语义（按 `cloud_inst_id` 单维度判重或 `cloud_inst_id IN (...) AND port IN (...)` 交叉查询），引发添加 RS 误拒、跨域 `ENI` 静默漏写、改端口缺少存量冲突与归属拦截、未绑定监听器改权重报错、四层监听器误撞 `ENI`、历史未传 `ip` 的 `CVM` 兼容风险等问题。

本设计对应需求 `141023396`，在不改动任何 DB 表结构、索引及对外 API 顶层契约的前提下，以最小改动面将 `cloud-server` 与 `hc-service` 涉及目标组 RS 添加、修改端口、修改权重及四层监听器绑定的唯一性校验统一收口至 `(ip, port)`。

## Goals / Non-Goals

**Goals:**
1. **统一唯一性语义**：在 `cloud-server` 与 `hc-service` 的目标组 RS 添加、改端口、改权重与四层监听器唯一性校验链路中统一采用 `(ip, port)` 作为判重键，与 DB 唯一索引对齐。
2. **消除 P0/P1 业务故障**：彻底消除添加 RS 的笛卡尔积误判、跨域 2.0 `ENI` 本地静默跳过落库、修改端口漏判存量冲突与跨目标组越权、未绑定监听器批量改权重误拦截、四层监听器 `ENI` 误撞冲突。
3. **防止存量查询分页截断**：`cloud-server` 侧全部存量 RS 判重查询支持按 500 分批与循环翻页，确保超 500 条存量时不漏判。
4. **保持向后兼容与原子拦截**：批量添加 RS 时 `CVM` 缺失 `ip` 由后端以 `PrivateIPv4Addresses[0]` 自动兜底；所有前置校验均在写库及创建异步 Flow / `TaskManagement` 前原子拦截。

**Non-Goals:**
- 不改造前端页面与表单交互。
- 不修改 `load_balancer_target` 表结构及任何 SQL / DDL / 唯一索引。
- 不适配腾讯云（`tcloud`）之外的其他云厂商。
- 不重构 Excel 批量导入绑定 RS 的监听器导入链路。
- 不在 `hc-service` `batchCreateTargetDb` 做批量化查询消 N+1（维持最小改动）。
- 不改造 `getInstWithTargetMap` / `convTCloudAddTargetReq`、新建目标组 `batchCreateTCloudTargetGroup`、`data-service` 及 Web Server 接口文档 `batch_create_target_group_rs.md`。
- 不在单测中编写内存 mock 下的 P99 基准压测。

## Decisions

### Decision 1：公共判重辅助就近落在 `target.go`，添加 RS 前置由 `fillMissingCvmTargetIPs` 补全 IP
- **决策**：
  - 不新增独立文件，在 `cmd/cloud-server/service/load-balancer/target.go` 末尾新增 3 个包内复用符号：
    - `type targetIPPortKey struct { ip string; port int64 }`：值类型复合键，避免字符串拼接分配；
    - `formatTargetConflict(ip, cloudInstID string, port int64) string`：有 `cloud_inst_id` 时输出 `ip:port(cloud_inst_id=xxx)`，为空（如跨域 ENI）时输出 `ip:port`；
    - `(svc *lbSvc) listAllTargetsByFilter(kt *kit.Kit, expr *filter.Expression) ([]loadbalancer.BaseTarget, error)`：循环分页拉取目标记录。
  - 在 `cmd/cloud-server/service/load-balancer/async_target_group_add_rs.go` 的 `buildAddTCloudTarget` 中，`req.Validate()` 之后、`checkTargetExists` 之前调用 `fillMissingCvmTargetIPs(kt, req, accountInfo.AccountID)`：
    1. 遍历所有目标组的 `targets`，已传 `ip` 直接跳过；
    2. 非 `CVM` 类型（如 `ENI`、`CCN`）缺 `ip` 直接返回 `errf.InvalidParameter`（`"ip is required"`）；
    3. `CVM` 类型同时缺 `ip` 与 `cloud_inst_id` 直接返回 `errf.InvalidParameter`（`"cloud_inst_id or ip is required for CVM target"`）；
    4. 收集缺失 `ip` 的 `missingTargets` 指针与 `cloudIDs`，仅当 `len(missingTargets) > 0` 时，对 `cloudIDs` 调用 `slice.Unique` 并通过 `listCvmPrimaryIPMap` 按 `constant.BatchOperationMaxLimit`（500）分批查询本地 CVM（过滤条件 `account_id == accountID AND cloud_id IN batch`，指定 `Fields: ["cloud_id", "private_ipv4_addresses"]`）；
    5. 遍历 `missingTargets` 回填 `item.IP = cvmIPMap[item.CloudInstID]`（取 `PrivateIPv4Addresses[0]`）；若未查到或无内网 IPv4，返回 `errf.InvalidParameter`。
  - `checkTargetExists` 紧随其后执行：先在单个目标组内完成 `ip` 非空防御校验与请求内 `(ip, port)` 判重（`reqKeySet`），再调用 `checkExistingTargetsDup` 与存量比对。
- **取舍**：`req` 是在 `buildAddTCloudTarget` 内刚 `json.Unmarshal` 出的局部对象，原地回填 `item.IP` 无外部引用副作用，同时自动让后续未绑定写库和已绑定建任务都携带补全后的 `IP`。统一归一化后再按 `(ip, port)` 判重，与 DB 唯一索引完全一致。

### Decision 2：`cloud-server` 存量判重采用「精准过滤 + 500 分批 + 循环翻页」，`hc-service` 维持最小改动
- **决策**：
  - `listAllTargetsByFilter` 使用 `core.BasePage{Start: start, Limit: core.DefaultMaxPageLimit}`（500）循环调用 `ListTarget`，每轮 `start += core.DefaultMaxPageLimit`，当 `len(resp.Details) < int(core.DefaultMaxPageLimit)` 时终止返回。
  - **添加 RS 存量判重（F-001，`checkExistingTargetsDup`）**：对单个目标组的 `uniqueIPs := maps.Keys(ipSet)` 按 `constant.BatchOperationMaxLimit` 分批，构造 `account_id == accountID AND target_group_id == tgID AND ip IN ipBatch` 调用 `listAllTargetsByFilter`，在内存中用 `reqKeySet` 精确比对 `(ip, port)`，收集全部冲突项并通过 `formatTargetConflict` 返回 `errf.RecordDuplicated`。
  - **修改端口存量冲突校验（F-003，`checkModifyPortExistingDup`）**：对 `ips := maps.Keys(seenIP)` 按 `constant.BatchOperationMaxLimit` 分批，构造 `target_group_id == tgID AND ip IN ipBatch AND port == newPort` 调用 `listAllTargetsByFilter`，跳过 `modifyingIDSet` 中的自身记录，命中任意非自身记录立即返回 `errf.RecordDuplicated`。
  - **四层监听器全局唯一性校验（F-005，`checkLayerFourGlobalUniqueTarget`）**：对 `targetGroupIDs` 调用 `slice.Unique` 后按 `constant.BatchOperationMaxLimit` 分批，通过 `listAllTargetsByFilter` 查询 `target_group_id IN tgBatch`，在 `existRsMap[targetIPPortKey]` 中判重，报错消息显式输出 `targetGroupID`、`IP`、`CloudInstID`、`Port`。
  - **`hc-service` 本地落库幂等判重（F-002，`tcloud_target_group.go` `batchCreateTargetDb`）**：保持原有逐条 `ListTarget` 循环结构，仅将过滤条件由 `tools.RuleEqual("cloud_inst_id", item.CloudInstID)` 替换为 `tools.RuleEqual("ip", item.IP)`。
- **取舍**：`cloud-server` 按 `ip`（改端口叠加 `port == newPort`）精准过滤 + 分页，避免全量拉取无关主机且无 500 截断风险；`hc-service` 侧单批 `RegisterTargets` 数量本身受云端限制，单行改动即可彻底修复跨域 ENI 漏写，最小化变更风险。

### Decision 3：修改 RS 端口校验前移至同步/异步分支之前，并清理 3 处旧 `CloudInstID` 判重
- **决策**：
  1. 在 `buildModifyTCloudTargetPort`（`async_target_group_modify_port.go`）中，`req.Validate()` 之后、`ListTargetGroupListenerRel` 分流之前，调用 `validateModifyTargetPort(kt, tgID, req)`：
     - 使用局部变量 `uniqueIDs := slice.Unique(req.TargetIDs)`（不原地修改 `req.TargetIDs`），调用 `svc.listTargetsByIDs(kt, uniqueIDs)`；
     - 若 `len(targets) != len(uniqueIDs)`，返回 `errf.Newf(errf.RecordNotFound, "target_ids: %v some records not found", uniqueIDs)`；
     - 遍历 `targets` 校验 `t.TargetGroupID == tgID`，不匹配则返回 `errf.InvalidParameter`；
     - 使用 `seenIP := make(map[string]struct{}, len(targets))` 校验待修改集合内无重复 `t.IP`，冲突即返回 `errf.RecordDuplicated`（经 `formatTargetConflict` 格式化）；同时构建 `modifyingIDSet`；
     - 调用 `checkModifyPortExistingDup(kt, tgID, maps.Keys(seenIP), req.NewPort, modifyingIDSet)` 校验存量冲突；
     - 返回已查好的 `targets` 给未绑定监听器分支 `batchUpdateTargetPortDb(kt, targets, req.NewPort)` 直接复用，避免二次查询。
  2. 移除 3 处残留的按 `CloudInstID` 判重逻辑：
     - `async_target_group_modify_port.go`：`batchUpdateTargetPortDb` 改为接收 `targets []corelb.BaseTarget` 与 `newPort int64`，移除内部 `ListTarget` 与 `instExistsMap[item.CloudInstID]`；
     - `async_target_group_remove_rs.go`：`convTCloudOperateTargetReq` 移除 `if cvt.PtrToVal(newPort) > 0` 内按 `item.CloudInstID` 判重的块；
     - `async_target_group_modify_weight.go`：`batchUpdateTargetWeightDb` 移除拷贝残留的 `instExistsMap[item.CloudInstID]` 判重逻辑。

### Decision 4：代码规范与本地测试验证
- **代码规范**：
  - 单函数严格控制在 ≤ 80 行，拆分为 `fillMissingCvmTargetIPs`、`listCvmPrimaryIPMap`、`checkTargetExists`、`checkExistingTargetsDup`、`validateModifyTargetPort`、`checkModifyPortExistingDup`、`listAllTargetsByFilter` 等职责单一函数；
  - 避免非必需 `else`，优先早返回与 `continue`；
  - map 键提取使用 `pkg/tools/maps`（`maps.Keys`），切片去重与分批使用 `pkg/tools/slice`（`slice.Unique`、`slice.Split`）。
- **测试验证**：
  - 在 `cmd/cloud-server/service/load-balancer/async_target_group_add_rs_test.go` 中通过 `TestBuildAddTCloudTarget_FillMissingCvmIP`（基于 `httptest.NewServer` + `newTestLbSvc` + `fakeAuthorizer`）验证批量添加 RS 缺 IP 补全与判重的 8 个核心场景。

## Risks / Trade-offs

- **[并发竞态窗口] 两个并发请求同时向同一目标组添加相同 `(ip, port)` 或同时修改为相同端口** → Mitigation：前置校验拦截常规冲突；数据库底层既有唯一索引 `idx_uk_cloud_target_group_id_ip_port_target_group_region` 兜底保证最终数据一致性；已绑定监听器场景已有 `checkResFlowRel` / `lockResFlowStatus` 资源级分布式锁互斥保护。
- **[本地 CVM 同步延迟] 旧调用方添加 CVM 不传 `ip` 时，若本地 CVM 表尚未同步该实例或无内网 IPv4** → Mitigation：前置返回 `errf.InvalidParameter`，提示调用方显式传 `ip` 或等待同步完成，避免写入空 IP 或数组越界。
- **[缺 `ip` 时 CVM 额外查询] 仅当请求中存在缺 `ip` 的 CVM 时才会触发 `listCvmPrimaryIPMap`** → Mitigation：正常前端已传 `ip` 时 `fillMissingCvmTargetIPs` 零次查库，仅 `convTCloudAddTargetReq` 查一次；缺 `ip` 的旧调用方会多一次按 `account_id` 去重查询，可接受。
- **[`hc-service` 逐条 `ListTarget`]** → Mitigation：单次云端 `RegisterTargets` 批次规模有限，先以最小单行改动解决 ENI 漏写，后续若成为热点再改批量查询。
- **[`validateModifyTargetPort` 不回写 `req.TargetIDs`]** → Mitigation：校验阶段与未绑定同步分支均已基于去重后的 `uniqueIDs` / `targets` 执行；已绑定异步分支 `buildModifyPortFlowTasks` 仍按原始 `req.TargetIDs` 分批（常规前端不会传入重复 ID）。

## Migration Plan

- 本次变更无数据库 DDL、无配置变更、无不兼容接口改动。
- 推荐按服务依赖顺序灰度发布：`hc-service` → `cloud-server`（支持任意顺序滚动发布与无损回滚）。
- 回滚策略：直接回滚对应微服务镜像即可，无数据迁移残留。
