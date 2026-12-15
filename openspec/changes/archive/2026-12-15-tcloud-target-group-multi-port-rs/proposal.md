## Why

前端已完成目标组「同一主机作为不同端口添加多次」及跨域 2.0 `ENI` 参数传递改造（关联需求 `1069995598122618707`），但后端多处 RS 判重与冲突校验仍沿用按 `cloud_inst_id` 单主机维度判重或 `cloud_inst_id IN (...) AND port IN (...)` 交叉查询的旧逻辑，导致同主机多端口添加被笛卡尔积误拒、跨域 2.0 `ENI`（`cloud_inst_id=""`）本地落库静默丢数据、改端口缺少存量冲突与归属拦截、未绑定监听器批量改权重不可用、四层监听器全局唯一性校验误判 `ENI` 冲突。本次变更（对应需求 `141023396`）将 `cloud-server` 与 `hc-service` 中腾讯云目标组 RS 判重与冲突校验语义统一对齐到 `(ip, port)`（与数据库唯一索引及云端同步 diff 键一致），并为批量添加 RS 链路补齐历史调用方 `CVM` 缺失 `ip` 时的本地主内网 IPv4 兜底。

## What Changes

### 本期包含
- **F-001（P0，批量添加 RS 缺 IP 补全与请求内/存量精确判重）**：在 `cloud-server` 批量添加 RS 链路（`async_target_group_add_rs.go`、`target.go`）中，先由 `fillMissingCvmTargetIPs` 对缺失 `ip` 的 `CVM` 按 `(account_id, cloud_id)` 分批查询本地 CVM 首个内网 IPv4 补全（非 CVM 缺 `ip`、CVM 同时缺 `ip` 与 `cloud_inst_id`、查无 CVM 或无内网 IPv4 均前置返回 `InvalidParameter`）；随后由 `checkTargetExists` 与 `checkExistingTargetsDup` 按 `(ip, port)` 执行请求内判重与存量精确组合判重（按 500 分批 + 循环分页防截断），消除 `IN × IN` 笛卡尔积误判，兼容跨域 2.0 `ENI` 及 `CCN`，并保证多目标组批量请求的原子性前置拦截。
- **F-002（P0，`hc-service` 本地落库按 `(ip, port)` 幂等判重）**：在 `hc-service` 云端 `RegisterTargets` 绑定成功后的本地落库幂等判重（`tcloud_target_group.go` `batchCreateTargetDb`）中，将判重过滤字段由 `cloud_inst_id` 调整为 `ip`（按 `(account_id, target_group_id, ip, port)` 精确查询），消除跨域 2.0 `ENI` 因空 `cloud_inst_id` 静默跳过落库的缺陷。
- **F-003（P1，修改 RS 端口前置冲突校验与归属校验）**：在 `cloud-server` 修改 RS 端口链路（`async_target_group_modify_port.go`、`async_target_group_remove_rs.go`）判断目标组是否绑定监听器之前，通过 `validateModifyTargetPort` 与 `checkModifyPortExistingDup` 统一执行 `target_ids` 去重校验（不原地修改 `req.TargetIDs`）、存在性校验（`RecordNotFound`）、目标组归属越界校验（`InvalidParameter`）、修改集合内同 `ip` 冲突校验及目标组存量精确 `(ip, port)` 冲突校验（按 500 分批 + 循环分页覆盖、改自身原端口放行），统一返回 `RecordDuplicated`；未绑定监听器同步分支直接复用已校验的 `targets`，并移除 `batchUpdateTargetPortDb` 与 `convTCloudOperateTargetReq` 中残留的按 `cloud_inst_id` 单字段判重逻辑。
- **F-004（P1，未绑定监听器批量修改 RS 权重去除错误的主机唯一限制）**：移除 `cloud-server` `batchUpdateTargetWeightDb`（`async_target_group_modify_weight.go`）中残留的按 `cloud_inst_id` 禁止重复校验逻辑，使未绑定监听器分支兼容同主机多端口及跨域 2.0 `ENI`。
- **F-005（P2，四层监听器创建全局唯一性校验兼容跨域 2.0 ENI）**：将 `cloud-server` `checkLayerFourGlobalUniqueTarget`（`create.go`）改为对 `targetGroupIDs` 去重后按 500 分批 + 循环分页拉取目标组 RS，并将全局唯一键由 `cloud_inst_id:port` 调整为 `(ip, port)`，避免不同 IP 相同端口的跨域 2.0 `ENI` 因空 `cloud_inst_id` 误撞。

