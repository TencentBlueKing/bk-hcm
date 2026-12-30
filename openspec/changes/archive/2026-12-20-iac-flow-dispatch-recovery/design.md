## Context

当前 `cmd/iac-server/logics/orchestrator` 已分阶段落地了以下子模块：
- **契约与存储**：`orchestrator.Interface`、`ExecuteReq`/`ExecuteResp` 已定义；`iac_run` 表（含 `spec_id`、`repo_id`、`mode`、`phase`、`plan_flow_id`、`apply_flow_id`、`plan_task_mgmt_id`、`apply_task_mgmt_id`、可空 JSON 列 `plan_graph`/`plan_results`/`apply_graph`、可空 `reason`）与 `data-service` `/iac_runs/*` CRUD 已落地；`pkg/iac/iacstate.StateManager` 已支持按仓库分页拉取生效状态及 `Deposed` 记录。
- **Plan 与 Apply 建图及提流**：`plan.BuildPlanGraph`、`plan.SynthesizePlan`、`plan.PlanDispatcher`（`SubmitPlanFlow` / `CompletePlan`）以及 `apply.BuildApplyGraph`、`apply.ApplyDispatcher`（`SubmitApplyFlow`）均已实现并共用 `common.FlowSubmitter` 的 9 步幂等提交流水线。

仍缺失的闭环包括：
1. `ExecuteReq` 缺少 `SpecID`，无法构造通过 `iac_run` 表 `InsertValidate` 的建行请求。
2. `orchestrator.Interface` 尚无具体实现，未串联「创建 `iac_run` → Plan 建图与提流 → 轮询终态 → 翻译 `AsyncFlowTask` 为 `PlanTaskResult` 并合成 → 按 `Mode` 分流 → Apply 建图与提流 → Apply 轮询收口 → 同步 `task_management` 状态」。
3. 缺少按设计文档 §11.4 六阶段列判据的进程重启幂等恢复扫描、多租户遍历、主节点守卫与进程内 `run_id` 去重。
4. `cmd/iac-server` 服务装配层尚未初始化 Orchestrator 与后台恢复协程。

需要特别注意现有代码的一个关键实现约束：`PlanDispatcher.SubmitPlanFlow` 与 `ApplyDispatcher.SubmitApplyFlow` 在推进至 `plan_running` / `apply_running` 时，会将 `iac_run.plan_graph` / `iac_run.apply_graph` 清空为 `"[]"`（完整 DAG 节点已持久化在 `async_flow_task.params` 中）。因此，在 `plan_running` 合成阶段与 `apply_building` 建图恢复阶段，不能假定 `iac_run.plan_graph` 仍存有完整 `[]PlanNode`，而必须支持从 `task-server` 的 `async_flow_task`（`ActionID` + `Params`）无损还原 `[]PlanNode`。

## Goals / Non-Goals

**Goals:**
- 补齐 `ExecuteReq.SpecID` 字段与校验，打通与 `iac_run` 存储模型的契约对齐。
- 实现 `orchestrator.Interface` 的双模式调度主链路（F-401）：
  - `Execute` 同步完成入参校验、创建 `iac_run`、加载 `iac_state`、构建 Plan 图并提交 Plan Flow（进入 `plan_running`；空 Plan 图落盘 `plan_graph="[]"`）后立即返回 `ExecuteResp{RunID, Phase}`，再由后台协程异步驱动直至终态。
  - 实现 `AsyncFlowTask` 到 `plan.PlanTaskResult` 的翻译层（消除 `plan/synthesize.go` 中的 `TODO`）以及从 `plan_flow_id` 对应任务列表无损还原 `[]plan.PlanNode` 的能力。
  - 实现 `plan_only` / `plan_and_apply` 分流、全量 `NoOp` 且无残留 `Deposed` 跳过空 Apply Flow，以及 `task_management` 终态同步。
