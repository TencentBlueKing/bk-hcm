## Context

HCM IaC 架构将一次 HCL 变更执行拆分为四个解耦环节：
1. **HCL 语法解析（`pkg/iacparser`）**：已完成阶段一 `Parse` 与阶段二 `EvalBlock`（`pkg/iacparser/parser.go`、`pkg/iacparser/eval_block.go`），内部已具备成对消费地址解析（`address.go`）。
2. **DAG 编排建图（`iac-server`）**：构建 Plan Flow 与 Apply Flow 并通过 `POST /api/v1/task/custom_flows/create` 提交给 `task-server`。
3. **DAG 节点任务调度与产物管理（`task-server` + `pkg/async`）**：本变更交付核心，按拓扑顺序执行 `iac_plan_node` 与 `iac_apply_node`，联动 `pkg/iacparser.EvalBlock` 求值跨节点表达式、处理特殊 `lifecycle`、调用 `hc-service` 北向接口（含长周期异步挂起轮询与取消宽限期撤单）、调用 `pkg/iac/iacstate.StateManager` 维护受管资源底账并同步 `task_detail` 任务中心明细。
4. **插件北向执行（`hc-service`）与状态持久化（`pkg/iac/iacstate`）**：
   - `pkg/client/hc-service/iac-plugin/client.go`（`Plan`/`ReadData`/`Import`/`Execute`/`GetResult`/`Stop`）及 `pkg/api/hc-service/iac-plugin/northbound.go` 已就绪；
   - `pkg/iac/iacstate`（`StateManager`、`StateObject`、`UpsertAppliedReq`、`RemoveDestroyedReq`、`GetDependencyStates`、`UpsertAppliedState`、`RemoveDestroyedState`）及 `iac_state` MySQL 表与 `data-service` CRUD 接口已合入当前分支。

**现状核查关键发现（基于当前分支源码）**：
- `pkg/async/consumer/executor.go` 原默认单任务执行超时 `120s`、`WatchDog` 超时 `300s`，`workerDo` 原使用两条独立 `defer` 导致 `EntryTask` 先于 `cancelMap.Delete` 执行，`CancelFlow` 原仅写 `TaskCancel` 与 `CancelTasks` 不支持远端撤单回调，`ExecuteKit` 未暴露 `FlowID`/`TaskID`/`PrevResult`，且 `sharedTaskWorker` 直接监听 `closeCh` 而未感知队列关闭。
- `pkg/async/producer/types.go` 的 `AddCustomFlowOption.Validate()` 同时校验 `opt.Name.Validate()`（`pkg/criteria/enumor/async_flow_name.go`）与 `task.ActionName.Validate()`（`pkg/criteria/enumor/async_task_name.go`）。
- `pkg/api/hc-service/iac-plugin/northbound.go` 中的 `PlanResult` 当前仅含 `State`、`ReplacePaths`、`Diagnostics`，尚未提供 `has_diff` 与 `unknown_paths`；`pkg/iacparser` 与北向协议也尚未支持 `unknown` 特殊值。
- `cmd/task-server/logics/flow/batch_task_common.go` 已提供 `BatchUpdateTaskDetailState` 与 `BatchUpdateTaskDetailResultState`，内置 `data-service` 重试（`retry.NewRetryPolicy(0, [2]uint{600, 1000})`）和 `reason` 按 `[]rune` 截断至 `<= 1000` 字符，可直接复用，无需重复封装 `TaskDetailUpdater`。
- `pkg/dal/dao/async/task.go` 已通过 `orm.NewInjectTenantIDOpt(kt.TenantID)` 在 DAO 层自动注入多租户隔离条件。

## Goals / Non-Goals

