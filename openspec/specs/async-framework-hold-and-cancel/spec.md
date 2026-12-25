# async-framework-hold-and-cancel Specification

## Purpose
定义 `pkg/async` 通用异步任务框架的非阻塞主动挂起（`HoldResult` + `TaskPending` 延迟重入调度、`WatchDog` 零误杀与重启恢复）、`CancelFlow` 回调 `CancelAction`（显式 `CancelTask` 参数、定时器清理及错误/panic 隔离）与 `ExecuteKit` 任务元数据向后兼容扩展规范。

## Requirements
### Requirement: Non-Blocking Hold Result and Delayed Re-Entry Scheduling in pkg/async
`pkg/async` 通用异步框架 SHALL 扩展支持 Action 主动挂起释放 Worker 并按指定延迟重入优先队列调度，且不引入外部消息队列：
- `pkg/async/action/action.go` MUST 新增 `HoldResult{Checkpoint any, After time.Duration}` 契约结构体；
- `pkg/async/consumer/task.go` MUST 在 `Task` 中新增内存态字段 `HoldAfter time.Duration`（`json:"-"`）；`pkg/async/consumer/types.go` MUST 新增 `DefaultHoldDelay = 10 * time.Second`；
- `pkg/async/consumer/executor.go` 的 `runTaskOnce` MUST 识别 `act.Run` 返回的 `*action.HoldResult` 并调用 `handleHoldResult`：
  - 若当前任务上下文已取消（`task.Kit.Ctx.Err() != nil`），返回 `context.Canceled` 不再挂起；
  - 若 `After <= 0` 则兜底使用 `DefaultHoldDelay`（`10s`）；
  - 调用 `exec.UpdateTaskStateResult(task, enumor.TaskPending, hold.Checkpoint)` 将检查点持久化至 `async_flow_task.result` 并将状态置回 `TaskPending`（同步刷新数据库 `updated_at`，防止 `WatchDog` 误杀），再记录 `task.HoldAfter`；
  - 主动挂起 MUST NOT 将本次耗时写入 `TimeWindow`，也不得观测 `TaskSuccess` 指标；
- `workerDo` 退出清理 MUST 统一通过 `finishWorkerTask` 先从 `cancelMap` 删除 `task.ID`：若 `task.State == enumor.TaskPending && task.HoldAfter > 0`，则释放当前 Worker 协程并通过 `scheduleHoldReentry`（由 `holdMu`/`holdClosed`/`holdTimers` 保护）登记延迟定时器，在 `task.HoldAfter` 到期且执行器未关闭、定时器未被替换或取消时调用 `exec.GetSchedulerFunc().EntryTask(task)`；否则直接回写 `EntryTask(task)`；
- `executor.Close()` MUST 优先调用 `closeHoldTimers()` 置 `holdClosed = true` 并停止清理全部活跃挂起定时器，再依次关闭 `initQueue`、`fastTaskQueue` 与 `slowTaskQueue` 等待 worker 退出；`sharedTaskWorker` MUST 通过检测队列通道关闭状态优雅退出；`NewExecutor` 在 `mc == nil` 时 MUST 自动初始化默认 Prometheus 指标；`workerDo` 失败日志 MUST 仅输出结构化元信息（`taskID`/`flowID`/`actionID`/`action`/`state`/`exeRid`/`rid`），不打印完整原始 `task` 与 `failedRet`；
- `pkg/async/consumer/task_tree.go` 的 `GetNextExecutableTaskNodes` MUST 将 `enumor.TaskPending` 纳入可重放状态，使 `Scheduler` 收到挂起任务延迟到期的 `EntryTask` 后从 DB 重新拉取携带最新 `Result` 检查点的 `Task` 推回 `TaskInitQueue`；进程重启期间处于 `TaskPending` 的挂起任务 MUST 依托 DB 既有状态自动恢复并透传持久化 `Result` 检查点。

#### Scenario: Release worker on HoldResult and re-enter queue with persisted checkpoint after delay
- **WHEN** Action 返回 `&action.HoldResult{Checkpoint: ckpt, After: delay}`（或 `After <= 0`）
- **THEN** 框架持久化 `ckpt` 到 `async_flow_task.result`、置状态为 `TaskPending`（不计入 `TimeWindow` 与 `TaskSuccess` 指标）、清理 `cancelMap` 并立即释放 Worker，在 `delay`（或默认 `10s`）后通过 `EntryTask` 重入调度并由下次执行经 `ExecuteKit.PrevResult()` 读回检查点

