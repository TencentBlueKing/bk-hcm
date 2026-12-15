# tcloud-target-group-modify-rs-validation Specification

## Purpose

规定腾讯云目标组修改 RS 端口同步/异步分支前的统一存在性、归属、集合内及存量 `(ip, port)` 冲突校验，以及未绑定监听器批量修改 RS 权重对同主机多端口与跨域 2.0 `ENI` 的放行语义。

## Requirements

### Requirement: 修改 RS 端口同步与异步分支前统一前置校验与归属校验
系统 SHALL 在腾讯云批量修改 RS 端口（`PATCH /api/v1/cloud/bizs/{bk_biz_id}/target_groups/{target_group_id}/targets/port`）判断目标组是否绑定监听器（分流同步改库或异步任务）之前，通过 `validateModifyTargetPort` 与 `checkModifyPortExistingDup` 统一执行以下前置校验：
- 系统 MUST 在校验阶段对请求中的 `target_ids` 去重（使用局部 `uniqueIDs`，不原地修改 `req.TargetIDs`）后再查询对应 RS 记录，避免重复传入同一 ID 误判为同主机两条记录；未绑定监听器同步分支 SHALL 直接复用已校验的去重 `targets`。
- 若查询到的记录数与去重后的 `uniqueIDs` 数量不一致（存在任一不存在的 `target_id`），系统 MUST 返回 `errf.RecordNotFound`。
- 若任一 `target_id` 的 `target_group_id` 不等于路径参数 `target_group_id`，系统 MUST 返回 `errf.InvalidParameter`，防止跨目标组越权修改。
- **修改集合内冲突校验**：若待修改记录中存在两条及以上记录具有相同 `ip`（兼容 `CVM`、`ENI`、`CCN`），系统 MUST 拦截并返回 `errf.RecordDuplicated`。
- **目标组存量冲突校验**：系统 MUST 按 `target_group_id`、去重后的待修改 `ip` 集合（按 500 分批）及 `port == new_port` 循环分页（单页上限 500）查询存量记录；若存在任一记录的 `id` 不在本次待修改 `modifyingIDSet` 内且具有相同 `(ip, new_port)`，系统 MUST 拦截并返回 `errf.RecordDuplicated`。若仅命中待修改记录自身（修改为自身原端口），系统 SHALL 放行。
- 冲突返回 `errf.RecordDuplicated` 时，错误消息 MUST 包含目标组 ID 以及由 `formatTargetConflict` 生成的冲突信息（`ip:new_port`，存在 `cloud_inst_id` 时附带 `(cloud_inst_id=...)`）；校验失败时 MUST 不修改任何数据库记录、不创建任何异步 Flow 或 `TaskManagement` 记录。
- 系统 MUST 移除 `batchUpdateTargetPortDb` 与 `convTCloudOperateTargetReq` 中残留的按 `cloud_inst_id` 单字段判重逻辑，确保跨域 2.0 `ENI`（`cloud_inst_id=""`）多主机批量改端口不被误拦。

#### Scenario: 同主机改至未占用端口、跨域 ENI 批量改端口及改自身原端口均放行
- **WHEN** 目标组（未绑定监听器或已绑定监听器）包含 `主机A(10.0.0.1):80`、`主机A(10.0.0.1):8080` 及跨域 ENI `10.0.0.3:80`、`10.0.0.4:80`，分别执行：(1) 将 `主机A:80` 改为 `9000`；(2) 批量将两台 ENI 改为 `9000`；(3) 将 `主机A:80` 改为 `80`
- **THEN** 三种场景均 SHALL 通过前置校验；未绑定监听器时本地 DB 端口更新成功，已绑定监听器时创建异步任务并成功组装云端参数（不被空 `cloud_inst_id` 拦截）

#### Scenario: 修改端口与同目标组未选中的存量记录冲突被前置拦截
- **WHEN** 目标组（含存量超过 500 条 RS 且覆盖未绑定/已绑定监听器两种状态）中存在 `主机A(10.0.0.1):80` 与 `主机A(10.0.0.1):8080`，仅传入 `主机A:80` 的 `target_id` 请求将 `new_port` 改为 `8080`
- **THEN** 系统 MUST 在同步改库和异步任务创建之前返回 `errf.RecordDuplicated`（消息含目标组 ID、主机 IP/实例 ID 与 `8080`），DB 记录不变且不创建异步任务或任务管理单

#### Scenario: 批量修改同主机多条 RS 至同一端口被前置拦截
- **WHEN** 目标组中存在 `主机A(10.0.0.1):80`（`rs-1`）与 `主机A(10.0.0.1):8080`（`rs-2`），批量选中 `rs-1` 与 `rs-2` 同时修改 `new_port` 为 `9000`
- **THEN** 系统 MUST 在同步/异步分支前返回 `errf.RecordDuplicated`，DB 不变且不创建异步任务

#### Scenario: 请求中 target_ids 含重复 ID 时校验阶段去重不误判冲突
- **WHEN** 调用方传入重复的 `target_ids=["rs-1", "rs-1"]` 且将 `rs-1` 修改为未占用端口 `9000`
- **THEN** 系统 SHALL 在校验阶段对 `target_ids` 去重按单条记录校验放行，未绑定监听器同步分支按去重后的 `targets` 更新端口

#### Scenario: target_id 不存在或跨目标组越界归属被前置拦截
- **WHEN** 场景 1：向 `TG-1` 传入不存在的 `target_id="rs-not-exist"`；场景 2：向 `TG-1` 传入归属于 `TG-2` 的 `target_id="rs-other"`
- **THEN** 场景 1 MUST 返回 `errf.RecordNotFound`；场景 2 MUST 返回 `errf.InvalidParameter`；两种场景均不修改任何 DB 数据也不创建异步任务

---

### Requirement: 未绑定监听器批量修改 RS 权重兼容同主机多端口与跨域 ENI
系统 SHALL 允许在未绑定监听器的目标组中，对同一主机的多个不同端口 RS 及多台跨域 2.0 `ENI`（`cloud_inst_id=""`）主机同时执行批量修改权重（`PATCH /api/v1/cloud/bizs/{bk_biz_id}/targets/weight`）：
- 系统 MUST 移除 `batchUpdateTargetWeightDb` 中错误残留的按 `cloud_inst_id` 禁止重复校验逻辑，使未绑定监听器同步改库分支与已绑定监听器异步分支的语义完全一致。
- 系统 MUST 沿用既有账号归属校验、记录存在性校验及业务级 IAM `TargetGroup` `Update` 权限校验。

#### Scenario: 未绑定监听器批量修改同主机多端口与多台 ENI 权重成功
- **WHEN** 未绑定监听器的目标组中存在 `主机A(ins-a, 10.0.0.1):80`、`主机A(ins-a, 10.0.0.1):8080` 及跨域 ENI `10.0.0.2:80`、`10.0.0.3:80`（`cloud_inst_id=""`），调用批量修改权重接口同时设置 `new_weight=50`
- **THEN** 系统 SHALL 不报 `RecordDuplicated`，将全部 4 条记录在本地 DB 中的 `weight` 更新为 `50`，并将对应任务详情状态标记为 `success`

#### Scenario: 混入非当前账号 target_id 或无权限请求被拒绝
- **WHEN** 场景 1：批量修改权重请求混入不属于请求 `account_id` 的 `target_id`；场景 2：调用方无对应业务 `TargetGroup` `Update` 权限（含改端口与改权重接口）
- **THEN** 场景 1 MUST 返回参数校验错误且不修改任何记录权重；场景 2 MUST 返回权限不足错误（`PermissionDenied`）且不修改任何数据