**Goals:**
- 注册 IaC 公共枚举（`ActionIaCPlanNode`/`ActionIaCApplyNode`/`FlowIaCPlan`/`FlowIaCApply`/`ApplyOpType`/`PlanTaskStatus`）与调度常量，交付 `pkg/api/task-server/iac.go` 跨服务共享 DTO（复用 `iacstate.StateObject`、以 `repository_id` 隔离）及最小防呆 `Validate()`。
- 导出 `pkg/iacparser` 地址解析辅助方法（`ParseAddress`/`StripImportSegment`）并在 `pkg/tools/maps` 补充递归深拷贝工具（`DeepCopyMap`/`DeepCopyAny`），避免跨包复制代码。
- 扩展 `pkg/async` 通用框架支持非阻塞挂起（`HoldResult` + `TaskPending` 延迟重入调度、`WatchDog` 零误杀）、`CancelFlow` 回调 `CancelAction`（显式 `CancelTask` 入参）与 `ExecuteKit` 任务元数据读取，100% 向后兼容存量非 IaC Action。
- 实现 `ActionIaCPlanNode`（`iac_plan_node`）：放弃 `ShareData`，分批查询同租户 `async_flow_task` 上游产物，逐字段 `EvalBlock` 试算，全节点路由北向，严格只读不写 `iac_state`。
- 实现 `ActionIaCApplyNode`（`iac_apply_node`）：无参构造并直接复用 `pkg/iac/iacstate.StateManager`，放弃 `ShareData` 执行 Apply 全量严格 `EvalBlock` 求值，支持 `(op, kind)` 分发、双槽位状态写回、写库失败阻断下游、部分落地挽回（含 `deposed` 销毁保护）。
- 实现特殊 `lifecycle` 处理（`applyIgnoreChanges` 与 `evalReplaceTriggeredBy` 及共存优先级）与诊断脱敏（`diagnostics.go`）。
- 实现 `ActionIaCApplyNode` 长周期异步固定间隔（`10s`）挂起轮询状态机（重启幂等、`task_detail = running` 去重、空 `apply_id` 判败）与 `CancelAction` 宽限期（`30s` / `1s` 轮询）撤单收敛，并在 `cmd/task-server/logics/action/init.go` 完成注册。

**Non-Goals:**
- 不修改 `pkg/iacparser` 阶段一解析与 `EvalBlock` 求值内核。
- 不实现 `iac-server` 的 Plan/Apply DAG 建图、CBD 传播、动作合成与 `iac_run` 中断恢复。
- 不重复实现内存假状态管理器或修改 `pkg/iac/iacstate` 持久化存储实现。
- 不修改 `hc-service` 北向接口协议及插件适配器实现。
- 不实现前端任务中心页面改造、`count`/`for_each` 动态延后展开、Apply 异步阶梯退避或 TTL 超时自动撤单。

## Decisions

