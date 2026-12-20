# iac-flow-checkpoint-recovery Specification

## Purpose

按 iac_run.phase 与落库列判据的六阶段幂等恢复、进程内 run_id 去重接管、脱敏日志与容量/恢复性能验收。

## Requirements

### Requirement: 按六阶段数据库列判据执行幂等中断恢复
系统 SHALL 提供恢复驱动能力，按 `iac_run.phase` 与数据库已落盘列判据精确分发恢复动作，确保不重复创建已提交的 Flow，且不基于已变更 `iac_state` 重算已落盘的图快照。

#### Scenario: plan_building 且 plan_graph 为 NULL 时直接收敛为 failed
- **WHEN** 扫描到 `iac_run` 处于 `plan_building` 且 `plan_graph` 为 `NULL`（同步建图落盘前中断的孤儿记录）
- **THEN** 系统 SHALL 直接将该 `iac_run.phase` 收敛更新为 `failed` 并写入脱敏 `reason`，SHALL NOT 读取 `iac_spec_node`、调用 `iacparser` 或创建任何 Flow，由上层决定是否重新触发

#### Scenario: plan_building 且 plan_graph 非空、plan_flow_id 为空时复用已落盘图提交
- **WHEN** 扫描到 `iac_run` 处于 `plan_building`、`plan_graph` 非 `NULL` 且 `plan_flow_id == ""`
- **THEN** 系统 SHALL 直接反序列化 `plan_graph`（不重算 `BuildPlanGraph`）；若节点非空则直接调用 `SubmitPlanFlow`（自动清理残留 `plan_task_mgmt_id`），若为空数组 `"[]"` 则直接执行 `CompletePlan` 推进

#### Scenario: plan_running 且 plan_flow_id 非空时按 Flow 状态单步推进或补合成
- **WHEN** `pkg/cron` 推进任务扫描到 `iac_run` 处于 `plan_running` 且 `plan_flow_id != ""`
- **THEN** 若 Flow 为 `FlowInit` SHALL 调用 `common.UpdateFlowInitToPending` 补做 CAS `FlowInit -> FlowPending` 后等待下一拍；若未终态 SHALL 直接返回等待下一拍而不重复创建 Flow；若 `FlowSuccess` 且 `plan_results` 为 `NULL` SHALL 从任务结果合成并落盘后按 `Mode` 推进；若 `FlowFailed`/`FlowCancel` SHALL 置 `iac_run` 与 plan 任务单为 `failed`

#### Scenario: apply_building 且 apply_graph 为 NULL 时按已落库结果建图
- **WHEN** 扫描到 `iac_run` 处于 `apply_building` 且 `apply_graph` 为 `NULL`
- **THEN** 系统 SHALL 读取已落盘 `plan_results`、从 `plan_flow_id` 还原 `PlanNodes`（空 Plan 图时为空切片）并加载当前 `iac_state`（含历史 `Deposed`），调用 `BuildApplyGraph` 与 `SubmitApplyFlow` 推进

#### Scenario: apply_building 且 apply_graph 非空、apply_flow_id 为空时直接提交严禁重算（AC-405）
- **WHEN** 扫描到 `iac_run` 处于 `apply_building`、`apply_graph` 非 `NULL` 且 `apply_flow_id == ""`
- **THEN** 系统 SHALL 直接反序列化已落库 `apply_graph` 调用 `SubmitApplyFlow` 提交 1 次 Apply Flow，SHALL NOT 调用 `BuildApplyGraph` 重算成图

#### Scenario: apply_running 且 apply_flow_id 非空时直接续等既有 Flow（AC-404）
- **WHEN** 扫描到 `iac_run` 处于 `apply_running` 且 `apply_flow_id == "flow-100"`
- **THEN** 系统 SHALL 单次查询 `"flow-100"` 状态（若为 `FlowInit` 先补 CAS `FlowInit -> FlowPending`，未终态等待下一拍，终态则收口），期间新增 `CreateCustomFlow` 调用次数 MUST 为 `0`