- 实现六阶段检查点幂等恢复与后台扫描（F-402）：
  - 严格按 `iac_run.phase` 与数据库列判据恢复，已落盘图严禁重算，已提交 Flow 严禁重复创建。
  - 进程内按 `run_id` 去重防并发驱动，多副本通过 `sd.IsMaster()` 防重复扫描，多租户全链路透传独立 `tenantKt`。
  - 区分业务确定性失败与瞬时网络/RPC 失败：后者保持检查点不变并退避重试，不误标 `failed`。
- 保证全链路日志与 `iac_run.reason` 严格脱敏（白名单最小信息），满足 500 实例编排容量与 100 条中断记录 < 5s 接管验收标准。
- 将 Orchestrator 与恢复扫描协程接入 `cmd/iac-server` 服务生命周期（含优雅退出）。

**Non-Goals:**
- 不修改 Plan/Apply 内部建图算法与 Pass 1～4 逻辑（沿用 `plan.BuildPlanGraph`、`plan.SynthesizePlan`、`apply.BuildApplyGraph`）。
- 不实现 `task-server` 侧单节点插件执行器（`ActionIacPlanNode` / `ActionIacApplyNode`）。
- 不修改 `iac_run` / `iac_state` MySQL 表结构及 `data-service` CRUD 接口。
- 不在本变更中实现 `iac_spec.last_run_id` 回填与上层 HTTP 触发接口（归属下游 Spec 执行入口需求）。

## Decisions

### 1. `Execute` 同步/异步返回边界

- **决策**：`Execute(kt, req)` 同步完成以下前段工作后立即返回 `ExecuteResp{RunID, Phase}`，**不再为每个 `run_id` 单独启动常驻轮询协程**：
  1. 校验 `req`（含 `SpecID`、`Mode.Validate()`）。
  2. 调用 `StateManager.GetRepositoryStates(kt, req.RepositoryID, nil)` 加载生效状态。
  3. 调用 `plan.BuildPlanGraph(kt, req.Blocks, states)` 建图：
     - 若建图失败：调用 `IacRun.Create` 写入一条 `Phase = failed`（附脱敏 `reason`）的 `iac_run` 留痕并返回错误（**TODO**：`iac_run` 的初始创建归属上层，待上层接管 `iac_run` 建行后，此处仅更新已有 `iac_run` 状态为 `failed`）。
  4. 调用 `IacRun.Create` 创建 `iac_run`（`Phase = plan_building`，同时直接携带序列化后的 `PlanGraph`，从源头消除建行后 `plan_graph IS NULL` 的崩溃窗口；同样标注 **TODO**：待上层创建 `iac_run` 后改为更新 `plan_graph`）。
  5. 调用 `PlanDispatcher.SubmitPlanFlow(kt, runID, req.BkBizID, planNodes)`：
     - 非空图：落盘 `plan_graph` → 创建 plan `task_management` / `task_detail` → 创建并激活 `FlowIacPlan` → 推进 `iac_run` 为 `plan_running`，直接返回 `{RunID, Phase: plan_running}`。
     - 空图（`len(planNodes) == 0`）：`SubmitPlanFlow` 落盘 `plan_graph="[]"` 并保持 `plan_building`，直接返回 `{RunID, Phase: plan_building}`。
  6. 后续的 Plan 等待/合成、模式分流、Apply 建图提流与终态收口，全部交由 `iac-server` 注册在 `pkg/cron` 中的统一状态机推进任务按配置周期驱动。
- **理由**：调用方同步拿到确定性的 `run_id` 和初始执行态，且同步暴露确定性建图失败；同时把「正常异步推进」与「进程重启恢复」彻底合二为一，消除每 Run 一个长驻 goroutine、生命周期 `ctx` 维护与多套驱动路径的复杂度。
- **替代方案**：
  - 每条 `iac_run` 在 `Execute` 中单独启动阻塞轮询 goroutine（`waitFlowTerminal`）+ 独立恢复协程：两套驱动链路并存，需维护复杂退避/取消逻辑与 `inFlight` 竞态窗口，不如统一由项目自带 `pkg/cron` 驱动简洁可靠。
  - 同步阻塞至整次编排终态：长时云资源变更会导致 HTTP 超时与连接耗尽。