### 1. 代码组织、直接复用与项目编码规范
- **决策**：遵循 `task-server` 存量 Action 风格，不人为制造多余包装接口或内存 fake，直接复用既有客户端与基础库：
  - **公共枚举与常量**：
    - `pkg/criteria/enumor/async_task_name.go`：新增 `ActionIaCPlanNode = "iac_plan_node"`、`ActionIaCApplyNode = "iac_apply_node"` 并加入 `ActionName.Validate()`；
    - `pkg/criteria/enumor/async_flow_name.go`：新增 `FlowIaCPlan = "iac_plan"`、`FlowIaCApply = "iac_apply"` 并加入 `defaultFlowNameMap`；
    - `pkg/criteria/enumor/iac.go`：新增 `ApplyOpType`（`apply`/`destroy`/`forget`）与 `PlanTaskStatus`（`Succeeded`/`Failed`）及各自 `Validate()`，避免在 `pkg/api/*` 使用裸状态字符串；
    - `pkg/criteria/constant/iac.go`：新增 `IaCIgnoreChangesAll = "all"`、`DefaultIaCAsyncInitialPollIntervalSec = 10`、`DefaultIaCAsyncCancelGracePeriodSec = 30`、`DefaultIaCAsyncCancelGracePollIntervalSec = 1`。
  - **公共工具复用**：
    - `pkg/iacparser/address.go` 导出 `ParsedAddress`、`ParseAddress`（复用既有 `parseAddressString` 与 `consumePairwiseAddress`）与 `StripImportSegment`，`pkg/iacparser/block_decomposer.go` 统一引用 `constant.IaCIgnoreChangesAll`；
    - `pkg/tools/maps/maps.go` 新增 `DeepCopyMap` 与 `DeepCopyAny`，`pkg/iacparser/cty_conv.go` 的 `deepCopyMap` 同步委托给 `maps.DeepCopyMap`。
  - **跨服务共享 DTO 与最小防呆校验**：
    - 新增 `pkg/api/task-server/iac.go`，定义 `PlanNodeTaskParam`、`PlanTaskResult`、`ApplyNodeTaskParam`、`ApplyTaskResult`，历史状态字段直接复用 `*iacstate.StateObject`，隔离键使用 `RepositoryID`（`repository_id`）；
    - `Validate()` 仅做防 panic/错写的最小校验（`block_id`/`kind`/`task_detail_id` 必填；Apply 增加 `op`/`repository_id` 必填、`apply` 时 `block != nil` 且 `deposed_key != ""` 时 `prior == nil`、`destroy` 时 `prior != nil`），不重复校验 `hc-service` 北向已有的 `plugin`/`plugin_instance_id`/`type_name`/`prior_private` Base64 等规则。
  - **`task-server` IaC 执行器包（`cmd/task-server/logics/action/iac`，`package actioniac`）**：
    - `plan.go`：`ActionIaCPlanNode`（零字段结构体），直接调用 `actcli.GetHCService().IaCPlugin` 与 `actionflow.BatchUpdateTaskDetail*`；
    - `upstream_loader.go`：`UpstreamPlanInfo` 与 `loadUpstreamPlans`，直接调用 `actcli.GetDaoSet().AsyncFlowTask().List`；
    - `apply.go`：`ActionIaCApplyNode` 与无参构造 `NewActionIaCApplyNode()`，构造期内部调用 `iacstate.NewStateManager(actcli.GetDataService())` 并缓存到结构体字段（初始化失败直接 `panic`，运行时无需判空），直接调用 `actcli.GetHCService().IaCPlugin`、`actionflow.BatchUpdateTaskDetail*` 与 `a.stateMgr`；
    - `apply_async.go`：Apply 异步挂起、恢复轮询与 `CancelAction` 撤单收敛；
    - `lifecycle.go`：包内纯函数 `applyIgnoreChanges` 与 `evalReplaceTriggeredBy`；
    - `diagnostics.go`：诊断优先筛选、路径格式化与 `Prior.Private` 脱敏；
    - `helpers.go`：`deepEqualJSON`（基于 `cvt.NormalizeNil` + `tools/json.MarshalToString`）；
    - `cmd/task-server/logics/action/init.go`：注册 `actioniac.ActionIaCPlanNode{}` 与 `actioniac.NewActionIaCApplyNode()`。
  - **编码与配置规范**：单函数不超过 80 行；值/指针转换统一使用 `cvt.PtrToVal`/`cvt.ValToPtr`/`cvt.StrNilPtr`；减少不必要的 `else`；map/slice 操作优先复用 `pkg/tools/maps` 与 `pkg/tools/slice`；业务默认超时/轮询间隔放 `pkg/criteria/constant/iac.go`，不在 `task_server.yaml`/Helm 中新增业务配置段。
- **理由**：与 `cmd/task-server/logics/action/` 其他 Action（如 `cvm`/`load-balancer`）保持完全一致的无参构造与 `actcli` 访问模式，不为单测扭曲生产代码抽象，且 `pkg/iac/iacstate.StateManager` 已合入可直接集成。
- **备选方案**：在 `action/iac` 中为每个依赖定义一层薄接口并维护内存假引擎 `MemoryStateManager`——会引入与正式 `iacstate` 语义漂移风险并增加冗余样板代码，予以舍弃。

