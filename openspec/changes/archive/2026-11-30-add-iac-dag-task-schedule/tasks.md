## 1. 公共枚举、常量、跨服务契约 DTO 与基础工具

- [x] 1.1 在 `pkg/criteria/enumor/async_task_name.go` 注册 `ActionIaCPlanNode = "iac_plan_node"` 与 `ActionIaCApplyNode = "iac_apply_node"` 并加入 `ActionName.Validate()`；在 `pkg/criteria/enumor/async_flow_name.go` 注册 `FlowIaCPlan = "iac_plan"` 与 `FlowIaCApply = "iac_apply"` 并加入 `defaultFlowNameMap`；在 `pkg/criteria/enumor/iac.go` 定义 `ApplyOpType`（`apply`/`destroy`/`forget`）与 `PlanTaskStatus`（`Succeeded`/`Failed`）及各自 `Validate()`；在 `pkg/criteria/constant/iac.go` 新增 `IaCIgnoreChangesAll = "all"`、`DefaultIaCAsyncInitialPollIntervalSec = 10`、`DefaultIaCAsyncCancelGracePeriodSec = 30`、`DefaultIaCAsyncCancelGracePollIntervalSec = 1`
- [x] 1.2 在 `pkg/iacparser/address.go` 导出 `ParsedAddress`、`ParseAddress` 与 `StripImportSegment`；在 `pkg/iacparser/block_decomposer.go` 改用 `constant.IaCIgnoreChangesAll`；在 `pkg/tools/maps/maps.go` 新增 `DeepCopyMap` 与 `DeepCopyAny` 并供 `pkg/iacparser/cty_conv.go` 及 IaC Action 复用；新增 `pkg/tools/maps/maps_test.go` 验证深拷贝隔离与 `nil`/空容器语义
- [x] 1.3 新增 `pkg/api/task-server/iac.go`，定义跨服务共享 DTO：`PlanNodeTaskParam`、`PlanTaskResult`（`Status enumor.PlanTaskStatus`、`HasDiff *bool`）、`ApplyNodeTaskParam`（以 `repository_id` 隔离）、`ApplyTaskResult`（仅包含 `apply_id`），复用 `pkg/iac/iacstate.StateObject`，并实现最小防呆 `Validate()`（必填项、枚举、`apply` 时 `block` 必填、CBD `#apply` 时 `prior == nil`、`destroy` 时 `prior` 必填，统一返回 `errf.InvalidParameter`）；新增 `pkg/api/task-server/iac_test.go` 验证枚举、合法/非法入参校验与 JSON 契约序列化
- [x] 1.4 新增 `cmd/task-server/logics/action/iac/diagnostics.go` 与 `diagnostics_test.go`，实现 `sanitizeSensitive`、`formatDiagnosticsReason`（优先提炼 `error` 级插件诊断并格式化路径 `[attr.[0].["key"]]`、`Prior.Private` 脱敏为 `"[REDACTED]"`）、`hasErrorDiagnostics` 与 `extractPriorPrivateSecrets`；任务明细更新直接复用 `cmd/task-server/logics/flow` 的 `BatchUpdateTaskDetailState` 与 `BatchUpdateTaskDetailResultState`（含重试与 `<= 1000` rune 截断）；新增 `cmd/task-server/logics/action/iac/helpers.go` 实现 `deepEqualJSON`

## 2. `pkg/async` 通用异步框架挂起与取消扩展

- [x] 2.1 修改 `pkg/async/action/action.go`，新增 `HoldResult{Checkpoint any, After time.Duration}`、`CancelTask{FlowID, TaskID, Params, Result}` 及 `CancelAction` 接口（`Cancel(kt *kit.Kit, task CancelTask) error`）
- [x] 2.2 修改 `pkg/async/action/run/execute_kit.go`，新增 `TaskMeta{FlowID, TaskID, PrevResult}`，为 `ExecuteKit` 扩展 `FlowID()`、`TaskID()`、`PrevResult()`，保持原 `NewExecuteContext(kt, shareData)` 签名兼容并新增 `NewExecuteContextWithMeta`；同步更新 `pkg/async/consumer/executor.go`（`initWorkerTask`）与 `pkg/async/consumer/watch_dog.go`（`handleRunningTasks`）注入任务元数据
- [x] 2.3 修改 `pkg/async/consumer/task.go`、`pkg/async/consumer/types.go`、`pkg/async/consumer/executor.go` 与 `pkg/async/consumer/task_tree.go`：
  - `Task` 新增 `HoldAfter time.Duration`（`json:"-"`），`types.go` 新增 `DefaultHoldDelay = 10 * time.Second`；
  - `runTaskOnce` 识别 `*action.HoldResult` 并调用 `handleHoldResult`：校验 ctx 未取消、兜底 `After <= 0` 为 `DefaultHoldDelay`、跳过 `TimeWindow.Push` 与 `TaskSuccess` 指标、持久化检查点并置回 `TaskPending` 刷新 DB `updated_at`；
  - `executor` 新增 `holdMu`/`holdClosed`/`holdTimers` 与 `NewExecutor` 空指标兜底；`workerDo` 统一经 `finishWorkerTask` 先执行 `cancelMap.Delete(task.ID)`，对 `TaskPending && HoldAfter > 0` 释放 Worker 并经 `scheduleHoldReentry` 延迟重入 `EntryTask`；精简失败日志字段；`Close()` 先执行 `closeHoldTimers()` 再依次关闭队列，并完善 `sharedTaskWorker` 通道关闭退出；
  - `TaskTree.GetNextExecutableTaskNodes` 允许 `enumor.TaskPending` 重放，支持挂起重入与进程重启恢复
