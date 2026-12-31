# iac-apply-async-poll-and-cancel Specification

## Purpose
定义 `ActionIaCApplyNode` 长周期异步固定间隔挂起轮询（`ApplyTaskResult{ApplyID}` 检查点、重启幂等与 `task_detail = running` 去重）、`CancelAction` 宽限期 `/stop` 与 `/result` 撤单收敛（不阻塞 `CancelFlow`）及 `cmd/task-server/logics/action/init.go` Action 注册规范。

## Requirements
### Requirement: Apply Async Fixed-Interval Hold Polling, Restart Idempotency, and TaskDetail Deduplication
`ActionIaCApplyNode` SHALL 支持北向 `/execute` 与 `/result` 返回异步 `status == "running"` 的非阻塞固定间隔挂起轮询状态机（不启用阶梯退避与 TTL 超时限制）：
- **返回 `running`（首次 `/execute` 或重入 `/result` 均经 `handleAsyncRunning` 处理）**：
  - MUST 校验 `strings.TrimSpace(resp.ApplyID) != ""`；若 `resp.ApplyID` 为空，视为北向协议异常，立即返回空检查点 `&taskserver.ApplyTaskResult{}` 并调用 `failApplyNode` 置 `TaskFailed` 与 `task_detail = failed`，严禁拿旧检查点 `ApplyID` 兜底或进入挂起循环；
  - 若响应携带增量 `resp.State != nil`，MUST 先调用 `persistAsyncRunningState` 写回 `iac_state`（若命中 `isDeposedDestroyOp(param)` 则跳过写回并记告警日志保护 `current` 槽位；写库报错直接判败）；
  - 返回 `&action.HoldResult{Checkpoint: &taskserver.ApplyTaskResult{ApplyID: resp.ApplyID}, After: time.Duration(constant.DefaultIaCAsyncInitialPollIntervalSec) * time.Second}`（固定 `10s`），释放 Worker 等待延迟重入；
- **延迟重入或进程重启恢复（`parseApplyCheckpoint(execKit.PrevResult())` 解析出 `ckpt.ApplyID != ""`）**：
  - MUST **跳过** `BatchUpdateTaskDetailState(..., running)`（避免重复写入 `running`）、**跳过** `evalApplyConfig` 与北向 `/execute`（确保整个生命周期零重复提单）；
  - 直接调用 `resumeAsyncApply`：通过 `resolveApplyCommonInstanceReq(param)` 提取插件三元组（`destroy` 无 `Block` 时从 `Prior` 提取），携带 `ckpt.ApplyID` 调用 1 次北向 `GetResult`，再交由 `handleExecuteResult` 统一分发：
    - 仍为 `running`：继续经 `handleAsyncRunning` 校验 `resp.ApplyID`、按需落盘增量 `State` 并固定 `10s` 挂起；
    - 变为 `succeeded`（无 `error` 级诊断）：按操作类型写回或删除 `iac_state`、更新 `task_detail = success` 并返回清空检查点 `&taskserver.ApplyTaskResult{}`（`{}`）；
    - 变为 `failed`（或 `succeeded` 伴随 `error` 级诊断）：通过 `handleApplyFailedResponse` 挽回非 `deposed` 销毁的 `resp.State != nil`、返回空检查点 `&taskserver.ApplyTaskResult{}` 并置 `TaskFailed` 与 `task_detail = failed`。

#### Scenario: Hold async Apply with fixed 10s polling, recover idempotently, and clear checkpoint on completion
- **WHEN** 北向 `/execute` 首次返回 `running`（含 `apply_id = "REQ001"` 及可选增量 `state`），后续挂起重入或进程重启恢复后调用 `/result` 返回 `running` 并最终返回 `succeeded`
- **THEN** 仅首次调用 `task_detail = running` 与 `/execute`；每次 `running` 均保存非 `deposed` 销毁的增量 `state` 并以固定 `10s` 返回 `HoldResult{Checkpoint: {ApplyID: "REQ001"}}`；终态写入 `iac_state`、返回空检查点 `{}` 并更新 `task_detail = success`

#### Scenario: Reject running response with empty apply_id without entering hold loop
- **WHEN** 北向 `/execute` 或 `/result` 返回 `status == "running"` 但 `apply_id` 为空或纯空白
- **THEN** 立即置 `TaskFailed` 与 `task_detail = failed`，返回空检查点 `{}`，不返回 `HoldResult` 也不沿用旧 `ckpt.ApplyID`