### 2. `pkg/async` 非阻塞挂起、安全延迟重入、`CancelFlow` 回调与 `ExecuteKit` 扩展
- **决策**：
  - **挂起契约与防 `WatchDog` 误杀**：在 `pkg/async/action/action.go` 定义 `HoldResult{Checkpoint any, After time.Duration}`；`runTaskOnce` 识别 `*action.HoldResult` 后调用 `handleHoldResult`：若 `task.Kit.Ctx.Err() != nil` 返回 `context.Canceled`，`After <= 0` 兜底为 `DefaultHoldDelay`（`10 * time.Second`），跳过 `TimeWindow.Push` 与 `TaskSuccess` 指标观测，调用 `exec.UpdateTaskStateResult(task, enumor.TaskPending, hold.Checkpoint)` 持久化检查点并将状态置回 `TaskPending`（刷新 DB `updated_at`），再写入 `task.HoldAfter = after`。因 `watch_dog.go` 仅扫描 `TaskRunning`/`TaskRollback`，长周期挂起不会触发 `WatchDog` 误杀。
  - **`workerDo` 退出顺序、定时重入防护与优雅关闭**：
    - `executor` 新增 `holdMu sync.Mutex`、`holdClosed bool`、`holdTimers map[string]*time.Timer`；`NewExecutor` 在 `mc == nil` 时自动初始化默认 `prometheus.NewRegistry()` 指标；
    - `workerDo` 合并原有两条 `defer` 为单一 `defer exec.finishWorkerTask(task)`：先执行 `exec.cancelMap.Delete(task.ID)`，再判断 `task.State == enumor.TaskPending && task.HoldAfter > 0`——满足则调 `scheduleHoldReentry(task)` 登记定时器并立即返回释放 Worker；否则调 `exec.GetSchedulerFunc().EntryTask(task)`；
    - `scheduleHoldReentry` 在 `task.Kit.Ctx.Err() != nil` 或 `holdClosed` 时不调度，存在旧定时器先 `Stop()`，到期回调在锁内校验 `!holdClosed && holdTimers[task.ID] == timer` 后删映射再调 `EntryTask(task)`；
    - `Close()` 先调用 `closeHoldTimers()` 置 `holdClosed = true` 并停止全部定时器，再依次关闭 `initQueue`、`fastTaskQueue`/`slowTaskQueue` 等待 worker 退出，最后关闭 `closeCh`；`sharedTaskWorker` 改为检测 `slowCh`/`fastCh` 关闭状态优雅退出；
    - 精简 `workerDo` 失败日志字段（仅输出 `taskID`/`flowID`/`actionID`/`action`/`state`/`exeRid`/`rid`，不打印完整 `task` 和 `failedRet`）。
  - **`TaskTree` 重放与重启恢复**：`pkg/async/consumer/task_tree.go` 的 `GetNextExecutableTaskNodes` 增加 `|| node.State == enumor.TaskPending`，使挂起任务到期后经 `Scheduler` 重新从 DB 加载最新 `Result` 检查点并入队；进程重启后既有 `watch_dog` 与 `scheduler` 逻辑天然续跑 `TaskPending` 任务并带入持久化 `Result`。
  - **`CancelAction` 显式结构体入参**：
    - 在 `pkg/async/action/action.go` 定义 `CancelTask{FlowID, TaskID, Params, Result}` 与 `CancelAction` 接口 `Cancel(kt *kit.Kit, task CancelTask) error`，不使用 `context.WithValue` 隐式透传，也不复用 `run.ExecuteKit`（`CancelFlow` 不查 `async_flow`，无 `ShareData`）；
    - `Executor.CancelFlow(kt, flowId)` 通过 `listAllFlowTasks` 分页拉取 Flow 下全部任务，筛选非终态任务后**先调用 `exec.CancelTasks(cancelIDs)`**（内部先 `stopHoldTimers` 再取消运行中上下文），再遍历调用 `exec.invokeCancelAction(kt, flowId, task)`（`Result` 去空白为空、未注册或未实现 `CancelAction` 则跳过；调用包在 `defer recover()` 中隔离 panic 并记录错误日志），最后逐一将 DB 任务状态更新为 `enumor.TaskCancel`。
  - **`ExecuteKit` 向后兼容扩展**：在 `pkg/async/action/run/execute_kit.go` 新增 `TaskMeta{FlowID, TaskID, PrevResult}`，为 `ExecuteKit` 增加 `FlowID()`、`TaskID()`、`PrevResult()`，保留原 `NewExecuteContext(kt, shareData)` 签名并新增 `NewExecuteContextWithMeta`，在 `executor.go`（`initWorkerTask`，同时重置 `task.HoldAfter = 0`）与 `watch_dog.go`（`handleRunningTasks`）注入元数据。