### 2. 统一非阻塞状态机 `ReconcileRun` 与 `PlanNode` 还原源

- **决策**：采用类似 `account-server` 控制器的「单次非阻塞推进 + `pkg/cron` 周期调度」模型。`ReconcileRun(kt, run)` 每次被 cron 扫描调度时，按 `(phase, plan_graph, plan_flow_id, plan_results, apply_graph, apply_flow_id)` 执行推进：对于无需等待外部 Flow 的阶段转换（如 `plan_running(FlowSuccess)` → 合成落盘 `plan_results` → `apply_building` → `SubmitApplyFlow` 进入 `apply_running`）可在同一次调度内连续推进；一旦需要等待 `plan_flow_id` / `apply_flow_id` 执行完毕（非终态）则立即返回，交由 `pkg/cron` 下一拍继续检查。
- **关键处理——`[]plan.PlanNode` 还原**：
  - 由于 `PlanDispatcher.SubmitPlanFlow` 进入 `plan_running` 时会将 `iac_run.plan_graph` 清空为 `"[]"`，数据库 `iac_run.plan_graph` 不再包含完整节点。
  - 在 `plan_running` 合成及 `apply_building` 建图时：当 `run.PlanFlowID != ""`，分页调用 `task-server.ListTask(flow_id = run.PlanFlowID)`（使用 `core.NewDefaultBasePage()` 循环翻页），将每条 `AsyncFlowTask` 的 `ActionID` 与 `Params`（反序列化为 `plan.PlanNodeTaskParam`）还原为 `plan.PlanNode`，按 `ActionID` 数值升序排序；若 `run.PlanFlowID == ""`（空 Plan 图场景），则 `planNodes` 为空切片。
- **理由**：零改动兼容已落地的 `plan/flow.go` 清空快照策略（避免大 JSON 长期占表），且无进程内内存缓存依赖，主节点切换或重启后行为 100% 一致。
- **替代方案**：改动 `plan/flow.go` 保留 `plan_graph` 不清空——会违背既有 `iac-plan-graph-synthesize` 规格并增大 500 实例场景下的行存储体积。

### 3. `AsyncFlowTask` 到 `plan.PlanTaskResult` 的翻译层

- **决策**：在 `cmd/iac-server/logics/orchestrator/plan/` 新增 `TranslateTaskResults(tasks []coreasync.AsyncFlowTask) (map[string]PlanTaskResult, error)`（并移除 `synthesize.go` 中对应 `TODO`）：
  - 以 `task.ActionID` 为键映射每个节点的 `PlanTaskResult`。
  - 状态映射：`enumor.TaskSuccess` → `"Succeeded"`；其余状态（`TaskFailed` / `TaskCancel` / `TaskRunning` 等）原样转为字符串，交由 `SynthesizePlan` 统一校验拒绝。
  - 载荷解析：当 `task.Result` 非空且非 `"null"` 时，反序列化为匿名载荷结构体（含 `HasDiff *bool`、`PlannedState map[string]any`、`ReplacePaths []string`、`TriggeredBy []string`、`UnknownPaths []string`），保留 `HasDiff` 的三态指针语义；反序列化失败时仅返回包含 `action_id` 的脱敏错误。
- **理由**：与 `plan.PlanTaskResult` 现有定义及 `SynthesizePlan` 契约完全契合，且对 `task-server` 未来落地 `ActionIacPlanNode` 的输出结构保持清晰解耦。

### 4. 编排层与 HCL 解析层的清晰边界（`plan_building && plan_graph IS NULL` 收敛策略）

