## 1. 公共判重类型与分页工具封装（`cloud-server`）

- [x] 1.1 在 `cmd/cloud-server/service/load-balancer/target.go` 新增 `targetIPPortKey` 结构体、`formatTargetConflict` 冲突格式化函数与 `listAllTargetsByFilter` 分页拉取函数（按 `core.DefaultMaxPageLimit` 500 循环翻页防截断）

## 2. 批量添加 RS 缺 IP 补全、判重与 `hc-service` ENI 落库适配（F-001 / F-002）

- [x] 2.1 在 `cmd/cloud-server/service/load-balancer/async_target_group_add_rs.go` 新增 `fillMissingCvmTargetIPs` 与 `listCvmPrimaryIPMap`，并在 `buildAddTCloudTarget` 中先于 `checkTargetExists` 调用：非 CVM 缺 `ip` 返回 `InvalidParameter`；CVM 同时缺 `ip` 与 `cloud_inst_id` 返回 `InvalidParameter`；CVM 缺 `ip` 时对 `cloudIDs` 去重并按 `account_id` + 500 分批查询本地 CVM，以 `PrivateIPv4Addresses[0]` 回填 `item.IP`，查无 CVM 或无内网 IPv4 返回 `InvalidParameter`
- [x] 2.2 改造 `cmd/cloud-server/service/load-balancer/async_target_group_add_rs.go` 的 `checkTargetExists` 并拆分 `checkExistingTargetsDup`：在单个目标组内完成 `ip` 非空防御校验与请求内 `(ip, port)` 判重，再按 `uniqueIPs`（`maps.Keys`）500 分批 + `listAllTargetsByFilter` 分页精确比对存量 `(ip, port)`，消除 `IN × IN` 笛卡尔积误判并保持多目标组整次请求原子前置拦截
- [x] 2.3 改造 `cmd/hc-service/service/load-balancer/tcloud_target_group.go` 的 `batchCreateTargetDb`：将本地落库幂等判重条件由 `cloud_inst_id` 调整为 `ip`（按 `(account_id, target_group_id, ip, port)` 查询），修复跨域 2.0 `ENI` 静默跳过落库问题

## 3. 修改 RS 端口冲突校验与批量改权重适配（F-003 / F-004）

- [x] 3.1 在 `cmd/cloud-server/service/load-balancer/async_target_group_modify_port.go` 实现 `validateModifyTargetPort` 与 `checkModifyPortExistingDup`，并在 `buildModifyTCloudTargetPort` 分流同步/异步分支之前调用：使用局部 `uniqueIDs := slice.Unique(req.TargetIDs)` 查询并校验存在性（`RecordNotFound`）、校验全部归属路径参数 `target_group_id`（`InvalidParameter`）、校验修改集合内无相同 `ip` 冲突（`RecordDuplicated`）、按 `(target_group_id, ip IN ipBatch, port == new_port)` 500 分批 + 分页查询并排除本次 `modifyingIDSet`（改自身原端口放行，其余冲突返回含目标组 ID 与 `formatTargetConflict` 的 `RecordDuplicated`）
- [x] 3.2 清理修改端口链路旧按 `CloudInstID` 判重逻辑：重构 `batchUpdateTargetPortDb`（`async_target_group_modify_port.go`）直接复用已校验的 `targets` 并移除 `instExistsMap[item.CloudInstID]`；移除 `convTCloudOperateTargetReq`（`async_target_group_remove_rs.go`）中 `cvt.PtrToVal(newPort) > 0` 下的 `CloudInstID` 判重块
- [x] 3.3 修复未绑定监听器批量修改 RS 权重 Bug：移除 `cmd/cloud-server/service/load-balancer/async_target_group_modify_weight.go` 中 `batchUpdateTargetWeightDb` 残留的 `instExistsMap[item.CloudInstID]` 校验逻辑

## 4. 四层监听器全局唯一性 ENI 适配（F-005）

- [x] 4.1 改造 `cmd/cloud-server/service/load-balancer/create.go` 的 `checkLayerFourGlobalUniqueTarget`：对 `targetGroupIDs` 去重并按 500 分批 + `listAllTargetsByFilter` 分页拉取关联目标组 RS，将四层全局唯一键由 `CloudInstID:Port` 调整为 `targetIPPortKey{ip, port}`，并在 `RecordDuplicated` 报错消息中输出目标组 ID、`tgItem.IP`、`tgItem.CloudInstID` 与 `tgItem.Port`

## 5. 本地测试与静态检查

- [x] 5.1 编写 `cmd/cloud-server/service/load-balancer/async_target_group_add_rs_test.go`：`TestBuildAddTCloudTarget_FillMissingCvmIP` 覆盖 8 个场景（CVM 缺 IP 补全并创建、补全后命中存量重复、补全后与同请求显式 IP 重复、CVM 不存在、CVM 无内网 IPv4、CVM 同时缺 IP 和 `cloud_inst_id`、ENI 缺 IP、ENI 显式 IP 跳过查 CVM）
- [x] 5.2 完成相关包编译与代码规范自检（函数长度 ≤ 80 行、避免非必需 `else` 及 `pkg/tools/maps` / `pkg/tools/slice` 使用规范）

## 6. 需真实云端/测试环境联调或人工参与的验证项

- [ ] 6.1 [需测试环境 & 腾讯云真实账号] 联调已绑定监听器的腾讯云常规目标组：验证目标组已有 `主机A:80` 时，同次添加 `主机A:8080` + `主机B:80` 云端 `RegisterTargets` 与本地 DB 一致
- [ ] 6.2 [需测试环境 & 腾讯云跨域 2.0 账号] 联调跨域 2.0 `ENI` 场景：验证同目标组多台不同 IP 相同端口 `ENI` 批量添加、本地落库 100% 一致、多台 `ENI` 批量改端口放行及四层监听器关联两个含不同 IP 同端口 `ENI` 目标组放行
- [ ] 6.3 [需测试环境前端联调] 结合前端已上线改造（`1069995598122618707`）回归验证编辑目标组（未绑定/已绑定监听器改端口、改权重）与批量添加 RS 入口，确认业务错误码与错误提示展示符合预期