### Requirement: 进程内去重、多副本主节点守卫与多租户隔离
基于 `pkg/cron` 的推进任务 SHALL 保证同一进程内不重复并发处理同一 `run_id`，多副本部署下仅主节点执行，且全链路严格隔离租户与业务数据。

#### Scenario: 进程内运行去重防止并发接管同一 run_id
- **WHEN** 某条 `run_id` 正被并发触发的推进操作处理中，再次扫描或手工触发读到同一 `run_id`
- **THEN** 系统 SHALL 通过进程内 `inFlight` 去重锁跳过该 `run_id`，直至当前推进完成释放锁

#### Scenario: 非主节点跳过定时推进扫描
- **WHEN** 服务发现状态 `sd.IsMaster()` 返回 `false`
- **THEN** `pkg/cron` 推进任务 SHALL 跳过本轮扫描，不查询 `iac_run` 也不发起任何推进动作

#### Scenario: 多租户独立隔离执行与恢复（AC-S401）
- **WHEN** 租户 `T1/biz=100` 与 `T2/biz=200` 同时存在同名 `block_id` 的状态与非终态运行记录
- **THEN** 系统 SHALL 为每个租户构造独立 `tenantKt` 执行编排与推进，读写操作严格限定在各自租户与仓库作用域内，跨租户数据零变更、零泄露

### Requirement: 瞬时依赖错误保持检查点并由 cron 下一拍重试
当推进或恢复过程中遇到 `data-service` 或 `task-server` 瞬时网络超时、连接错误等非业务失败时，系统 SHALL 保护当前持久化检查点不被误判为终态失败。

#### Scenario: 推进或更新遇到瞬时网络超时不误标 failed
- **WHEN** 处于 `plan_running` 或 `apply_running` 推进期间，`GetFlow` 或 `IacRun.List` 返回瞬时网络超时错误
- **THEN** 系统 SHALL 记录脱敏告警日志并结束本条本拍推进，保持 `iac_run.phase` 及已落盘字段不变，由 `pkg/cron` 下一拍自动重试

### Requirement: 全链路日志与 iac_run.reason 严格脱敏（AC-S402）
编排与推进过程中的所有日志输出与 `iac_run.reason` 持久化内容 SHALL 遵循最小信息白名单原则，严禁包含 `Prior.Private`、资源 `State`、敏感配置明文或未脱敏的插件原始报错文本。

#### Scenario: 敏感载荷注入时日志与 reason 零泄露
- **WHEN** `Prior.Private`、`Prior.State` 或模拟任务失败消息中注入敏感标记 `"SECRET_TOKEN_MOCK_9981"`，触发正常编排、`ErrPreventDestroy` 以及 Flow 失败路径
- **THEN** 捕获的全部日志输出与持久化写入的 `iac_run.reason` 中匹配 `"SECRET_TOKEN_MOCK_9981"` 的次数 MUST 为 `0`，且 `iac_run.reason` 仅包含 `run_id`、`stage`、`flow_id`、`block_id`、`state`、动作或错误类型等安全定位信息

### Requirement: 容量与恢复接管性能达标
编排主链路与恢复接管机制 SHALL 满足单次大规模拓扑容量与批量中断快速恢复性能约束。

#### Scenario: 500 实例混合拓扑端到端编排成功（AC-P401）
- **WHEN** 构造包含 500 个受管实例（涵盖新建、更新、CBD 重建、孤儿删除与依赖改绑）的输入运行端到端集成测试 `TestOrchestrate500Instances`
- **THEN** 两阶段建图、分页任务拉取与双阶段 Flow 调度 SHALL 100% 顺利收敛至 `succeeded`，无 OOM、无数据竞争且无分页漏读

#### Scenario: 100 条非终态记录恢复扫描接管耗时小于 5 秒（AC-P402）
- **WHEN** 预置 100 条分布于 `plan_building`、`plan_running`、`apply_building`、`apply_running` 四个非终态阶段的 `iac_run` 记录并触发 `RecoverOnce`
- **THEN** 扫描并接管全部 100 条记录进入对应恢复分支的总耗时 MUST 小于 `5s`
