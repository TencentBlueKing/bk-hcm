# iac-flow-dual-mode-dispatch Specification

## Purpose

Execute 同步提交至 plan_running 后返回、后台异步驱动 Plan 等待/合成、plan_only/plan_and_apply 分流、Apply 提交与终态收口，以及 ExecuteReq.SpecID 契约补齐。

## Requirements

### Requirement: ExecuteReq 包含必填 SpecID 并校验完整入参
`orchestrator.ExecuteReq` SHALL 包含 `SpecID string`（JSON 标签 `spec_id`，校验规则 `required,lte=64`）以及既有的 `BkBizID`、`RepositoryID`、`SpecVersion`、`Mode`、`Blocks` 字段；`ExecuteReq.Validate()` SHALL 在结构体校验通过后校验 `Mode.Validate()`，任一必填项缺失或非法时拒绝执行且不产生任何数据库写入。

#### Scenario: 缺少 SpecID 时校验失败
- **WHEN** 调用 `Orchestrator.Execute(kt, req)` 且 `req.SpecID` 为空字符串
- **THEN** `Execute` SHALL 返回参数校验错误，且不调用 `IacRun.Create` 或任何下游 RPC

#### Scenario: 非法 RunMode 时校验失败
- **WHEN** 调用 `Orchestrator.Execute(kt, req)` 且 `req.Mode` 不属于 `plan_only` 或 `plan_and_apply`
- **THEN** `Execute` SHALL 返回参数校验错误，且不创建 `iac_run` 记录

### Requirement: Execute 同步创建 Run 并提交 Plan Flow 后交由 cron 状态机推进
`Orchestrator.Execute(kt, req)` SHALL 在同步阶段依次完成入参校验、加载仓库生效 `iac_state`、调用 `plan.BuildPlanGraph` 构建 Plan 图、创建初始 `phase = plan_building` 且携带已序列化 `plan_graph` 的 `iac_run`（过渡期由编排器创建并附 TODO，待上层负责创建 `iac_run` 后改为更新状态），以及调用 `PlanDispatcher.SubmitPlanFlow` 提交 Plan 阶段；同步提交成功后 SHALL 立即返回 `ExecuteResp{RunID, Phase}`，后续状态推进统一由 `pkg/cron` 周期任务驱动。

#### Scenario: 非空 Plan 图同步提交至 plan_running 后立即返回
- **WHEN** 传入合法的 `ExecuteReq` 且 `BuildPlanGraph` 产出至少 1 个 `PlanNode`
- **THEN** `Execute` SHALL 在返回前将 `iac_run` 推进至 `plan_running`（写入 `plan_flow_id` 与 `plan_task_mgmt_id`），不启动单 Run 独立轮询协程，直接返回 `&ExecuteResp{RunID: runID, Phase: enumor.RunPhasePlanRunning}`

#### Scenario: 空 Plan 图同步落盘后交由 cron 状态机收口
- **WHEN** 传入合法的 `ExecuteReq` 且 `BuildPlanGraph` 产出 0 个 `PlanNode`
- **THEN** `Execute` SHALL 通过 `SubmitPlanFlow` 落盘 `plan_graph = "[]"`（保持 `plan_building`，不创建 plan `task_management` 或 `async_flow`），直接返回 `&ExecuteResp{RunID: runID, Phase: enumor.RunPhasePlanBuilding}`，由 `pkg/cron` 周期推进任务完成后续收口

#### Scenario: Plan 建图遇到确定性错误时同步标记 failed
- **WHEN** `BuildPlanGraph` 返回确定性错误（如 `ErrMissingDependency` 或 `ErrGraphCycle`）
- **THEN** `Execute` SHALL 写入一条 `phase = failed` 且带脱敏 `reason` 的 `iac_run` 留痕（附 TODO 注释：后续待 `iac_run` 创建收口至上层后此处仅更新状态），并将错误返回给调用方

#### Scenario: 定时推进任务独立于请求上下文并透传租户信息
- **WHEN** `Execute` 返回后原 HTTP 请求上下文已结束，后续由 `pkg/cron` 推进该 `iac_run`
- **THEN** `pkg/cron` 推进任务 SHALL 使用独立的租户上下文 `tenantKt` 完成后续全部阶段流转，不依赖原始请求上下文且严格保持租户隔离

### Requirement: AsyncFlowTask 结果翻译与 PlanNode 无损还原
系统 SHALL 提供 `plan.TranslateTaskResults(tasks []coreasync.AsyncFlowTask) (map[string]plan.PlanTaskResult, error)` 将 `task-server` 任务列表翻译为 `SynthesizePlan` 所需的 `PlanTaskResult` 映射，并提供从 `plan_flow_id` 对应任务列表分页还原 `[]plan.PlanNode` 的能力。

#### Scenario: 成功任务翻译保留 HasDiff 三态与替换字段
- **WHEN** `AsyncFlowTask` 的 `State` 为 `enumor.TaskSuccess`，`Result` 包含 `has_diff`、`planned_state`、`replace_paths`、`triggered_by`、`unknown_paths`
- **THEN** 翻译产出的 `PlanTaskResult.Status` SHALL 为 `"Succeeded"`，`HasDiff` SHALL 严格区分 `nil`、`true`、`false`，且其余字段完整保留，键为 `task.ActionID`

