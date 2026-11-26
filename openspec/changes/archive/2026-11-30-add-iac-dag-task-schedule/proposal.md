## Why

在 HCM IaC 能力体系中，一次完整的 HCL 变更执行解耦为语法解析（`pkg/iacparser`）、DAG 编排建图（`iac-server`）、DAG 节点任务调度与产物管理（`task-server` + `pkg/async`）与插件北向执行（`hc-service`）四个环节。目前 `pkg/iacparser` 阶段一/阶段二引擎、`pkg/iac/iacstate.StateManager` 持久化状态管理器及 `hc-service` 北向客户端均已在当前分支就绪，但 `task-server` 尚缺少 IaC Plan/Apply 节点执行器、跨节点中间产物传递与 `PendingExprs` 阶段二求值联动、长周期异步插件任务的非阻塞挂起轮询与取消撤单能力、Apply 状态写回与部分落地挽回以及特殊 `lifecycle` 处理，导致 `iac-server` 编排出的 Plan Flow 与 Apply Flow 无法完成自动化调度闭环。亟需在 `task-server` 与 `pkg/async` 中补齐完整的 DAG 节点调度与产物管理能力。

## What Changes

### 本期包含（In Scope）

1. **IaC 公共枚举、常量、跨服务共享契约 DTO 与基础工具扩展**：
   - 在 `pkg/criteria/enumor` 注册 `ActionIaCPlanNode`（`"iac_plan_node"`）、`ActionIaCApplyNode`（`"iac_apply_node"`）、`FlowIaCPlan`（`"iac_plan"`）、`FlowIaCApply`（`"iac_apply"`）、`ApplyOpType`（`apply`/`destroy`/`forget`）及 `PlanTaskStatus`（`Succeeded`/`Failed`）和各自 `Validate()` 校验；在 `pkg/criteria/constant/iac.go` 定义 `IaCIgnoreChangesAll`（`"all"`）及异步调度默认常量（`DefaultIaCAsyncInitialPollIntervalSec = 10`、`DefaultIaCAsyncCancelGracePeriodSec = 30`、`DefaultIaCAsyncCancelGracePollIntervalSec = 1`）。
   - 在 `pkg/api/task-server/iac.go` 定义跨服务共享 DTO：`PlanNodeTaskParam`、`PlanTaskResult`（`Status enumor.PlanTaskStatus`、`HasDiff *bool`）、`ApplyNodeTaskParam`（以 `repository_id` 标识仓库隔离键）及 `ApplyTaskResult`（仅包含 `apply_id`），直接复用 `pkg/iac/iacstate.StateObject`，并实现 `task-server` 侧最小防呆校验（必填字段、枚举值、`apply` 时 `block` 必填、CBD `#apply` 时 `prior == nil`、`destroy` 时 `prior` 必填，不重复校验 `hc-service` 北向规则，统一返回 `errf.InvalidParameter`）。
   - 在 `pkg/iacparser/address.go` 导出既有地址解析能力（`ParsedAddress`、`ParseAddress`、`StripImportSegment`）供节点调度复用；在 `pkg/iacparser/block_decomposer.go` 统一使用 `constant.IaCIgnoreChangesAll`；在 `pkg/tools/maps/maps.go` 新增 `DeepCopyMap` 与 `DeepCopyAny`（保留 `nil` 与空切片/空 map 语义）并供 `pkg/iacparser/cty_conv.go` 及 IaC Action 复用。
