# tcloud-target-group-create-and-l4-uniqueness Specification

## Purpose

规定腾讯云四层（TCP/UDP）监听器创建并关联目标组时的全局 RS 唯一性校验规则，按 `(ip, port)` 分批分页判重，兼容跨域 2.0 `ENI`。

## Requirements

### Requirement: 四层监听器创建全局唯一性校验按 `(ip, port)` 兼容跨域 2.0 ENI
系统 SHALL 在创建腾讯云四层（TCP/UDP）监听器并关联目标组时（`checkLayerFourGlobalUniqueTarget`），使用 `(ip, port)`（`targetIPPortKey`）作为全局唯一键校验待关联目标组与同一负载均衡、同一协议下已绑定四层监听器的所有目标组之间是否存在重复 RS：
- 唯一键 MUST 由 `cloud_inst_id:port` 调整为 `(ip, port)`（与 `load_balancer_target` 唯一索引完全对齐）。
- 查询涉及的目标组 RS 时，系统 MUST 先对 `targetGroupIDs` 去重并按单次 500 上限分批，再通过循环分页（`listAllTargetsByFilter`，单页上限 500）拉取全部 RS，避免超 500 条时发生截断漏判。
- 发生冲突时，系统 MUST 前置拦截并返回 `errf.RecordDuplicated`，报错信息明确包含 `req.TargetGroupID`、冲突主机 `IP`（`tgItem.IP`）、`CloudInstID` 与 `Port`。

#### Scenario: 跨域 2.0 ENI 不同 IP 同端口跨目标组创建四层监听器放行
- **WHEN** 同一负载均衡下已存在 TCP 监听器绑定目标组 `TG-1`（含 ENI `cloud_inst_id=""`, `ip="10.0.0.1"`, `port=80`），现创建新 TCP 监听器并关联目标组 `TG-2`（含 ENI `cloud_inst_id=""`, `ip="10.0.0.2"`, `port=80`）
- **THEN** 系统 SHALL 通过四层全局唯一性校验，不再因空 `cloud_inst_id` 误报重复

#### Scenario: 四层监听器同协议下相同 `(ip, port)` 跨目标组绑定被拦截
- **WHEN** 同一负载均衡下已存在 TCP 监听器绑定目标组 `TG-1`（含 `ip="10.0.0.1"`, `port=80`，即使位于第 501 条之后）并关联新 TCP 监听器目标组 `TG-3`（含 `ip="10.0.0.1"`, `port=80`，无论 CVM 或 ENI）
- **THEN** 系统 MUST 前置返回 `errf.RecordDuplicated`，错误消息明确包含 `req.TargetGroupID`、`10.0.0.1`、`CloudInstID` 与端口 `80`