- **决策**：`orchestrator` 只接收上层已解析完成的 `ExecuteReq.Blocks`，**严禁**反向读取 `iac_spec_node` 或调用 `iacparser`；恢复扫描若遇到异常/历史残留的 `plan_building && plan_graph IS NULL` 记录，直接将该 `iac_run` 收敛标记为 `failed`（写入脱敏原因，如 `stage=plan run_id=<id> interrupted before plan_graph persisted`），不触发任何 Flow 创建或重建动作。
- **理由**：
  1. `Execute` 在同步阶段完成建图并落盘 `plan_graph` 后才返回成功响应；若在 `plan_graph` 落盘前进程崩溃，上层调用方收到的是请求失败而非成功受理，本就应由上层决定是否重试，编排层擅自复活会引发与上层重试的并发双跑风险。
  2. `iacparser.Parse` 依赖上层传入的外部变量 `Vars` 与指定 `spec_version` 快照，而 `iac_run` 未持久化 `Vars`、`iac_spec_node` 亦无版本快照，编排层自行重解析既越界又不可靠。
  3. 明确分层契约：上层负责 Spec 读取、变量注入、HCL 解析及后续 `iac_run` 建行，编排层专注基于 `Blocks` 与 `iac_state` 的 DAG 编排与状态推进。

### 5. 六阶段列判据非阻塞状态机推进

- **决策**：使用统一辅助 `isJSONNullOrEmpty(raw json.RawMessage) bool` 判断 DB JSON 列是否为 `NULL`/空（`len(trimmed) == 0 || string(trimmed) == "null"`），区分 `NULL` 与已落盘空数组 `"[]"`：
  1. `plan_building && isJSONNullOrEmpty(run.PlanGraph)` → 同步受理未落盘即中断的孤儿记录，直接将 `iac_run.phase` 收敛为 `failed` 并写入脱敏 `reason`（不调用 `iacparser`，不创建 Flow），交由上层处理。
  2. `plan_building && !isJSONNullOrEmpty(run.PlanGraph) && run.PlanFlowID == ""` → 反序列化 `run.PlanGraph`（**不重算** `BuildPlanGraph`）；若节点数为 0，执行 `CompletePlan` 并同步推进（若 `plan_and_apply` 继续推进至 `apply_building`）；若节点数 > 0，直接 `SubmitPlanFlow`（内部自动清理残留 `plan_task_mgmt_id`）。
  3. `plan_running && run.PlanFlowID != ""` → 单次查询 `GetFlow(run.PlanFlowID)`：
     - `FlowInit`：调用公共辅助 `common.UpdateFlowInitToPending(kt, taskCli, flowID, true)` 补调一次 CAS `FlowInit -> FlowPending`（`errf.RecordNotUpdate` 视为已推进忽略），本次返回等待下一拍。
     - `FlowPending` / `FlowScheduled` / `FlowRunning`：本次直接返回等待下一拍（**绝不重复提交**）。
     - `FlowFailed` / `FlowCancel`：生成精简脱敏原因 `stage=plan run_id=<id> flow_id=<id> state=<state>`（不额外分页拉取任务列表），同步更新 `plan_task_mgmt_id` 为 `failed`、更新 `iac_run` 为 `failed` + 脱敏 `reason`，终止（不创建 apply 任务单）。
     - `FlowSuccess`：若 `plan_results` 为空/NULL，分页拉取 `ListTask(plan_flow_id)` 还原 `planNodes` 与 `planResults`，拉取 `states`，调用 `PlanDispatcher.CompletePlan`；合成失败（含 `ErrPreventDestroy`）时同步置 `plan_task_mgmt_id` 为 `failed` 并终止；合成成功时置 `plan_task_mgmt_id` 为 `success`，若 `plan_only` 结束，若 `plan_and_apply` 继续推进至 `apply_building`。
  4. `apply_building && apply_graph IS NULL` → 反序列化 `run.PlanResults`，还原 `planNodes`，加载最新 `states`，调用 `apply.BuildApplyGraph` → `ApplyDispatcher.SubmitApplyFlow`（0 节点时 `SubmitApplyFlow` 单次写入 `apply_graph="[]"` + `phase="succeeded"` 直接完结）。
  5. `apply_building && apply_graph IS NOT NULL && run.ApplyFlowID == ""` → 反序列化 `run.ApplyGraph`（**严禁重算** `BuildApplyGraph`），直接调用 `ApplyDispatcher.SubmitApplyFlow`（自动处理 0 节点与残留 `apply_task_mgmt_id`）。
  6. `apply_running && run.ApplyFlowID != ""` → 单次查询 `GetFlow(run.ApplyFlowID)`：
     - `FlowInit`：调用 `common.UpdateFlowInitToPending(kt, taskCli, flowID, true)` 补调一次 CAS `FlowInit -> FlowPending`，等待下一拍。
     - 未终态：直接返回等待下一拍，**绝不重复提交**。
     - `FlowSuccess`：置 `apply_task_mgmt_id` 为 `success`，更新 `iac_run.phase = succeeded`。
     - `FlowFailed` / `FlowCancel`：生成精简脱敏原因 `stage=apply run_id=<id> flow_id=<id> state=<state>`，置 `apply_task_mgmt_id` 为 `failed`，更新 `iac_run.phase = failed` + 脱敏 `reason`，**绝不回滚或改写 `iac_state`**。