- **理由**：以显式参数代替 `context.WithValue` 契约更清晰；`CancelFlow` 先 `CancelTasks` 再回调 `CancelAction` 可阻止挂起定时器在撤单期间复活；不新增外部中间件且 100% 兼容存量非 IaC Action。

### 3. 双载体跨节点产物传递（放弃 `ShareData`）与两阶段 `EvalBlock` 联动
- **决策**：
  - 全链路严禁读写 `ExecuteKit.ShareData()`。
  - **Plan 阶段上游读取与逐字段试算**：
    - `loadUpstreamPlans` 对 `dependOnActionIDs` 去空去重后按 `core.DefaultMaxPageLimit` 分批查询 `actcli.GetDaoSet().AsyncFlowTask().List`（条件 `flow_id = ? AND action_id IN (chunk)`，DAO 层自动经 `kt.TenantID` 注入多租户隔离）；反序列化每行 `Result`（`PlanTaskResult`）与 `Params`（`PlanNodeTaskParam`），优先以 `res.BlockID`（为空时退回 `param.BlockID`）为键构建 `map[string]*UpstreamPlanInfo`。
    - `trialEvalPlanPendingExprs` 深拷贝 `config`，提取 `upstreamMap` 中非空 `PlannedState` 组装 `depStates`，按 `maps.Keys(pendingExprs)` 排序后逐字段调用 `iacparser.NewParser().EvalBlock`。**当前过渡处理**：由于南北向协议与 `iacparser` 尚未支持 `unknown` 值，上游新建资源未生成属性在 Plan 阶段表现为 `null` 可能导致字符串拼接或函数求值报错，当前实现遇单字段求值报错时记 `logs.Warnf` 跳过并保留原占位，并保留明确 `TODO` 待协议与 `iacparser` 支持 `unknown` 后改为直接返回错误。
  - **Apply 阶段上游读取与一次性全量严格求值**：
    - `evalApplyConfig` 在 `len(param.Block.PendingExprs) == 0` 时直接返回 `param.Block.Config`（零 `StateManager` 读调用）；
    - 否则调用 `a.stateMgr.GetDependencyStates(kt, param.RepositoryID, param.Block.DependsOn)` 拉取上游已生效 `current.state`（行缺失或仅剩 `deposed` 且 `current == nil` 时 `StateManager` 直接返回 `RecordNotFound` 错误），一次性传入 `iacparser.NewParser().EvalBlock` 严格求值，任一错误即中止执行且零北向调用。
- **理由**：避开 `ShareData` 体积与并发写冲突；在 `unknown` 协议未落地前不写复杂的 AST 猜测逻辑，以最小清晰实现加 `TODO` 过渡。

### 4. `PlanTaskResult` 北向解耦与临时兜底策略
- **决策**：
  - `ActionIaCPlanNode` 直接调用 `actcli.GetHCService().IaCPlugin.{ReadData, Import, Plan}`；孤儿节点（`param.Block == nil`）跳过上游加载与北向调用，直接返回 `PlanTaskResult{BlockID: param.BlockID, Status: enumor.PlanTaskStatusSucceeded}`。
  - 对于 `resource` 节点，`buildResourcePlanTaskResult` 当前在 `proto.PlanResult` 尚未返回 `has_diff` 和 `unknown_paths` 之前：
    - `HasDiff` 暂由 `resolveResourceHasDiff` 兜底计算：`param.Prior == nil || len(resp.ReplacePaths) > 0 || len(triggeredBy) > 0` 返回 `cvt.ValToPtr(true)`，其余按 `deepEqualJSON(param.Prior.State, resp.State)`（基于 `cvt.NormalizeNil` + `tools/json.MarshalToString`）返回 `cvt.ValToPtr(!equal)`；代码中明确标注 `TODO`：该兜底拿不到 `hc-service` Refresh 后的云上基线且缺少 Schema/`unknown` 语义，待北向 `/plan` 返回 `has_diff` 后直接透传替换。
    - `UnknownPaths` 保留协议字段并标注 `TODO` 待北向 `proto.PlanResult` 补充后直接透传，不在 `task-server` 侧猜测推断 `null` 路径。
