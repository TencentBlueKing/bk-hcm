# tcloud-target-group-add-rs-dedup Specification

## Purpose

规定腾讯云目标组批量添加 RS 链路（`cloud-server` 与 `hc-service`）的缺失 `ip` 补全与参数强校验、请求内与存量精确 `(ip, port)` 判重及原子前置拦截，以及云端 `RegisterTargets` 成功后本地落库按 `(ip, port)` 的幂等判重语义，兼容同主机多端口及跨域 2.0 `ENI` / `CCN`。

## Requirements

### Requirement: 批量添加 RS 主机 IP 补全与参数强校验
系统 SHALL 在腾讯云批量添加目标组 RS（`POST /api/v1/cloud/bizs/{bk_biz_id}/target_groups/targets/create`）执行判重与落库前（`fillMissingCvmTargetIPs`），完成全部待添加 RS 的主机 IP 补全与参数校验：
- 当 `item.IP` 已传入非空值时，系统 SHALL 跳过补全，不触发本地 CVM 查询。
- 当 `item.IP` 为空且 `inst_type` 不为 `CVM`（如 `ENI`、`CCN`）时，系统 MUST 返回 `errf.InvalidParameter`。
- 当 `item.IP` 为空且 `inst_type` 为 `CVM` 时：若 `cloud_inst_id` 为空，系统 MUST 直接返回 `errf.InvalidParameter` 且不查询 CVM；若 `cloud_inst_id` 非空，系统 MUST 先对所有待查 `cloud_inst_id` 去重并按单次 500 上限分批，以 `(account_id, cloud_id)` 条件查询本地 CVM 表（仅取 `cloud_id` 与 `private_ipv4_addresses`），使用对应 CVM 的首个内网 IPv4（`PrivateIPv4Addresses[0]`）回填 `item.IP`；若查无该 CVM 或其 `PrivateIPv4Addresses` 为空，系统 MUST 返回 `errf.InvalidParameter` 且不产生 panic、不写库、不创建异步任务。

#### Scenario: CVM 缺失 IP 且本地存在主内网 IPv4 时自动补全并参与判重
- **WHEN** 调用方提交 `inst_type=CVM`、`cloud_inst_id="ins-1"`、`ip=""`、`port=80`（及 `port=81`），且同账号下本地 CVM 表存在 `ins-1` 且 `PrivateIPv4Addresses=["10.0.0.1", "10.0.0.2"]`
- **THEN** 系统 SHALL 仅以去重后的 `["ins-1"]` 查询本地 CVM，将 `ip` 补全为 `"10.0.0.1"`，并以 `("10.0.0.1", 80)` / `("10.0.0.1", 81)` 参与后续请求内判重、存量判重及落库

#### Scenario: CVM 缺失 IP 补全后与请求内显式 IP 或存量记录冲突时被拦截
- **WHEN** 场景 1：单次请求向 `TG-1` 同时提交 `ins-1(ip="", port=80)` 与 `ins-1(ip="10.0.0.1", port=80)`；场景 2：`TG-1` 已存在 `10.0.0.1:80`，请求提交 `ins-1(ip="", port=80)`；且本地 CVM `ins-1` 主内网 IPv4 为 `"10.0.0.1"`
- **THEN** 两种场景均 MUST 在补全 `ip` 后于判重阶段返回 `errf.RecordDuplicated`，不写入数据库且不创建异步任务

#### Scenario: CVM 缺失 IP 且查无实例、无内网 IPv4 或同时缺失 cloud_inst_id 时前置报错
- **WHEN** 场景 1：`inst_type=CVM, ip="", cloud_inst_id=""`；场景 2：`inst_type=CVM, ip="", cloud_inst_id="ins-404"` 在本地 CVM 表不存在；场景 3：本地 CVM 存在但 `PrivateIPv4Addresses` 为空
- **THEN** 三种场景均 MUST 前置返回 `errf.InvalidParameter`（场景 1 不触发 CVM 查询），不触发数组越界 panic，不写入数据库且不创建异步任务

#### Scenario: ENI 或 CCN 缺失 IP 时前置报错，显式传 IP 时跳过查 CVM
- **WHEN** 场景 1：提交 `inst_type=ENI` 或 `inst_type=CCN` 且 `ip=""`；场景 2：提交 `inst_type=ENI, ip="10.0.1.1", port=80`
- **THEN** 场景 1 MUST 不查询 CVM 直接返回 `errf.InvalidParameter`；场景 2 SHALL 跳过 `fillMissingCvmTargetIPs` 查 CVM 流程并继续后续判重与创建

---

### Requirement: 批量添加 RS 请求内与存量精确 `(ip, port)` 判重及原子前置拦截
系统 SHALL 在批量添加 RS 写入数据库或创建异步任务之前（`checkTargetExists` + `checkExistingTargetsDup`），对请求中的所有目标组逐一执行 `(ip, port)` 维度的精确组合判重：
- 系统 MUST 在单个目标组内校验每条记录 `ip` 非空，并校验本次请求的 `targets` 列表是否存在重复的 `(ip, port)`；若存在重复，MUST 返回 `errf.RecordDuplicated`。
- 系统 MUST 按目标组对去重后的 `uniqueIPs` 按单次 500 上限分批，以 `(account_id, target_group_id, ip IN ipBatch)` 条件循环分页（单页上限 500）拉取存量 RS，并在内存中按 `(ip, port)` 精确比对，严禁使用 `cloud_inst_id IN (...) AND port IN (...)` 交叉过滤直接判重，确保目标组存量超过 500 条时不发生分页截断漏判。
- 不同目标组之间判重 MUST 相互独立；同一请求中任一目标组校验失败时，系统 MUST 原子拒绝整次请求，不对任何目标组写入本地记录或创建异步 Flow / `TaskManagement`。
- 发生冲突时返回的 `errf.RecordDuplicated` 错误消息 MUST 包含冲突的目标组 ID，以及由 `formatTargetConflict` 生成的冲突信息（`ip:port`，若存在 `cloud_inst_id` 则附带 `(cloud_inst_id=...)`）。
- 业务鉴权 MUST 在进入判重和写操作之前执行，无对应业务 `TargetGroup` `Update` 权限的请求 MUST 返回 `errf.PermissionDenied`。

