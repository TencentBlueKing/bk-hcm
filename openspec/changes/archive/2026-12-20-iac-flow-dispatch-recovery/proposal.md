## Why

Plan/Apply 建图、动作合成、`FlowSubmitter` 与 `iac_run` 持久化已分别落地，但 `orchestrator.Interface.Execute` 仍无具体实现，也缺少对已提交 `async_flow` 的终态轮询、`plan_only` / `plan_and_apply` 模式分流，以及按设计文档 §11.4 六阶段列判据的进程重启幂等恢复。调用方无法端到端触发一次编排，`iac-server` 滚动重启时也存在重复提交 Flow 或基于已变更 `iac_state` 错误重算 Apply 图的风险。本变更补齐双模式调度主链路与中断幂等恢复闭环。

## What Changes

- 实现 `Orchestrator.Execute` 同步路径：校验入参后加载 `iac_state` 并构建 Plan 图，带 `plan_graph` 创建 `iac_run`（`phase=plan_building`；若建图失败则写入 `phase=failed` 的 `iac_run` 留痕并附 TODO 注释——后续待 `iac_run` 创建收口至上层后此处仅更新状态），再通过既有 `PlanDispatcher.SubmitPlanFlow` 提交至 `plan_running`（空 Plan 图落盘 `plan_graph="[]"` 保持 `plan_building`）后立即返回 `ExecuteResp{RunID, Phase}`；后续阶段推进与中断恢复统一由 `pkg/cron` 周期任务驱动至终态。
- **BREAKING（编排内部契约）**：`ExecuteReq` 补充必填 `SpecID`，与 `iac_run.spec_id` 及调用方 Spec 版本选择对齐（当前 `ExecuteReq` 仅有 `RepositoryID`/`SpecVersion`，无法写入已落地的 `iac_run` 表校验）。
- 新增 `pkg/cc` 编排器配置 `IacOrchestratorConfig`（`watchIntervalSec` / `maxConcurrency`）及 `cmd/iac-server/etc/iac_server.yaml` 对应配置段。
- 实现基于 `pkg/cron` 的统一非阻塞状态机推进与幂等恢复（F-401 & F-402 合一）：注册常驻 `pkg/cron` 任务周期扫描非终态 `iac_run`，按数据库列判据单步推进：
  - 对同步落盘前中断残留的 `plan_building && plan_graph IS NULL` 孤儿记录直接收敛标为 `failed` 交由上层处理（编排层不反向依赖 `iac_spec_node` / `iacparser`）；
  - `plan_running` / `apply_running` 单次查询 `GetFlow`（`FlowInit` 通过 `common.UpdateFlowInitToPending` CAS 补推，未终态直接返回等待下一拍，终态收口并同步 `task_management` 状态）；
  - `plan_only` / `plan_and_apply` 分流、全 `NoOp` 无残留 `Deposed` 跳过空 Apply Flow，以及 `apply_building` 已落盘 `apply_graph` 严禁重算；
  - 主节点守卫（`sd.IsMaster()`）、多租户隔离、进程内 `inFlight` 去重与有界并发池，瞬时依赖超时保持检查点不变等待下一拍自动重试。
- 将 Orchestrator 与 `pkg/cron` 调度接入 `iac-server` service 与 capability（复用 `cron.Init` / `cron.Register` / `cron.Stop` 优雅停机与指标），补齐日志与 `reason` 脱敏及容量/恢复/隔离/安全验证用例。
- 不实现 Plan/Apply 图算法与 `task-server` 节点执行器（`ActionIacPlan` / `ActionIacApply`）；不改动 `iac_run` / `iac_state` 表结构与 `data-service` CRUD。

## Capabilities

### New Capabilities
- `iac-flow-dual-mode-dispatch`: `Execute` 同步提交至 `plan_running` 后返回、后台异步驱动 Plan 等待/合成、`plan_only`/`plan_and_apply` 分流、Apply 提交与终态收口，以及 `ExecuteReq.SpecID` 契约补齐。
- `iac-flow-checkpoint-recovery`: 按 `iac_run.phase` 与落库列判据的六阶段幂等恢复、进程内 `run_id` 去重接管、脱敏日志与容量/恢复性能验收。

### Modified Capabilities
<!-- 无已归档基线 spec 需要变更；既有 `openspec/specs/` 中尚无双模式调度或检查点恢复的基线要求 -->

## Impact

- **代码**：
  - `cmd/iac-server/logics/orchestrator/`：实现 `Execute`、异步驱动与恢复分发；扩展 `ExecuteReq`（`SpecID`）；必要时补充 Plan 结果转换与等待/轮询辅助。
  - `cmd/iac-server` 服务装配：将 Orchestrator 接入 capability，注册启动期/定时恢复扫描。
  - 复用既有 `plan.PlanDispatcher`、`apply.ApplyDispatcher`、`common.FlowSubmitter`、`IacRunClient`、`iacstate.StateManager`、`task-server` Flow/Task 查询客户端。
- **依赖**：依赖已落地的 `iac-run-storage`、`iac-plan-graph-synthesize`、`iac-apply-graph`；不引入新外部图论库。
- **消费方**：后续 Spec 执行记录回填、任务中心展示与 `.tfstate` 导入非终态校验可依赖稳定的 `iac_run` 阶段推进；`task-server` 节点执行器子需求仍独立交付。
- **不改动**：Plan/Apply 建图算法、`data-service` `iac_runs` CRUD、数据库迁移脚本、北向插件协议。