- **理由**：`has_diff` 应由 `hc-service` 北向基于 pre-Refresh 态与 Schema 判定，未定方案不写过度猜测逻辑，保持最小临时兜底并留 `TODO`。

### 5. Apply 状态写回集成、`isDeposedDestroyOp` 保护与部分落地挽回
- **决策**：
  - `ActionIaCApplyNode` 直接调用 `pkg/iac/iacstate.StateManager`：
    - `upsertIaCState` 组装 `*iacstate.UpsertAppliedReq{RepositoryID, BlockID, Kind: toIacStateKind(param.Kind), Object, DeposedKey, FlowID}`（`BlockKindData` 映射 `IacStateKindData`，`resource`/`import` 映射 `IacStateKindResource`），由 `pkg/iac/iacstate` 负责 `current`/`deposed` 轮转、`deposed_key` 重复检查、`import.` 前缀剥离与 `import_from_spec_id` 清理；
    - `removeIaCState` 组装 `*iacstate.RemoveDestroyedReq{RepositoryID, BlockID, DeposedKey, FlowID}`，由 `pkg/iac/iacstate` 负责删 `deposed_key`、两槽皆空删行或保留 `deposed` 仅置 `current = NULL`。
  - **同步终态与诊断检查**：`handleExecuteResult` 收到 `succeeded` 但 `hasErrorDiagnostics(resp.Diagnostics)` 为 true 时，同样按失败路径 `handleApplyFailedResponse` 处理；同步写库失败一律调 `failApplyNode` 置 `TaskFailed` 阻断下游。
  - **部分落地挽回与 `deposed` 销毁保护**：
    - `isDeposedDestroyOp(param)` 判定 `param.Op == enumor.ApplyOpDestroy && strings.TrimSpace(param.DeposedKey) != ""`；
    - 当执行失败（`salvagePartialState`）、异步 `running` 带增量状态（`persistAsyncRunningState`）或 `/stop` 过程带回部分状态时，若命中 `isDeposedDestroyOp`，**必须跳过 `upsertIaCState` 并记告警日志**，防止用即将销毁的旧实例状态覆盖 `current` 槽位中已上线的新实例；
    - 其余操作带回 `resp.State != nil` 时，通过 `buildStateObjectFromExecute`（无 `Block` 时从 `Prior` 回填 `Plugin`/`PluginInstanceID`/`Type`/`DependsOn`）写入 `iac_state`。
- **理由**：直接集成真实 `pkg/iac/iacstate` 消除双份状态机维护成本；`isDeposedDestroyOp` 保护防止 CBD 销毁失败/中途上报状态污染正在服役的 `current` 实例。

### 6. 特殊 `lifecycle` 处理（`applyIgnoreChanges` 与 `evalReplaceTriggeredBy`）
- **决策**：
  - `applyIgnoreChanges`：基于 `maps.DeepCopyMap` 深拷贝 `evalConfig` 后逐条处理 `lifecycle.IgnoreChanges`。命中 `constant.IaCIgnoreChangesAll`（`"all"`）直接返回 `maps.DeepCopyMap(prior.State)`；普通点分路径经 `splitValidateDotPath` 校验非空段，经 `lookupPathValue` 区分“存在（含 `nil`/`0`/`false`/`""`）”与“键不存在”，存在则经 `setPathValue` 写回 `maps.DeepCopyAny(priorVal)`（中间缺失 map 自动补建），不存在则经 `deletePathValue` 安全删除新增键。
  - `evalReplaceTriggeredBy`：直接调用 `iacparser.ParseAddress(rawRef)` 解析得到 `BlockID` 与扁平化 `AttrSteps`（支持跨模块、`[0]`、`["key"]`），缺失上游立即报错；按整实例 `A` 与属性 `A.attr` 规则判定触发，其中 `matchesUnknownPath` 同时支持精确匹配、父前缀匹配与子前缀匹配，属性值对比复用 `deepEqualJSON`。
  - **共存优先级**：`planResourceNode` 先调 `evalReplaceTriggeredBy`；若命中（`len(triggeredBy) > 0`），跳过 `applyIgnoreChanges`，且 `buildResourcePlanReq` 将 `PriorState`/`PriorPrivate`/`PriorIdentity`/`Recompute` 全置 `nil`，并把命中列表写入 `PlanTaskResult.TriggeredBy`。