#### Scenario: 消除同主机多端口笛卡尔积误判
- **WHEN** 目标组 `TG-1` 已存在 `主机A(ins-a, 10.0.0.1):80`，调用方向 `TG-1` 同时提交 `主机A(ins-a, 10.0.0.1):8080` 与 `主机B(ins-b, 10.0.0.2):80`
- **THEN** 系统 SHALL 判定无冲突并放行（未绑定监听器同步写入 2 条记录，已绑定监听器创建异步任务）

#### Scenario: 与目标组存量记录精确冲突被前置拦截
- **WHEN** 目标组 `TG-1` 已存在 `10.0.0.1:80`（含位于第 501 条及之后存量记录的场景），调用方向 `TG-1` 提交包含 `10.0.0.1:80` 与 `10.0.0.2:8080` 的请求
- **THEN** 系统 MUST 前置返回 `errf.RecordDuplicated`（消息包含 `TG-1` 与 `10.0.0.1:80`），新增记录数为 0 且不创建异步任务

#### Scenario: 单次请求内同一目标组存在重复 RS 被拦截
- **WHEN** 调用方向目标组 `TG-1` 单次提交两条 `10.0.0.1:8080`
- **THEN** 系统 MUST 前置返回 `errf.RecordDuplicated`，新增记录数为 0 且不创建异步任务

#### Scenario: 跨域 2.0 ENI 不同主机同端口放行、同主机同端口拦截
- **WHEN** 目标组 `TG-2` 已存在跨域 ENI 记录 `inst_type=ENI, cloud_inst_id="", ip="10.0.0.1", port=80`
- **THEN** 提交 `inst_type=ENI, cloud_inst_id="", ip="10.0.0.2", port=80` SHALL 放行；再次提交 `inst_type=ENI, cloud_inst_id="", ip="10.0.0.1", port=80` MUST 前置返回 `errf.RecordDuplicated`

#### Scenario: 多目标组独立判重与整次请求原子失败
- **WHEN** `TG-1` 无记录、`TG-2` 已有 `10.0.0.1:80`，单次请求向 `TG-1` 添加 `10.0.0.1:80` 且向 `TG-2` 添加 `10.0.0.1:8080`
- **THEN** 系统 SHALL 全部放行；若改为向 `TG-1` 添加 `10.0.0.1:80` 且向 `TG-2` 添加 `10.0.0.1:80`，系统 MUST 拒绝整次请求返回 `errf.RecordDuplicated`，且 `TG-1` 不写入任何记录也不创建异步任务

#### Scenario: 无权限请求在前置鉴权阶段被拒绝
- **WHEN** 调用方不具备对应业务 `TargetGroup` `Update` 权限并调用批量添加 RS 接口
- **THEN** 系统 MUST 在进入判重和写操作前返回权限不足错误（`PermissionDenied`）

---

### Requirement: hc-service 云端绑定 RS 成功后本地落库按 `(ip, port)` 精确幂等判重
系统 SHALL 在 `hc-service` 调用腾讯云 `RegisterTargets` 成功后执行本地落库（`batchCreateTargetDb`）时，按 `(account_id, target_group_id, ip, port)` 精确过滤已存在记录并写入新增记录：
- 判重过滤条件 MUST 使用 `ip` 与 `port` 组合（与 `load_balancer_target` 唯一索引对齐），严禁使用 `cloud_inst_id + port` 判重。
- 对于本次待落库列表中所有本地尚不存在的 `(ip, port)` 记录，系统 MUST 100% 写入本地数据库，不得因空 `cloud_inst_id` 静默跳过；对于重试重放时已存在的 `(ip, port)` 记录，系统 MUST 幂等跳过且不触发唯一键冲突错误。

#### Scenario: 跨域 2.0 ENI 多主机同端口绑定成功后全部准确落库
- **WHEN** 目标组 `TG-2` 本地已存在 ENI `10.0.0.1:80`（`cloud_inst_id=""`），本次云端成功绑定两条新 ENI `10.0.0.2:80` 与 `10.0.0.3:80`（`cloud_inst_id=""`）
- **THEN** `batchCreateTargetDb` SHALL 按 `(account_id, target_group_id, ip, port)` 精确查询本地存量，不误命中 `10.0.0.1:80`，将 `10.0.0.2:80` 与 `10.0.0.3:80` 全部写入本地数据库并返回 2 条新增 ID

#### Scenario: 异步任务重试重放时精确幂等跳过
- **WHEN** 同一批 RS（含 ENI 与同主机多端口 CVM）在前次执行已写入本地数据库，本次因异步任务重试再次调用 `batchCreateTargetDb`
- **THEN** 系统 SHALL 精确命中已存在的 `(ip, port)` 记录并全部跳过写库，返回空新增列表且不报数据库唯一键错误