2. **`pkg/async` 通用异步任务框架非阻塞挂起与取消回调扩展**：
   - 在 `pkg/async/action/action.go` 新增可选扩展契约 `HoldResult{Checkpoint, After}`、`CancelTask{FlowID, TaskID, Params, Result}` 与 `CancelAction`（`Cancel(kt *kit.Kit, task CancelTask) error`）；在 `pkg/async/action/run/execute_kit.go` 扩展 `ExecuteKit` 任务元数据读取能力（`FlowID()`、`TaskID()`、`PrevResult()`）及 `TaskMeta` / `NewExecuteContextWithMeta`，保持原 `NewExecuteContext` 对存量非 IaC Action 100% 向后兼容。
   - 扩展 `pkg/async/consumer`（`task.go`、`types.go`、`executor.go`、`task_tree.go`、`watch_dog.go`）：识别 `*action.HoldResult` 后校验上下文未取消、兜底 `After <= 0` 为 `DefaultHoldDelay`（`10s`）、持久化检查点并置回 `TaskPending` 刷新 DB `updated_at`（跳过 `TimeWindow` 与 `TaskSuccess` 指标，避免 `WatchDog` 误杀）；`workerDo` 退出时统一经 `finishWorkerTask` 先清理 `cancelMap` 再释放 Worker 并通过 `holdMu`/`holdClosed`/`holdTimers` 管理延迟重入定时器；`TaskTree.GetNextExecutableTaskNodes` 允许 `TaskPending` 重放，进程重启自动携带 DB `result` 检查点恢复；`CancelFlow` 分页拉取全部任务、先经 `CancelTasks` 停止挂起定时器与活跃上下文、再在 panic/error 隔离保护下对 `result` 非空的 `CancelAction` 触发 `Cancel(kt, CancelTask)` 并置 `TaskCancel`；同时完善 `sharedTaskWorker` 通道关闭退出、`NewExecutor` 空指标兜底以及失败日志精简避免输出原始参数/结果。
3. **Plan 节点执行器与无 `ShareData` 上游产物试算（`ActionIaCPlanNode`）**：
   - 放弃 `ShareData`（全程 0 次读写），通过 `cmd/task-server/logics/action/iac/upstream_loader.go` 按 `(kt, flow_id, action_id IN depend_on)` 分批（`core.DefaultMaxPageLimit`）查询 `async_flow_task` 加载上游 `PlanTaskResult` 与 `Prior`；无依赖或既无 `PendingExprs` 又未配置存量 `replace_triggered_by` 时跳过查询。
   - 对 `PendingExprs` 按字段路径字典序逐字段调用 `iacparser.NewParser().EvalBlock` 试算；当前在协议与 `iacparser` 尚未支持 `unknown` 值前，单字段求值报错时记 `logs.Warnf` 跳过并保留原占位（留有 TODO 待协议支持 `unknown` 后收紧为报错）。
   - 按节点类型分发 `hc-service` 北向接口：孤儿节点（`block == nil`）零北向调用直接返回 `Succeeded`；`data` 调 `ReadData`；`import` 校验非空 `import_id` 后调 `Import`；`resource` 联动 `lifecycle` 后调 `Plan`；`PlanTaskResult.HasDiff` 当前暂由 `resolveResourceHasDiff`（基于 `deepEqualJSON`）兜底计算，`UnknownPaths` 保留协议字段（均留 TODO 待 `proto.PlanResult` 补充后直接透传）；全程严格只读不写 `iac_state`。
4. **Apply 节点同步执行与 `pkg/iac/iacstate.StateManager` 状态写回（`ActionIaCApplyNode`）**：
   - 在 `cmd/task-server/logics/action/init.go` 注册无参构造的 `ActionIaCPlanNode{}` 与 `NewActionIaCApplyNode()`；`NewActionIaCApplyNode()` 内部通过 `iacstate.NewStateManager(actcli.GetDataService())` 初始化复用（失败直接 `panic`），直接对接已合入的 `pkg/iac/iacstate` 持久化状态引擎，以 `(kt.TenantID, repository_id, block_id)` 作为隔离维度。
   - 放弃 `ShareData`，当 `PendingExprs` 非空时调用 `stateMgr.GetDependencyStates(kt, param.RepositoryID, param.Block.DependsOn)` 拉取上游 `current.state` 并调用 `iacparser.NewParser().EvalBlock` 一次性全量严格求值。
   - 按 `(op, kind)` 分发 `forget`（零北向调用、删除状态）、`destroy`（`Config = nil`，三元组与历史状态取自 `Prior` 调用 `Execute`）、`apply`（按 `data`/`import`/`resource` 分发 `ReadData`/`Import`/`Execute`，`resource` 先执行 `applyIgnoreChanges`）；同步终态写库失败置 `TaskFailed` 阻断下游；执行失败（含 `succeeded` 伴随 `error` 级诊断）且 `state != nil` 时执行部分落地挽回，且对 CBD `deposed` 销毁节点（`isDeposedDestroyOp`）跳过挽回与增量写库以保护 `current` 槽位。