- **理由**：直接复用 `pkg/iacparser.ParseAddress` 与 `pkg/tools/maps.DeepCopy*`，避免重复实现 HCL 地址解析与深拷贝逻辑。

### 7. Apply 异步固定间隔轮询与取消宽限期撤单
- **决策**：
  - **固定 10s 轮询（无阶梯退避、无 TTL）**：`ApplyTaskResult` 仅保留 `ApplyID string`；首次 `/execute` 或重入 `/result` 返回 `running` 均走 `handleAsyncRunning`：若 `strings.TrimSpace(resp.ApplyID) == ""` 直接判败（不拿旧 `ckpt.ApplyID` 兜底），有增量 `state != nil` 先落库（`isDeposedDestroyOp` 跳过，写库报错直接判败），返回 `&action.HoldResult{Checkpoint: &taskserver.ApplyTaskResult{ApplyID: resp.ApplyID}, After: 10s}`。
  - **重入与重启幂等**：`Run` 通过 `parseApplyCheckpoint(execKit.PrevResult())` 检测 `ckpt.ApplyID != ""` 时直接进入 `resumeAsyncApply`，跳过 `BatchUpdateTaskDetailState(..., running)`、`evalApplyConfig` 与 `/execute`，直接调用 1 次 `GetResult` 并由 `handleExecuteResult` 统一分发；终态（`succeeded`/`failed`）统一返回 `&taskserver.ApplyTaskResult{}` 清空检查点。
  - **取消撤单与宽限期收敛**：`Cancel(kt *kit.Kit, task action.CancelTask) error` 解码 `task.Params` 与 `task.Result`；当 `ApplyID != ""` 时，调用 `stopAndConverge` 基于 `kt.Ctx` 派生 `30s` 超时子 Kit 调 `/stop`：
    - `/stop` 返回错误：记脱敏错误日志并继续更新 `task_detail = cancel`；
    - `/stop` 返回非 `running` 终态：调用 `salvageTerminalStopState`（`op == destroy && status == succeeded` 删除状态，其余非空 `state` 挽回）；
    - `/stop` 返回 `running`：有 `state != nil` 先挽回，再在 `30s` 宽限期内每 `1s`（`DefaultIaCAsyncCancelGracePollIntervalSec`）循环调用 `GetResult`（轮询报错记日志继续，仍 `running` 且有 `state` 持续挽回，收敛终态调 `salvageTerminalStopState`，超时打含 `flow_id`/`task_id`/`block_id`/`apply_id`/`grace`/`rid` 的错误日志并保留已写回增量状态）；
    - 最终调用 `markCancelDetail` 更新 `task_detail = cancel`，`Cancel` 恒返回 `nil` 不阻塞 `CancelFlow`。
- **理由**：固定间隔轮询语义简洁清晰，取消撤单全程容错不阻塞 Flow 状态收敛，且所有时长均收敛于 `pkg/criteria/constant/iac.go` 常量，不污染 YAML/Helm 配置。

### 8. 任务中心明细联动与诊断脱敏
- **决策**：
  - 状态更新直接复用 `actionflow.BatchUpdateTaskDetailState`（`running`）与 `actionflow.BatchUpdateTaskDetailResultState`（`success`/`failed`/`cancel`，内置重试与 `<= 1000` Unicode `rune` 截断）；参数校验失败但 `param.TaskDetailID` 非空时也尽量将 `task_detail` 置为 `failed`。
  - `diagnostics.go` 的 `formatDiagnosticsReason` 拼接主因与插件诊断（有 `error` 级诊断时仅选 `error` 级，否则退回其余诊断，格式化路径 `[attr.[0].["key"]]`），并在返回前调用 `sanitizeSensitive` 将 `Prior.Private` 原文替换为 `"[REDACTED]"`，确保日志与 `task_detail.reason` 不泄露敏感值。