### Requirement: CancelAction Grace-Period Stop Convergence and Non-Blocking CancelFlow
`ActionIaCApplyNode` SHALL 实现 `action.CancelAction` 接口（`Cancel(kt *kit.Kit, task action.CancelTask) error`），在取消 Flow 时尽量通知远端停止并挽回状态，且绝不阻塞 `CancelFlow`：
- 解码 `task.Params` 为 `ApplyNodeTaskParam`（解码失败记录含 `flow_id`/`task_id`/`rid` 的错误日志并直接返回 `nil`）；经 `parseApplyCheckpoint(task.Result)` 提取 `ApplyID`（解码失败记日志但不中断后续 `task_detail` 取消更新）；
- 当 `ApplyID == ""` 时，直接调用 `markCancelDetail` 将 `task_detail` 置为 `enumor.TaskDetailCancel`（原因 `"canceled by flow cancel"`）并返回 `nil`；
- 当 `ApplyID != ""` 时，调用 `stopAndConverge`：
  - 基于 `kt.Ctx` 派生超时上限为 `DefaultIaCAsyncCancelGracePeriodSec`（`30s`）的子 Kit（`kt.NewSubKitWithCtx`），以 `resolveApplyCommonInstanceReq(param)` 与 `ApplyID` 调用北向 `Stop`；
  - 若 `/stop` 接口报错：对错误信息执行 `sanitizeSensitive` 脱敏（隐藏 `Prior.Private`）并记录结构化错误日志，直接收敛返回取消原因；
  - 若 `/stop` 返回非 `running` 终态：调用 `salvageTerminalStopState`——当 `param.Op == enumor.ApplyOpDestroy && resp.Status == enumor.IaCPluginTaskStatusSucceeded` 时调用 `removeIaCState` 删除状态记录，其余情况若 `resp.State != nil` 调用 `salvagePartialState`（受 `isDeposedDestroyOp` 保护）；
  - 若 `/stop` 返回 `running`：若携带 `resp.State != nil` 先执行 `salvagePartialState`，再进入 `pollStopGracePeriod` 在 `30s` 宽限期内以 `DefaultIaCAsyncCancelGracePollIntervalSec`（`1s`）为间隔循环调用 `GetResult`：
    - 轮询报错时记录脱敏错误日志并继续在宽限期内重试；
    - 变为非 `running` 终态时调用 `salvageTerminalStopState` 并立即结束；
    - 仍为 `running` 且带回 `State != nil` 时持续执行 `salvagePartialState`；
    - 宽限期耗尽仍为 `running` 时记录包含 `flow_id`、`task_id`、`block_id`、`apply_id`、`grace`、`rid` 的错误日志，保留已落盘增量状态不回滚，返回超时取消原因；
- 最终调用 `markCancelDetail` 将 `task_detail`（非空时）更新为 `enumor.TaskDetailCancel`，且 `Cancel` 恒返回 `nil` 不阻塞 `CancelFlow`。

#### Scenario: Converge CancelAction within grace period, preserve incremental state on timeout, and handle /stop errors without blocking
- **WHEN** `CancelFlow` 回调 `ActionIaCApplyNode.Cancel(kt, task)`，分别面对 ① `/stop` 直接返回终态（`destroy` 成功或 `apply` 失败带部分 `state`）、② `/stop` 返回 `running` 且在 `30s` 宽限期内每 `1s` 轮询收敛或宽限期耗尽仍 `running`、③ `/stop` 网络报错（错误文本含 `Prior.Private`）
- **THEN** ① `destroy` 成功删除状态、其余非空 `state` 挽回（`deposed` 销毁除外）；② 宽限期内持续落盘增量状态并在超时后记结构化错误日志保留已写回增量状态；③ 错误日志脱敏不含 `Prior.Private` 原文；三种情况最终均更新 `task_detail = cancel` 并返回 `nil` 不阻塞 `CancelFlow`

### Requirement: Action Registration in task-server Init
`cmd/task-server/logics/action/init.go` SHALL 完成 IaC 节点 Action 的统一注册：
- 注册 `actioniac.ActionIaCPlanNode{}` 对应 `enumor.ActionIaCPlanNode`（`"iac_plan_node"`）；
- 通过无参构造函数 `actioniac.NewActionIaCApplyNode()` 注册 `ActionIaCApplyNode` 对应 `enumor.ActionIaCApplyNode`（`"iac_apply_node"`），内部绑定真实 `pkg/iac/iacstate.StateManager`。

#### Scenario: Register Plan and Apply IaC node actions during task-server startup
- **WHEN** `task-server` 初始化调用 `cmd/task-server/logics/action/init.go` 中的 `register()`
- **THEN** `action.GetAction(enumor.ActionIaCPlanNode)` 与 `action.GetAction(enumor.ActionIaCApplyNode)` 均可获取已注册实例，且 `ActionIaCApplyNode` 已绑定复用 `iacstate.StateManager` 并实现 `action.CancelAction`