- [x] 2.4 修改 `pkg/async/consumer/executor.go` 的 `CancelTasks` 与 `CancelFlow`：`CancelTasks` 先调用 `stopHoldTimers` 再取消活跃上下文；`CancelFlow` 通过 `listAllFlowTasks` 分页拉取全部任务，先对非终态任务执行 `CancelTasks`，再在 `defer recover()` 保护下调用 `invokeCancelAction`（`Result` 非空且实现 `CancelAction` 时传入 `CancelTask` 回调，错误与 panic 记日志不阻塞）并将 DB 状态更新为 `TaskCancel`

## 3. Plan 节点调度与试算（`ActionIaCPlanNode`）

- [x] 3.1 新增 `cmd/task-server/logics/action/iac/upstream_loader.go`，实现 `UpstreamPlanInfo` 与 `loadUpstreamPlans`：放弃 `ShareData`，去重过滤 `dependOnActionIDs` 后按 `core.DefaultMaxPageLimit` 分批查 `actcli.GetDaoSet().AsyncFlowTask().List`（DAO 层自动注入 `kt.TenantID` 多租户隔离），解析上游 `PlanTaskResult` 与 `PlanNodeTaskParam.Prior`
- [x] 3.2 新增 `cmd/task-server/logics/action/iac/plan.go`，实现 `ActionIaCPlanNode`（`iac_plan_node`）：校验租户与入参、联动 `task_detail` 状态、孤儿节点（`block == nil`）零北向调用直返 `Succeeded`、逐字段 `trialEvalPlanPendingExprs` 试算（`unknown` 协议落地前求值报错记告警日志跳过保占位并留 `TODO`）、按 `data`/`import`/`resource` 分发 `hc-service` 北向接口、`resource` 节点联动 `lifecycle` 与 `buildResourcePlanTaskResult`（`HasDiff` 暂由 `resolveResourceHasDiff` 兜底并留 `TODO` 待北向补充 `has_diff` 与 `unknown_paths` 后透传）、严格只读不写 `iac_state`
- [x] 3.3 新增 `cmd/task-server/logics/action/iac/plan_test.go`，覆盖 `buildResourcePlanReq`（存量更新 / 命中 `replace_triggered_by` 新建态 / 首次新建）、`extractImportID`、`trialEvalPlanPendingExprs`（已知属性回填与未知报错跳过）及 `buildResourcePlanTaskResult`（无差异数字标准化 / 字段变化 / 替换与级联触发）

## 4. 特殊 `lifecycle` 处理

- [x] 4.1 新增 `cmd/task-server/logics/action/iac/lifecycle.go`，实现 `applyIgnoreChanges`（深拷贝隔离、新建豁免、`"all"` / 精确路径 / 前缀路径 / 嵌套 map 与 slice 路径、零值保真、缺失键安全移除、非法路径与容器类型不匹配报错）与 `evalReplaceTriggeredBy`（新建豁免、复用 `iacparser.ParseAddress` 拆解跨模块与多实例地址、整实例与属性级触发条件、支持父子前缀的 `matchesUnknownPath`、`deepEqualJSON` 比对、缺失上游依赖报错、去重保序输出）
- [x] 4.2 新增 `cmd/task-server/logics/action/iac/lifecycle_test.go`，覆盖 `applyIgnoreChanges` 全部路径规则/零值/深拷贝隔离/新建豁免/缺键/错误场景，以及 `evalReplaceTriggeredBy` 属性变更/`UnknownPaths`/整实例 `HasDiff`/级联触发/跨模块与 `for_each` 下标/双 `null` 不误触发/数字标准化/缺失上游报错

## 5. Apply 节点执行、状态写回、异步轮询与取消撤单（`ActionIaCApplyNode`）