#### Scenario: 非成功任务状态翻译后被合成阶段拒绝
- **WHEN** `AsyncFlowTask` 的 `State` 为 `enumor.TaskFailed` 或 `enumor.TaskCancel`
- **THEN** 翻译产出的 `PlanTaskResult.Status` SHALL 不等于 `"Succeeded"`，从而在 `SynthesizePlan` 中被拒绝

#### Scenario: Result JSON 非法时返回脱敏错误
- **WHEN** `AsyncFlowTask.Result` 为非法 JSON
- **THEN** `TranslateTaskResults` SHALL 返回仅包含 `action_id` 的脱敏错误，不泄露原始载荷内容

#### Scenario: 从 async_flow_task 无损还原 PlanNode
- **WHEN** `iac_run.plan_graph` 已在进入 `plan_running` 时被清空为 `"[]"`，系统按 `plan_flow_id` 分页查询 `task-server.ListTask`
- **THEN** 系统 SHALL 从每条任务的 `ActionID` 与 `Params`（`PlanNodeTaskParam`）还原完整 `[]plan.PlanNode`（含 `Block`、`Prior`、`DependOn`、`EffectiveCBD`），并按 `ActionID` 数值升序排列

### Requirement: Plan Flow 轮询等待、双模式分流与任务单协同
后台状态机在 `plan_running` 阶段 SHALL 轮询 `plan_flow_id` 直至终态，按终态结果与 `run.Mode` 推进 `iac_run` 并同步更新 plan `task_management.state`。

#### Scenario: Plan-only 模式合成成功完结且不触发 Apply（AC-401）
- **WHEN** `run.Mode == plan_only`，存在 `Create` 或 `Update` 动作，且 `plan_flow_id` 终态为 `FlowSuccess` 并通过 `SynthesizePlan` 校验
- **THEN** 系统 SHALL 将完整 `[]PlanRecord` 写入 `iac_run.plan_results`，将 `iac_run.phase` 更新为 `succeeded` 并将 `plan_task_mgmt_id` 对应任务单状态更新为 `success`；`apply_graph` 保持 `NULL`，`apply_flow_id` 与 `apply_task_mgmt_id` 保持空字符串

#### Scenario: Plan+Apply 模式下 Plan Flow 失败阻断 Apply（AC-402）
- **WHEN** `run.Mode == plan_and_apply` 且 `plan_flow_id` 终态为 `FlowFailed` 或 `FlowCancel`
- **THEN** 系统 SHALL 将 `iac_run.phase` 置为 `failed`（写入脱敏 `reason`），将 `plan_task_mgmt_id` 对应任务单状态置为 `failed`，不调用 `apply.BuildApplyGraph`，不创建 apply 任务单，`apply_flow_id` 保持空字符串

#### Scenario: prevent_destroy 阻断合成并同步失败任务单
- **WHEN** `plan_flow_id` 终态为 `FlowSuccess`，但 `SynthesizePlan` 返回 `ErrPreventDestroy`
- **THEN** 系统 SHALL 将 `iac_run.phase` 置为 `failed`（写入含 `block_id` 与 `action` 的脱敏 `reason`），同步将 `plan_task_mgmt_id` 对应任务单置为 `failed`，不进入 `apply_building`

#### Scenario: Plan+Apply 模式下 Plan 成功推进至 Apply 且全量 NoOp 跳过空 Apply Flow（AC-403）
- **WHEN** `run.Mode == plan_and_apply`，Plan 合成成功使所有实例动作均为 `NoOp` 且仓库无历史残留 `Deposed`
- **THEN** 系统 SHALL 落盘 `plan_results`、推进至 `apply_building` 并把 plan 任务单置为 `success`；随后 `BuildApplyGraph` 返回 0 个 `ApplyNode`，系统不调用 `CreateCustomFlow` 提交 Apply Flow，不创建 apply 任务单，将 `apply_graph` 落盘为 `"[]"` 且 `iac_run.phase` 直接更新为 `succeeded`

### Requirement: Apply Flow 轮询收口与失败现场保留
当 `plan_and_apply` 模式生成非空 Apply 图并提交 `apply_flow_id` 进入 `apply_running` 后，后台状态机 SHALL 轮询 `apply_flow_id` 直至终态，同步更新 apply `task_management.state` 与 `iac_run.phase`。

#### Scenario: Apply Flow 成功收口
- **WHEN** `apply_flow_id` 终态为 `FlowSuccess`
- **THEN** 系统 SHALL 将 `apply_task_mgmt_id` 对应任务单状态更新为 `success`，并将 `iac_run.phase` 更新为 `succeeded`

#### Scenario: Apply Flow 失败保留已变更 State 与残留 Deposed
- **WHEN** `apply_flow_id` 终态为 `FlowFailed` 或 `FlowCancel`
- **THEN** 系统 SHALL 将 `apply_task_mgmt_id` 对应任务单状态更新为 `failed`，将 `iac_run.phase` 更新为 `failed` 并写入脱敏 `reason`，且 SHALL NOT 回滚或删除任何已写入 `iac_state` 的 `Current` 或残留 `Deposed` 记录
