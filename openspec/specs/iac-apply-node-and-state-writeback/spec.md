# iac-apply-node-and-state-writeback Specification

## Purpose
定义 `task-server` 中 `ActionIaCApplyNode`（`iac_apply_node`）的同步执行与状态写回规范，涵盖无参构造集成 `pkg/iac/iacstate.StateManager`、放弃 `ShareData` 的一次性全量严格 `EvalBlock` 求值、`(op, kind)` 北向分发、写库失败阻断下游以及带 `deposed` 销毁槽位保护的部分落地状态挽回。

## Requirements
### Requirement: ActionIaCApplyNode Construction and pkg/iac/iacstate StateManager Integration
`ActionIaCApplyNode`（`action_name = "iac_apply_node"`）SHALL 直接集成已合入的 `pkg/iac/iacstate.StateManager` 持久化状态引擎，不再自建内存假状态管理器：
- `NewActionIaCApplyNode()` MUST 为无参构造函数，内部通过 `iacstate.NewStateManager(actcli.GetDataService())` 初始化并缓存 `*iacstate.StateManager`；初始化失败直接 `panic`，保证注册后运行时 `stateMgr` 恒非空；
- 所有状态读写 MUST 以 `(kt.TenantID, param.RepositoryID, param.BlockID)` 为隔离维度：
  - `upsertIaCState` 构造 `*iacstate.UpsertAppliedReq{RepositoryID, BlockID, Kind: toIacStateKind(param.Kind), Object, DeposedKey, FlowID}`（`enumor.BlockKindData` 映射为 `enumor.IacStateKindData`，其余映射为 `enumor.IacStateKindResource`）委托 `stateMgr.UpsertAppliedState` 完成落库（包含普通 `#apply`、CBD `#apply` 旧 `current` 迁入 `deposed[key]` 与 `deposed_key` 重复校验、`import.` 前缀剥离及 `import_from_spec_id` 清理）；
  - `removeIaCState` 构造 `*iacstate.RemoveDestroyedReq{RepositoryID, BlockID, DeposedKey, FlowID}` 委托 `stateMgr.RemoveDestroyedState` 完成清理（包含删除指定 `deposed_key`、两槽皆空物理删行，以及存在未删完 `deposed` 时保留行仅置 `current = NULL`）。

#### Scenario: Construct ActionIaCApplyNode with shared iacstate StateManager
- **WHEN** `cmd/task-server/logics/action/init.go` 调用 `NewActionIaCApplyNode()` 注册 Apply Action
- **THEN** 构造期内部基于 `actcli.GetDataService()` 创建并复用 `*iacstate.StateManager`（初始化异常即 `panic` 暴露配置错误），运行时直接调用该实例操作 `iac_state`

### Requirement: Apply Cross-Node Strict Evaluation without ShareData
`ActionIaCApplyNode` SHALL 放弃 `ShareData`（全程 `ShareData` 读写调用次数为 `0`），通过 `stateMgr.GetDependencyStates` 读取上游真实状态并执行一次性全量严格求值：
- 当 `len(param.Block.PendingExprs) == 0` 时，`evalApplyConfig` MUST 直接返回 `param.Block.Config`，不触发 `stateMgr.GetDependencyStates` 读操作；
- 当 `len(param.Block.PendingExprs) > 0` 时，`evalApplyConfig` MUST 调用 `a.stateMgr.GetDependencyStates(kt, param.RepositoryID, param.Block.DependsOn)` 拉取上游已生效的 `current.state`（行缺失或仅剩 `deposed` 且 `current == nil` 时直接返回错误，严禁误取 `deposed` 旧对象），再将完整 `PendingExprs` 一次性传入 `iacparser.NewParser().EvalBlock` 严格求值；
- 依赖加载失败或任意表达式求值失败时，MUST 立即调用 `failApplyNode` 置 `task_detail = failed` 并返回空检查点 `&taskserver.ApplyTaskResult{}` 与错误，严禁发起任何北向调用。

#### Scenario: Evaluate Apply PendingExprs strictly from iac_state current slot
- **WHEN** Apply 节点携带非空 `PendingExprs` 与 `DependsOn` 执行 `evalApplyConfig`
- **THEN** 全程不读写 `ShareData`，通过 `stateMgr.GetDependencyStates(kt, param.RepositoryID, param.Block.DependsOn)` 拉取上游 `current.state` 并调用 `EvalBlock` 一次性求值；若任一上游缺失或 `current == nil`，或表达式求值失败，则立即报错失败且零北向调用