5. **Apply 长周期异步轮询与取消宽限期撤单（`apply_async.go`）**：
   - 首次 `/execute` 或重入 `/result` 返回 `running` 时强校验 `resp.ApplyID` 非空（为空立即判败不挂起），携带增量 `state != nil` 时先写回 `iac_state`（`deposed` 销毁跳过），持久化 `ApplyTaskResult{ApplyID}` 并返回固定 `10s`（`DefaultIaCAsyncInitialPollIntervalSec`）的 `HoldResult` 释放 Worker（无阶梯退避、无 TTL 限制）。
   - 挂起重入或重启恢复时通过 `execKit.PrevResult()` 解析非空 `ApplyID`，跳过 `task_detail = running`、`EvalBlock` 与 `/execute`，直接调用 `/result` 推进；终态（`succeeded`/`failed`）均返回空检查点 `&taskserver.ApplyTaskResult{}`（序列化为 `{}`）。
   - 实现 `action.CancelAction` 的 `Cancel(kt, task)`：当检查点含非空 `ApplyID` 时，基于 `kt.Ctx` 派生 `30s`（`DefaultIaCAsyncCancelGracePeriodSec`）超时上下文调用北向 `/stop`；若返回 `running` 则在宽限期内按 `1s`（`DefaultIaCAsyncCancelGracePollIntervalSec`）间隔轮询 `/result`；收敛终态调用 `salvageTerminalStopState`（销毁成功删除状态，其余非空 `state` 挽回），超时或报错记录脱敏错误日志并保留已写回增量状态；最终更新 `task_detail = cancel` 并恒返回 `nil` 不阻塞 `CancelFlow`。
6. **特殊 `lifecycle` 处理（`lifecycle.go`）**：
   - `applyIgnoreChanges`（Plan 与 Apply 存量 `resource` 通用）：支持 `constant.IaCIgnoreChangesAll`（`"all"`）、精确路径、前缀路径、嵌套 map/slice 路径与零值还原，缺失键安全移除不 panic，基于 `maps.DeepCopyMap`/`DeepCopyAny` 深拷贝隔离，新建资源豁免。
   - `evalReplaceTriggeredBy`（仅 Plan 存量 `resource`）：复用 `iacparser.ParseAddress` 拆分跨模块与 `[0]`/`["key"]` 多实例地址及属性路径，覆盖整实例与属性级触发条件（上游新建、替换/级联触发、`*HasDiff`、`UnknownPaths` 精确/父子前缀匹配、`deepEqualJSON` 差异比对），缺失上游依赖明确报错；与 `ignore_changes` 共存且命中替换触发时优先按新建态执行（跳过 `applyIgnoreChanges`，`PriorState`/`PriorPrivate`/`PriorIdentity`/`Recompute` 全置 `nil` 并写入 `PlanTaskResult.TriggeredBy`）。