- **理由**：清晰划分同步失败边界与异步幂等恢复边界，复用 `common.UpdateFlowInitToPending` 消除重复代码，避免孤儿记录幽灵复活，并覆盖 `FlowSubmitter` 在 step 8→9 之间崩溃留下 `FlowInit` 的极端缝隙。

### 6. 错误分类、瞬时重试与脱敏策略

- **决策**：
  - **瞬时错误 vs 确定性业务错误**：单拍 `ReconcileRun` 中遇到的所有 RPC 瞬时错误（`IacRun.List/Update`、`IacState.List`、`TaskManagement.Update`、`GetFlow`、`ListTask`、`UpdateCustomFlowState` 网络超时、连接失败或服务端 5xx）直接保持 DB 检查点不变、记录脱敏告警日志并结束本条本拍推进，由 `pkg/cron` 下一拍天然重试；**只有**建图/合成确定性错误（`ErrMissingDependency`、`ErrGraphCycle`、`ErrPreventDestroy`、`ErrInvalidParam` 等）与 Flow 终态失败（`FlowFailed` / `FlowCancel`）才将 `iac_run` 标记为 `failed`。
  - **严格脱敏**：
    - 已知哨兵错误（`ErrMissingDependency`、`ErrGraphCycle`、`ErrPreventDestroy`、`ErrInvalidParam`）保留其已脱敏的固定格式字符串（仅含 `block_id` / `op` / `action`）。
    - Flow 失败仅拼装 `stage=%s run_id=%s flow_id=%s state=%s`（不拉取亦不拼接 `AsyncFlowTask.Reason.Message` 或全量失败节点列表，既彻底阻断敏感信息泄露，也避免 500 节点级联失败导致 `reason` 过长或产生额外全量分页 RPC；具体失败节点通过 `flow_id` / `task_mgmt_id` 在任务中心定位）。
    - JSON 编解码或未知内部错误仅记录错误类型与 `run_id` / `action_id`，不打印节点 `Block.Config`、`Prior.State`、`Prior.Private` 或 `PlannedState`。

### 7. 配置化接入 `pkg/cron`、主节点守卫、多租户与并发控制