### Requirement: ActionIaCApplyNode Synchronous Routing, Writeback Failure Blocking, and Partial State Salvage with Deposed Protection
`ActionIaCApplyNode` SHALL 执行严格入参校验、按 `(op, kind)` 分发北向执行、保障写库失败阻断下游以及带 `deposed` 槽位保护的部分落地状态挽回：
- 执行前 MUST 校验参数类型非空、`kt.TenantID` 非空及 `param.Validate()`；校验失败且 `param.TaskDetailID` 非空时尝试 `failApplyNode` 写回失败原因后返回错误；
- 首次执行（非挂起重入）MUST 先调用 `actionflow.BatchUpdateTaskDetailState` 将 `task_detail` 置为 `running`，再按 `(op, kind)` 分发：
  - `op == "forget"`：零北向调用，调用 `removeIaCState` 删除状态记录并更新 `task_detail = success`，返回 `&taskserver.ApplyTaskResult{}`；
  - `op == "destroy"`：固定 `Config = nil`，从 `param.Prior` 提取插件定位三元组与 `PriorState`/`PriorPrivate`/`PriorIdentity` 调用北向 `Execute`；
  - `op == "apply"` 且 `kind == "data"`：求值后调用 `ReadData`，检查 `hasErrorDiagnostics`，组装 `*iacstate.StateObject` 后执行 `commitSyncUpsertAndSucceed`；
  - `op == "apply"` 且 `kind == "import"`：求值后经 `extractImportID` 提取非空 `import_id` 调用 `Import`，检查 `hasErrorDiagnostics`，组装 `*iacstate.StateObject`（含 `Private`/`Identity`）后执行 `commitSyncUpsertAndSucceed`；
  - `op == "apply"` 且 `kind == "resource"`：求值后调用 `applyIgnoreChanges` 还原存量资源被忽略属性，再调用 `Execute`（`param.Prior == nil` 按新建执行，`param.Prior != nil` 透传 `PriorState`/`PriorPrivate`/`PriorIdentity`/`Recompute`）；
- 同步终态处理与写库失败阻断：
  - `Execute` 返回 `succeeded` 且无 `error` 级 `diagnostics`：`destroy` 调用 `removeIaCState` 并更新 `task_detail = success`；`apply` 通过 `commitSyncUpsertAndSucceed` 先调 `upsertIaCState` 再更新 `task_detail = success`；若 `stateMgr` 写回或删除失败，MUST 调用 `failApplyNode` 置 `TaskFailed` 与 `task_detail = failed` 阻断下游节点；
  - `Execute` 返回 `succeeded` 但含 `error` 级 `diagnostics`，或返回 `failed`（优先取 `resp.Message` 作为错误原因）：走 `handleApplyFailedResponse`，若 `resp.State != nil` 先执行 `salvagePartialState` 挽回部分落地状态，再返回空检查点 `&taskserver.ApplyTaskResult{}` 并调 `failApplyNode`（脱敏 `Prior.Private`）置 `TaskFailed`；`resp.State == nil` 时不写库；
- **`deposed` 销毁槽位保护（`isDeposedDestroyOp`）**：当 `param.Op == enumor.ApplyOpDestroy && strings.TrimSpace(param.DeposedKey) != ""` 时，`salvagePartialState` MUST 跳过 `upsertIaCState` 并输出告警日志，严禁将正在销毁的 `deposed` 旧对象状态写回覆盖 `current` 槽位中正在服役的新对象；普通 `destroy`（非 `deposed`）部分落地时，`buildStateObjectFromExecute` 从 `param.Prior` 回填 `Plugin`/`PluginInstanceID`/`Type`/`DependsOn` 后落库。

#### Scenario: Route forget, destroy, data, import, and resource Apply nodes and block downstream on state writeback failure
- **WHEN** 分别执行 `forget`、`destroy`、`apply`+`data`/`import`/`resource` 同步节点，以及北向 `Execute` 返回 `succeeded` 但 `stateMgr` 写库报错的场景
- **THEN** 各类节点准确命中预期北向接口并按规则更新 `iac_state` 与 `task_detail`（返回空检查点 `{}`）；当 `stateMgr` 写库失败时，节点置 `TaskFailed` 与 `task_detail = failed` 阻断下游执行

#### Scenario: Salvage partial state on failure while protecting current slot during deposed destroy
- **WHEN** ① 普通 `apply` 或普通 `destroy` 执行失败且北向返回 `resp.State != nil`；② `op == "destroy"` 且 `deposed_key != ""` 的 CBD 旧对象销毁失败并返回 `resp.State != nil`；③ 执行失败且 `resp.State == nil`
- **THEN** ① 先将部分落地 `State` 写回 `iac_state` 再置 `TaskFailed` 与脱敏 `task_detail = failed`；② 跳过 `upsertIaCState` 并记录告警日志，确保 `current` 槽位新实例不被旧对象覆盖；③ 不调用 `stateMgr` 写库直接置 `TaskFailed`