- **理由**：复用 `task-server` 既有 `task_detail` 更新工具，减少重复代码，同时补齐 IaC 场景必需的诊断提炼与 `Prior.Private` 脱敏。

## Risks / Trade-offs

- **[Risk] `pkg/async` 属全平台核心异步调度引擎，改动 `executor.go` / `task_tree.go` 可能影响存量非 IaC 任务** → **Mitigation**：所有新增能力（`HoldResult`、`CancelAction`、`TaskMeta`）均为可选加法扩展；`holdTimers` 使用独立锁与 `holdClosed` 状态防护；需补齐 `pkg/async` 挂起/取消/WatchDog/并发测试并全量回归存量单测。
- **[Risk] 当前 `trialEvalPlanPendingExprs` 在 `unknown` 协议落地前对单字段求值报错采取记日志跳过策略，可能掩盖 Plan 阶段部分真实表达式错误（虽 Apply 阶段全量严格求值仍会拦截）** → **Mitigation**：代码中已标注明确 `TODO`，待南北向协议与 `pkg/iacparser` 支持 `unknown` 特殊值后立即切换为遇错直返失败。
- **[Risk] `hc-service` 北向 `PlanResult` 尚未返回 `has_diff` / `unknown_paths`，临时兜底 `resolveResourceHasDiff` 无法感知云上 Refresh 漂移或无序集合差异** → **Mitigation**：`PlanTaskResult` 已定义 `*bool` `HasDiff` 与 `UnknownPaths` 协议字段并在 `buildResourcePlanTaskResult` 留有 `TODO`，北向升级后直接透传替换，契约零破坏。
- **[Risk] 当前提交覆盖了纯逻辑单测（DTO 校验、`maps.DeepCopy`、`diagnostics`、`lifecycle`、`plan` 辅助函数），尚未补充基于 Mock/测试环境的 `pkg/async` 挂起取消、Apply 异步状态机及全链路集成测试** → **Mitigation**：在 `tasks.md` 中如实区分已完成项与待补充测试/联调验证项，后续逐项补齐回归。

## Migration Plan

1. **已合入实现（commit `8262e25cc4c505f26f5a3b21dd15e5b39b528abd`）**：
   - 公共枚举与常量、跨服务 DTO（`pkg/api/task-server/iac.go`）、`pkg/iacparser` 地址解析导出与 `pkg/tools/maps` 深拷贝；
   - `pkg/async` 非阻塞挂起（`HoldResult`）、`CancelAction`（`CancelTask`）与 `ExecuteKit` 元数据扩展；
   - `cmd/task-server/logics/action/iac/`（`plan.go`、`upstream_loader.go`、`apply.go`、`apply_async.go`、`lifecycle.go`、`diagnostics.go`、`helpers.go`）及 `cmd/task-server/logics/action/init.go` 注册，直接集成已合入的 `pkg/iac/iacstate.StateManager`；
   - 核心纯函数与 DTO 契约单元测试。
2. **后续跟进与外部依赖对接**：
   - 待北向 `/plan` 返回 `has_diff` 以及协议与 `pkg/iacparser` 支持 `unknown` / `unknown_paths` 合入后：
     - 在 `plan.go` 的 `buildResourcePlanTaskResult` 中改为直接透传北向 `HasDiff` 与 `UnknownPaths`，移除临时 `resolveResourceHasDiff` 兜底；
     - 在 `plan.go` 的 `trialEvalPlanPendingExprs` 中将求值报错由跳过改为直接返回错误。
   - 补齐 `pkg/async` 挂起/取消压测单测、`ActionIaCApplyNode` 同步/异步/取消测试以及与上游 `iac-server`、`hc-service`、真实 MySQL 的端到端联调。
3. **回滚策略**：本变更无数据库 DDL 及 YAML/Helm 配置文件改动；若需回滚，直接 revert 对应提交即可，对存量非 IaC 任务零影响。

## Open Questions

无（核心调度架构与代码已落地；北向 `has_diff`/`unknown` 协议对接、补充异步/集成测试及跨服务联调均已列于 `tasks.md` 后续验证清单）。