- **决策**：
  - **统一配置**：在 `pkg/cc/types.go` 定义 `IacOrchestratorConfig`（`WatchIntervalSec` 默认 `2`、`MaxConcurrency` 默认 `64`），挂载到 `pkg/cc/service.go` 的 `IacServerSetting.Orchestrator` 并加入 `cmd/iac-server/etc/iac_server.yaml`。
  - **`pkg/cron` 任务注册与服务生命周期**：参照 `cmd/task-server/service/service.go` 与 `cmd/task-server/task/async_flow_and_task_cleanup.go`：
    - 在 `cmd/iac-server/service/service.go` 初始化 `cron.Init(context.Background(), metrics.Register())` 并注册编排巡检 cron 任务，在 `shutdown.AddNotifier()` 中调用 `cron.Stop()` 优雅停机；
    - `cmd/iac-server/service/capability/capability.go` 增加 `Orchestrator orchestrator.Interface`；
    - cron 任务实现 `croncore.Task` 接口：`Next()` 返回 `time.Now().Add(time.Duration(watchIntervalSec) * time.Second)`，`Do(kt)` 检查 `sd != nil && !sd.IsMaster()` 时跳过，主节点上拉取启用租户（关闭多租户时仅扫描 `constant.DefaultTenantID`），为每个租户创建独立 `tenantKt`，分页查 `phase IN [plan_building, plan_running, apply_building, apply_running]`，通过有界并发池（上限 `MaxConcurrency`）并发调用 `AdvanceRun`（配合 `inFlight` 防止手工触发与定时拍并发处理同一 `run_id`）。
    - 由于每条非终态记录在本拍内只做非阻塞检查/单次推进，100 条中断记录的扫描与接管推进总耗时远低于 5s（AC-P402）。

## Risks / Trade-offs

- **[风险] 过渡期 `iac_run` 创建仍在 `Orchestrator.Execute` 内完成，与最终「上层创建 `iac_run`、编排层仅更新状态」的职责划分存在短期差异** → **缓解**：在 `Execute` 建行与建图失败留痕处显式标注 `TODO`，且同步阶段先 `BuildPlanGraph` 再带 `PlanGraph` 创建 `iac_run`；待上层接入后仅需将 `ExecuteReq` 扩展为传入既有 `RunID` 并将 `Create` 替换为 `Update`，状态机核心逻辑零改动。
- **[风险] `pkg/cron` 周期推进引入最多 1 个 `WatchIntervalSec`（默认 2s）的终态感知延迟** → **缓解**：对云资源 Plan/Apply 编排来说秒级感知完全可接受，且在单拍内对无需等待 Flow 的连续阶段（如 `plan_running(FlowSuccess)` → `apply_building` → `apply_running`）一步推进到位，不产生多拍累积延迟。
- **[风险] `FlowFailed` 时不把 `AsyncFlowTask.Reason.Message` 写入 `iac_run.reason` 可能减少一线排障的细粒度信息** → **缓解**：`iac_run.reason` 写入结构化定位标识（`stage`、`run_id`、`flow_id`、`state`），运维人员可通过 `flow_id` / `task_mgmt_id` 在任务中心定向排查具体失败节点，同时避免大 Flow 失败时的额外全量分页与敏感信息泄露（AC-S402）。
- **[风险] 多副本主节点切换瞬间，旧主仍在执行的一拍 `Do` 与新主扫描可能短时间同时处理同一 `run_id`** → **缓解**：① `GetFlow` 检查完全只读幂等；② `FlowSubmitter` 通过 `loadRun` 阶段检查 + `IsInitState` + `common.UpdateFlowInitToPending` 守住防重提边界；③ `CompletePlan` / 终态更新均基于确定性结果幂等写入。
- **[风险] 500 实例编排时 `ListTask` 默认分页（`DefaultMaxPageLimit = 500`）若超过单页或刚好踩边界导致漏读任务** → **缓解**：所有 `ListTask` / `IacRun.List` 均复用 `core.NewDefaultBasePage()` 循环翻页（`req.Page.Start += uint32(len(resp.Details))` 直至返回条数 `< Limit`），并在 500 实例集成测试中显式验证。