#### Scenario: Zero WatchDog false-kill and clean shutdown for held tasks
- **WHEN** 长周期任务多次返回 `HoldResult` 持续挂起超过 `WatchDog` 阈值，或在存在活跃挂起定时器时调用 `Executor.Close()`
- **THEN** 挂起期间因状态回退为 `TaskPending` 且 `updated_at` 持续刷新，不会触发 `WatchDog` 超时误杀；`Close()` 时所有活跃挂起定时器被立即停止清理，Worker 随队列关闭优雅退出无泄漏

### Requirement: CancelFlow Remote CancelAction Callback and ExecuteKit Metadata Extension
`pkg/async` SHALL 扩展 `CancelAction` 取消回调机制与 `ExecuteKit` 任务元数据读取能力，并保证对全部存量非 IaC Action 100% 向后兼容：
- `pkg/async/action/action.go` MUST 新增 `CancelTask{FlowID string, TaskID string, Params types.JsonField, Result types.JsonField}` 结构体与 `CancelAction` 接口（`Cancel(kt *kit.Kit, task CancelTask) error`），采用显式结构体入参而不依赖 `context.WithValue` 或复用 `run.ExecuteKit`；
- `pkg/async/action/run/execute_kit.go` MUST 新增 `TaskMeta{FlowID, TaskID, PrevResult}`，在 `ExecuteKit` 接口中扩展 `FlowID() string`、`TaskID() string` 与 `PrevResult() types.JsonField`，保留既有 `NewExecuteContext(kt, shareData)` 签名不变并新增 `NewExecuteContextWithMeta(kt, shareData, meta)`；`executor.go`（`initWorkerTask`，同时重置 `task.HoldAfter = 0`）与 `watch_dog.go`（`handleRunningTasks`）MUST 注入当前任务的 `FlowID`、`TaskID` 与 DB 最新 `Result`；
- `Executor.CancelTasks(taskIDs)` MUST 先调用 `stopHoldTimers(taskIDs)` 停止对应挂起定时器，再取消运行中任务上下文；
- `Executor.CancelFlow(kt, flowId)` MUST 通过 `listAllFlowTasks` 分页拉取 Flow 下全部任务，筛选非终态任务（`TaskPending`/`TaskInit`/`TaskRollback`/`TaskFailed`/`TaskRunning`）先执行 `CancelTasks` 阻止挂起任务复活，再逐一调用 `invokeCancelAction`：若任务 `Result` 去空白非空且注册 Action 实现了 `action.CancelAction`，则在 `defer recover()` 保护下以 `CancelTask{FlowID, TaskID, Params, Result}` 回调 `Cancel(kt, cancelTask)`（错误与 panic 仅记录日志，不阻塞后续处理），随后更新 DB 任务状态为 `enumor.TaskCancel`；
- 未实现 `CancelAction` 或 `task.Result` 为空的存量任务 MUST 保持原有取消行为不变。

#### Scenario: Invoke CancelAction on CancelFlow with timer suppression and error/panic isolation
- **WHEN** 对包含 ① 实现 `CancelAction` 且 `result` 非空的挂起任务 A、② `Cancel` 返回错误或发生 panic 的任务 B、③ 未实现 `CancelAction` 的存量任务 C 的 Flow 调用 `CancelFlow`
- **THEN** 所有非终态任务的挂起定时器均先被停止防止复活；任务 A 收到带完整 `CancelTask` 的 `Cancel` 回调并置为 `TaskCancel`；任务 B 的错误或 panic 被捕获记日志且不阻塞 `CancelFlow` 将任务置为 `TaskCancel` 或取消其余任务；任务 C 维持原有取消行为无回归

#### Scenario: Preserve backward compatibility for existing non-IaC actions
- **WHEN** 既有非 IaC Action 继续使用原有 `Action` 接口与 `NewExecuteContext(kt, shareData)`
- **THEN** 所有既有非 IaC Action 无需修改即可编译并保持原有调度行为不变