7. **任务中心明细（`task_detail`）状态联动与诊断脱敏（复用 `actionflow` + `diagnostics.go`）**：
   - 直接复用 `cmd/task-server/logics/flow` 的 `BatchUpdateTaskDetailState`（更新 `running`）与 `BatchUpdateTaskDetailResultState`（更新 `success`/`failed`/`cancel`，内置重试容错与 `<= 1000` Unicode `rune` 安全截断）。
   - 在 `diagnostics.go` 提供 `sanitizeSensitive`（将 `Prior.Private` 等敏感串替换为 `"[REDACTED]"`）、`formatDiagnosticsReason`（优先提炼 `error` 级插件诊断并格式化路径 `[attr.[0].["key"]]`）、`hasErrorDiagnostics` 与 `extractPriorPrivateSecrets`，避免日志与 `task_detail.reason` 泄露敏感原文。

### 本期不包含（Out of Scope）

1. **HCL 语法阶段一解析与 `EvalBlock` 求值内核本身**：已在前置变更中实现，本期仅导出 `pkg/iacparser/address.go` 中既有地址解析辅助方法并复用公共常量/深拷贝工具，不改动解析与求值内核语义。
2. **`iac-server` 的 Plan 图/Apply 图构建、CBD 传播、动作合成与 `iac_run` 中断恢复**：归属上游 `iac-server` DAG 编排能力。
3. **HCL 版本管理、`iac_state` MySQL 建表、`data-service` CRUD、`pkg/iac/iacstate.StateManager` 内部实现及只读脱敏查询接口**：已由关联的 IaC State 管理变更交付，本期直接复用 `pkg/iac/iacstate.StateManager` 与 `StateObject`。
4. **`hc-service` 北向协议及插件适配器本身的功能增强**：包括北向 `/plan` 补充 `has_diff` 以及南北向协议支持 `unknown` 特殊值与 `unknown_paths`；本期在 `task-server` 侧通过 `PlanTaskResult` 字段预留与临时兜底（TODO）解耦。
5. **前端任务展示页面改造、`count`/`for_each` 动态延后展开、Apply 异步阶梯退避与 TTL 自动撤单**：属于后续按需演进能力，不在本期交付范围。

## Capabilities

### New Capabilities

- `iac-dag-node-contract-and-detail`: 公共契约、基础工具与诊断脱敏能力——覆盖 `enumor` IaC 动作/操作/Flow/Plan 状态枚举与 `constant` 调度常量、`pkg/api/task-server/iac.go` 跨服务共享 DTO（复用 `iacstate.StateObject`、以 `repository_id` 隔离）及最小防呆校验、`pkg/iacparser` 导出地址解析工具与 `pkg/tools/maps` 递归深拷贝工具，以及基于 `actionflow.BatchUpdateTaskDetail*` 与 `diagnostics.go` 的任务明细联动、诊断提炼和敏感信息脱敏。
- `async-framework-hold-and-cancel`: 通用异步任务框架非阻塞挂起与取消回调扩展——覆盖 `pkg/async` 的 `HoldResult` 检查点落盘与 `TaskPending` 刷新防 `WatchDog` 误杀、释放 Worker 与 `holdTimers` 安全延迟重入调度、`TaskTree` `TaskPending` 重放与重启恢复、`CancelFlow` 回调 `CancelAction`（显式 `CancelTask` 参数、错误与 panic 隔离）、`ExecuteKit` 任务元数据（`FlowID`/`TaskID`/`PrevResult`）向后兼容扩展，以及 `sharedTaskWorker` 优雅关闭与失败日志精简。
- `iac-plan-node-schedule`: Plan 节点调度与试算能力——覆盖 `ActionIaCPlanNode`（`iac_plan_node`）注册、放弃 `ShareData` 的 `async_flow_task` 分批上游加载器、`PendingExprs` 逐字段 `EvalBlock` 试算（`unknown` 协议未就绪前报错跳过保占位）、孤儿/`data`/`import`/`resource` 全节点北向分发、`PlanTaskResult` 组装（`HasDiff *bool` 暂由 `resolveResourceHasDiff` 兜底，预留北向 `has_diff`/`unknown_paths` 透传）及 Plan 严格只读不写 `iac_state` 保障。
- `iac-apply-node-and-state-writeback`: Apply 节点同步执行与状态写回能力——覆盖 `ActionIaCApplyNode`（`iac_apply_node`）无参构造并复用真实 `pkg/iac/iacstate.StateManager`、以 `(kt.TenantID, repository_id, block_id)` 对接双槽位状态存储、放弃 `ShareData` 的 Apply 全量严格 `EvalBlock` 求值、`(op, kind)` 北向分发、同步终态写库失败阻断下游，以及失败部分落地 State 挽回（含 `deposed` 销毁保护不覆盖 `current` 槽位）。
- `iac-special-lifecycle-processing`: 特殊 `lifecycle` 处理能力——覆盖 `lifecycle.go` 中的 `applyIgnoreChanges`（Plan & Apply 存量 `resource` 原值还原，支持 `"all"`、精确路径、前缀路径、嵌套路径、零值与缺键安全移除）与 `evalReplaceTriggeredBy`（仅 Plan 存量 `resource`，复用 `iacparser.ParseAddress` 解析跨模块/多实例地址，覆盖整实例与属性级触发条件、缺失上游报错）及新建豁免与双配置共存优先级规则。
- `iac-apply-async-poll-and-cancel`: Apply 长周期异步轮询与取消撤单能力——覆盖 `ActionIaCApplyNode` 异步 `running` 固定 `10s` 挂起轮询、空 `apply_id` 拦截、增量 `state` 落盘（含 `deposed` 销毁保护）、重入/重启幂等轮询与 `task_detail = running` 去重更新、`CancelAction` 基于 `kt.Ctx` 派生 `30s` 超时 `/stop` + `1s` 间隔宽限期 `/result` 轮询、`salvageTerminalStopState` 终态处理、超时/报错保增量强置 `cancel` 不阻塞 `CancelFlow`，以及 `cmd/task-server/logics/action/init.go` 节点 Action 注册。