### 本期不包含（Non-Goals）
- 前端页面交互与表单校验改造（已在关联需求 `1069995598122618707` 完成上线）。
- 数据库表结构与唯一索引变更（既有唯一索引 `idx_uk_cloud_target_group_id_ip_port_target_group_region` 已原生支持同主机多端口与跨域 2.0 `ENI`）。
- 腾讯云（`tcloud`）之外其他云厂商的目标组 RS 能力适配。
- Excel 批量导入绑定 RS 流程的重构（属于独立监听器导入链路）。
- `hc-service` `batchCreateTargetDb` 批量查询消除 N+1 改造（本期采用最小单行改动修复 `ENI` 判重缺陷）。
- `cloud-server` `getInstWithTargetMap` / `convTCloudAddTargetReq` 查 CVM 去重与二次兜底。
- 新建目标组（`batchCreateTCloudTargetGroup`）`rs_list` 前置判重，以及 `data-service`（`create_target.go`、`create_target_group.go`、`target_group.go`）CVM ID 去重、缺 IP 兜底与事务错误码透传改造。
- Web Server 接口文档 `docs/api-docs/web-server/docs/biz/load-balancer/batch_create_target_group_rs.md` 更新。
- 内存 mock 下的 P99 性能基准测试（真实性能需依赖测试环境与 DB 压测）。

## Capabilities

### New Capabilities
- `tcloud-target-group-add-rs-dedup`: 腾讯云目标组批量添加 RS 缺 IP 补全、请求内与存量精确 `(ip, port)` 判重及 `hc-service` 云端绑定后按 `(ip, port)` 幂等落库（覆盖 F-001、F-002）。
- `tcloud-target-group-modify-rs-validation`: 腾讯云目标组修改 RS 端口同步/异步分支前统一存在性/归属/集合内/存量 `(ip, port)` 冲突校验，以及未绑定监听器批量修改 RS 权重放行同主机多端口与跨域 ENI（覆盖 F-003、F-004）。
- `tcloud-target-group-create-and-l4-uniqueness`: 腾讯云四层监听器创建全局唯一性校验按 `(ip, port)` 分批分页判重，兼容跨域 2.0 ENI（覆盖 F-005）。

### Modified Capabilities
<!-- 无既有 openspec/specs 下的能力需求发生变更 -->

## Impact

- **受影响微服务与核心代码（2 个微服务、7 个文件）**：
  - `cmd/cloud-server/service/load-balancer/target.go`（公共键 `targetIPPortKey`、`formatTargetConflict`、`listAllTargetsByFilter`）
  - `cmd/cloud-server/service/load-balancer/async_target_group_add_rs.go`（F-001）
  - `cmd/cloud-server/service/load-balancer/async_target_group_modify_port.go`（F-003）
  - `cmd/cloud-server/service/load-balancer/async_target_group_remove_rs.go`（F-003）
  - `cmd/cloud-server/service/load-balancer/async_target_group_modify_weight.go`（F-004）
  - `cmd/cloud-server/service/load-balancer/create.go`（F-005）
  - `cmd/hc-service/service/load-balancer/tcloud_target_group.go`（F-002）
- **受影响接口与兼容性**：所有既有对外 REST API URL、HTTP 方法、请求/响应 JSON 顶层结构及错误码体系（`errf.RecordDuplicated` / `errf.InvalidParameter` / `errf.RecordNotFound` / `errf.PermissionDenied`）完全向后兼容，无破坏性变更；批量添加 RS 旧调用方 `CVM` 缺 `ip` 自动兼容。
- **数据模型与外部依赖**：`load_balancer_target` 表结构及唯一索引无变更；腾讯云 CLB API 调用契约无变更；沿用现有 IAM 业务级权限校验。