- [x] 5.1 新增 `cmd/task-server/logics/action/iac/apply.go`，实现 `ActionIaCApplyNode`（`iac_apply_node`）与无参构造 `NewActionIaCApplyNode()`（内部调用 `iacstate.NewStateManager(actcli.GetDataService())`，初始化失败直接 `panic`）：
  - 强校验租户与入参，基于 `execKit.PrevResult()` 分流首次执行与异步重入恢复；
  - 放弃 `ShareData`，`PendingExprs` 非空时调用 `stateMgr.GetDependencyStates(kt, param.RepositoryID, param.Block.DependsOn)` 并一次性全量严格 `EvalBlock` 求值；
  - 按 `(op, kind)` 分发 `forget`/`destroy`/`apply`（`data`/`import`/`resource`，`resource` 先执行 `applyIgnoreChanges`）；
  - 集成 `stateMgr.UpsertAppliedState` 与 `stateMgr.RemoveDestroyedState`，同步写库失败置 `TaskFailed` 阻断下游；处理 `succeeded` 伴随 `error` 级诊断与 `failed` 响应的部分落地挽回，并通过 `isDeposedDestroyOp` 防止 `deposed` 销毁误覆盖 `current` 槽位
- [x] 5.2 新增 `cmd/task-server/logics/action/iac/apply_async.go`，实现 Apply 长周期异步轮询与 `action.CancelAction` 撤单收敛：
  - `handleAsyncRunning` 校验 `resp.ApplyID` 非空（空即判败），对非 `deposed` 销毁场景先持久化增量 `state != nil`，返回含 `ApplyTaskResult{ApplyID}` 与固定 `10s`（`DefaultIaCAsyncInitialPollIntervalSec`）的 `HoldResult`；
  - `resumeAsyncApply` 重入与重启恢复时跳过 `task_detail = running`、`EvalBlock` 与 `/execute`，直接调用 `/result` 并交由 `handleExecuteResult` 分发（终态返回 `{}` 清空检查点）；
  - `Cancel(kt, task)` 在检查点含非空 `ApplyID` 时基于 `kt.Ctx` 派生 `30s` 超时调用 `/stop`，返回 `running` 时在宽限期内按 `1s` 间隔轮询 `/result`，终态调用 `salvageTerminalStopState`（`destroy` 成功删状态，其余非空 `state` 挽回），超时或报错记录脱敏错误日志并保留已写回增量状态，最终更新 `task_detail = cancel` 并恒返回 `nil` 不阻塞 `CancelFlow`
- [x] 5.3 更新 `cmd/task-server/logics/action/init.go`，注册 `actioniac.ActionIaCPlanNode{}` 与 `actioniac.NewActionIaCApplyNode()`

## 6. 编码规范检查与已落盘单元测试

- [x] 6.1 审查新增与修改 Go 文件满足编码规范：单函数长度 `≤ 80` 行、值/指针转换统一使用 `cvt`、尽量避免 `else`、map/slice 操作优先复用 `pkg/tools/maps` 与 `pkg/tools/slice`、不新增业务级 YAML/Helm 配置项
- [x] 6.2 通过已落盘单元测试与编译检查：`pkg/api/task-server/iac_test.go`、`pkg/tools/maps/maps_test.go`、`cmd/task-server/logics/action/iac/{diagnostics_test.go,lifecycle_test.go,plan_test.go}`

## 7. 待补充测试与外部依赖联调项

- [ ] 7.1 补充 `pkg/async/consumer` 挂起与取消单测：覆盖 `HoldResult` 释放 Worker 与延迟重入、`WatchDog` 零误杀、`CancelFlow` 回调 `CancelAction`（正常/报错/panic/防复活）及高并发挂起与普通任务混跑 `-race` 验证
- [ ] 7.2 补充 `ActionIaCApplyNode` 同步执行、异步挂起恢复、`isDeposedDestroyOp` 保护与 `Cancel` 宽限期撤单测试，以及端到端 Plan + Apply DAG 集成测试
- [ ] 7.3 [外部环境] 与上游 `iac-server` DAG 编排在测试环境联调，核对 `FlowIaCPlan`/`FlowIaCApply` 流程名与 `ApplyNodeTaskParam.RepositoryID` 传参，验证真实 Plan Flow + Apply Flow 端到端闭环
- [ ] 7.4 [外部环境] 在真实 MySQL + `data-service` + `hc-service` 测试环境中实测长周期异步插件任务重启恢复（零重复提单）、`WatchDog` 零误杀、`/stop` 取消宽限期收敛以及 `task_detail` 脱敏诊断展示
- [ ] 7.5 [外部依赖] 待北向 `/plan` 返回 `has_diff` 以及协议与 `pkg/iacparser` 支持 `unknown` / `unknown_paths` 合入后：在 `plan.go` 的 `buildResourcePlanTaskResult` 中切换为透传北向 `HasDiff` / `UnknownPaths` 并移除临时 `resolveResourceHasDiff` 兜底，同时将 `trialEvalPlanPendingExprs` 求值报错由跳过收紧为直接返回错误