### Modified Capabilities

无（本期所有新增能力均以可选扩展与独立 Action 形态交付，存量 `async-flow-*`、`hcl-*`、`iac-plugin-*`、`iac-state-*` 等既有 capability 的规范行为均保持 100% 向后兼容）。

## Impact

- **公共枚举与常量**：`pkg/criteria/enumor/async_task_name.go`、`pkg/criteria/enumor/async_flow_name.go`、`pkg/criteria/enumor/iac.go`、`pkg/criteria/constant/iac.go`。
- **公共工具扩展**：`pkg/iacparser/address.go`、`pkg/iacparser/block_decomposer.go`、`pkg/iacparser/cty_conv.go`、`pkg/tools/maps/maps.go`、`pkg/tools/maps/maps_test.go`。
- **跨服务共享契约 DTO**：新增 `pkg/api/task-server/iac.go` 及 `pkg/api/task-server/iac_test.go`。
- **异步任务框架（`pkg/async`）**：修改 `pkg/async/action/action.go`、`pkg/async/action/run/execute_kit.go`、`pkg/async/consumer/task.go`、`pkg/async/consumer/types.go`、`pkg/async/consumer/executor.go`、`pkg/async/consumer/task_tree.go`、`pkg/async/consumer/watch_dog.go`。
- **`task-server` IaC 节点执行器与注册**：新增 `cmd/task-server/logics/action/iac/`（`plan.go`、`upstream_loader.go`、`apply.go`、`apply_async.go`、`lifecycle.go`、`diagnostics.go`、`helpers.go`、`plan_test.go`、`lifecycle_test.go`、`diagnostics_test.go`）；更新 `cmd/task-server/logics/action/init.go` 注册 `ActionIaCPlanNode` 与 `ActionIaCApplyNode`。
- **外部依赖与配置/数据库影响**：不引入新的第三方 Go 依赖，不新增/变更任何配置文件（`etc/*.yaml` / Helm 模板）或 MySQL 表结构（复用既有 `async_flow`/`async_flow_task`/`task_detail` 及已合入的 `pkg/iac/iacstate`），不修改 `hc-service` 北向代码。
