## Context

调度器在 HCL 解析之后调用 `orchestrator.Execute`。上一变更已经在 `cmd/iac-server/logics/orchestrator` 冻结了入口签名，并在 `pkg/client/data-service/global` 提供了 `IacRunClient`、`IacStateClient`；`iac-server` 的 `client.ClientSet` 已同时具备 `DataService()`（含 `IacRun`、`TaskManagement`、`TaskDetail`）与 `TaskServer()`（含 `CreateCustomFlow`、`UpdateCustomFlowState`）。

本变更完成 Plan 阶段的三个闭环环节：
1. 由 `[]*iacparser.Block` 与内存 `State` 构建无环的 Plan 图并完成 CBD 向上游 `resource` 传播；
2. 发起 Plan 异步任务流（`task_management` + `task_detail` + `async_flow`），按阶段更新 `iac_run`，并在 Flow 创建完成后立即清空 `iac_run.plan_graph` 释放大字段空间；
3. 在外部拿到各节点 `PlanTaskResult` 后合成 `[]PlanRecord`，并将 `plan_results` 与后续阶段回写 `iac_run`。

`task-server` 中真正调用 `hc-service` 的 Action 执行逻辑不在本次实现；本变更负责发起异步任务流并定义 Task 入参契约。

## Goals / Non-Goals

**Goals:**

- 在 `cmd/iac-server/logics/orchestrator` 定义 `PlanNode`、`PlanNodeTaskParam`、`PlanTaskDetailParam`、`PlanTaskResult`、`PlanRecord`、`StateRecord`、`ObjectRecord`、`PlanFlowSubmitResult`。
- 在 `pkg/criteria/enumor` 补齐 `FlowIacPlan`、`ActionIacPlanNode`、`TaskManagementResIac`、`TaskIacPlan` 枚举与校验。
- 提供 `BuildPlanGraph(kt, blocks, state)` 与 `SynthesizePlan(kt, nodes, results, state)`：建图采用 Builder 模式（`planGraphBuilder`）完成编号、依赖边、孤儿识别、无环校验与 CBD 传播；合成按 11 级优先级产出 `enumor.ApplyAction`，处理 `import` 与同名 `resource` 共存、`HasDiff == nil`、历史 `Deposed` 与 `prevent_destroy`；错误返回前均记录脱敏日志。
- 提供 Plan 异步任务流提交与合成结果落盘逻辑：直接使用 `*dataservice.Client` 与 `*tsclient.Client` 按仓库既有规范创建 `task_management`、`task_detail` 与 `IsInitState=true` 的自定义 `async_flow`，回写关联、清空 `iac_run.plan_graph` 并启动 Flow，同时更新 `iac_run` 的 `plan_graph`、`plan_task_management_id`、`plan_flow_id`、`plan_results`、`phase`、`reason`。
- 三个领域错误使用本包哨兵，文案只含 `block_id` 与动作名。
- 1000 个节点、3000 条边的建图加传播耗时小于 15ms。

**Non-Goals:**

- 不实现 `task-server` 侧的 `ActionIacPlanNode` 执行器，不调用 `hc-service` 北向 `POST /plan` / `read_data` / `import`。
- 不实现 `async_flow` 轮询等待、进程异常退出后的断点恢复与 `Execute` 全链路双模式调度（归属《Flow双模式调度与中断幂等恢复》）。
- 不展开动态 `count` / `for_each`。
- 不建 Apply 图、不提交 Apply 异步任务流、不更新 `iac_state`。
- 不实现 `data-service` 的 `iac_run` / `iac_state` handler、DAO 与建表（归属存储适配子需求）。
- 不在本变更计算 `TriggeredBy` 或 `ReplacePaths`。这两个字段由 Plan Task 写入 `PlanTaskResult`，合成函数只读取。

## Decisions

### 1. 代码组织与依赖边界

- **决策**：所有代码落在 `cmd/iac-server/logics/orchestrator`（`package orchestrator`），文件按职责拆分：
  - `plan_types.go`：`PlanNode`、`PlanNodeTaskParam`、`PlanTaskDetailParam`、`PlanTaskResult`、`PlanRecord`、`StateRecord`、`ObjectRecord`、`PlanFlowSubmitResult`。
  - `plan_errors.go`：`ErrMissingDependency`、`ErrGraphCycle`、`ErrPreventDestroy`。
  - `plan_graph.go`：`BuildPlanGraph`、`planGraphBuilder`（Builder 模式封装建图上下文）、孤儿识别、Kahn 环检测、CBD 传播。
  - `plan_synthesize.go`：`SynthesizePlan`、`HasDiff` 回退对比、历史 `Deposed` 追加、`prevent_destroy` 校验。
  - `plan_flow.go`：`PlanDispatcher`（封装 `SubmitPlanFlow` 与 `CompletePlan`），直接持有项目内的 `*dataservice.Client` 与 `*tsclient.Client` 本体。
- **理由**：与上一变更确定的包路径及仓库既有用法一致，不额外引入多余的包内客户端接口。单元测试沿用仓库 `httptest.NewServer` + `client.NewClientSet` 方式，既能验证每次 HTTP 请求路径、方法、请求体校验与调用顺序，又能避免额外维护 mock interface。
- **备选**：为项目内常用 client 再抽一层包内窄接口。引入额外抽象样板且无法覆盖真实 client 路径与 JSON 编解码，排除。

### 2. 异步任务流相关枚举与任务参数契约

- **决策**：在 `pkg/criteria/enumor` 新增并纳入 `Validate()`：
  - `FlowIacPlan FlowName = "iac_plan"`（加入 `defaultFlowNameMap`）
  - `ActionIacPlanNode ActionName = "iac_plan_node"`（加入 `ActionName.Validate()`）
  - `TaskManagementResIac TaskManagementResource = "iac"`（加入 `TaskManagementResource.Validate()`）
  - `TaskIacPlan TaskOperation = "iac_plan"`
- **任务参数契约**：
  - `PlanNodeTaskParam` 只包含执行节点所需字段：`BlockID`、`Kind`、`DependOn`、`Block`、`Prior`、`EffectiveCBD`、`TaskDetailID`，并带 `Validate()`。不重复携带 `ID`（已在 `CustomFlowTask.ActionID` 体现）、`bk_biz_id`（异步任务不关心业务归属）或 `run_id`。
  - `PlanTaskDetailParam` 只包含 `BlockID`、`Kind` 及 `Validate()`（`run` 通过 `task_management_id` 关联，节点序号写在 `task_detail.task_action_ids`）。

### 3. Plan 节点编号、依赖边、孤儿与 CBD 传播

`BuildPlanGraph(kt *kit.Kit, blocks []*iacparser.Block, state map[string]StateRecord) ([]PlanNode, error)` 采用 Builder 模式（`planGraphBuilder`）顺序推进且不修改入参，错误返回前统一记录脱敏日志：

1. **节点与编号**：先按 `blocks` 顺序为配置节点分配 `"1"`、`"2"`……；再按 `block_id` 字典序追加孤儿节点。`DependOn` 存前置节点序号，对齐 `async_flow_task.action_id varchar(64)`。
2. **状态地址映射与共存规则**：普通节点的状态键为 `block.BlockID`；`import` 节点按成对跳过 `module.<name>` 前缀（正确处理方括号引号内的点号与模块名为 `import` 的场景，如 `module.import.import.tencentcloud_vpc.v`、`module.net["a.import.b"].import.tencentcloud_vpc.v`），只剥离紧跟模块前缀后的节点级 `import.` 段，映射到 `to` 地址读取 `state[to].Current`。同一状态地址允许 1 个 `import` 与 1 个同名 `resource` 共存并共享 `Prior`，其余地址碰撞报错。
3. **孤儿识别**：`state` 中 `Current != nil` 且不在本次配置状态地址集合中的实例生成 `Block == nil` 的孤儿节点（`Kind` 与 `Prior` 取自该 State）。孤儿节点不加入 `configIndex`（防止配置错误依赖已删除孤儿）；`import` 不占独立状态地址，不产生孤儿；仅含 `Deposed` 而 `Current == nil` 的记录不生成 `PlanNode`。
4. **依赖与无环校验**：解析每个配置节点的 `Block.DependsOn`，目标不在 `configIndex` 中时返回 `ErrMissingDependency`（文案含缺失 `block_id`）。用 Kahn 算法检测环，存在未出队节点时返回 `ErrGraphCycle`（文案含受环影响的 `block_id`）。
5. **CBD 传播**：仅对 `Kind == resource` 生效。从 `Lifecycle.CreateBeforeDestroy == true` 的 `resource` 沿 `DependsOn` 反向遍历，把途经的所有 `resource` 标为 `EffectiveCBD = true`；遇到 `data` 或 `import` 时停止向该分支继续传播且不打标。传播不新增也不翻转边。

### 4. Plan 异步任务流创建与 `iac_run` 更新

对齐仓库既有异步任务创建规范（参考 `cmd/cloud-server/logics/load-balancer/cond_sync_executor.go`），`PlanDispatcher.SubmitPlanFlow(kt, runID, bkBizID, nodes)` 只接收 run 上实际用到的 `runID` 与 `bkBizID`，按固定边界顺序推进。发起方自行拼装的请求不再发送前自校验。每一步返回错误前记录脱敏日志：

```
1. 序列化 nodes 写入 iac_run.plan_graph（phase = plan_building）
2. 无节点（len(nodes) == 0）时：不建 task_management 与 async_flow，直接返回空提交结果，由调用方直接进入合成收口
3. data-service TaskManagement.Create：
   - BkBizID = bkBizID
   - Source = enumor.TaskManagementSourceAPI.RefineByRequestSource(kt.RequestSource)
   - Vendors = []enumor.Vendor{}（IaC 编排跨插件不绑定单云厂商，传空非 nil 切片以满足 required 校验）
   - AccountIDs = []string{}（同上，传空非 nil 切片）
   - Resource = enumor.TaskManagementResIac
   - State = enumor.TaskManagementRunning
   - Operations = []enumor.TaskOperation{enumor.TaskIacPlan}
4. data-service TaskDetail.Create（按 `constant.BatchOperationMaxLimit` 分批，返回的 detail ID 与 `nodes` 下标一一对应）：
   - 每个 PlanNode 一条 detail：BkBizID、TaskManagementID、Operation = TaskIacPlan、State = TaskDetailInit、Param = &PlanTaskDetailParam{BlockID, Kind}
5. data-service IacRun.Update：回写 plan_task_management_id（守住任务单创建边界）
6. task-server CreateCustomFlow（IsInitState = true）：
   - Name = enumor.FlowIacPlan
   - Tasks：每个 PlanNode 对应一个 CustomFlowTask：
     - ActionID = action.ActIDType(node.ID)。ActionID 只在单条 Flow 内唯一，并作为 DependOn 的引用目标；PlanNode.ID 建图时就是这个序号，DependOn 存的也是它，因此两者使用同一值。业务身份仍是 BlockID
     - ActionName = enumor.ActionIacPlanNode
     - DependOn = []action.ActIDType(node.DependOn)，任务参数里的 DependOn 直接引用 node.DependOn
     - Params = &PlanNodeTaskParam{BlockID, Kind, DependOn, Block, Prior, EffectiveCBD, TaskDetailID}
7. 关联回写：
   - TaskManagement.Update：写入 FlowIDs = []string{flowID}
   - TaskDetail.Update（按批次）：为每条 detail 写入 FlowID = flowID 与 TaskActionIDs = []string{node.ID}
8. data-service IacRun.Update：写入 plan_flow_id = flowID、phase = enumor.RunPhasePlanRunning，并同步将 plan_graph 清空为 []（Flow 已完整落盘所有节点参数，清空 plan_graph 释放大字段存储空间；后续 Apply 阶段清空 apply_graph 同理）
9. task-server UpdateCustomFlowState：将 flowID 从 enumor.FlowInit CAS 推进到 enumor.FlowPending 启动执行
```

- **失败处理**：
  - 步骤 4 之后、步骤 9 之前任意一步失败：若已创建 `task_management` 且尚未启动 Flow，尝试调用 `TaskManagement.Cancel` 取消孤立任务单（取消失败仅记日志不掩盖原错误）；同时调用 `IacRun.Update` 将 `phase` 置为 `failed` 并写入脱敏后的 `reason`。
- **关于 Flow 创建后清空 `plan_graph`**：`plan_graph` 在大编排规模下体量很大，仅在建流前作为断点快照使用；一旦 Flow 创建并完成关联回写，图结构可随时通过 `async_flow_task`（`ActionID` + `PlanNodeTaskParam`）还原，因此在步骤 8 推进 `plan_running` 时立即将其置为 `[]` 释放存储空间。
- **关于 `IsInitState = true`**：先以 `init` 创建 Flow，完成 `task_management.flow_ids`、`task_detail` 与 `iac_run.plan_flow_id` 回写后再推 `pending`，防止 `task-server` 在关联尚未落盘前就开始消费节点。`init` 不参与调度，这次 CAS 必须由发起方执行，对应 `CondSyncLoadBalancerExecutor.startFlow`；负载均衡解绑执行器把它藏在 `lockResFlowStatus` 里，不在 `Run` 的前三步。Plan 没有 CLB 资源锁，因此不创建 `FlowSlaveOperateWatch` 从 Flow。该从 Flow 只负责轮询主 Flow 终态并解锁负载均衡资源。

### 5. 动作合成与 `iac_run` 结果落盘

`SynthesizePlan(kt *kit.Kit, nodes []PlanNode, results map[string]PlanTaskResult, state map[string]StateRecord) ([]PlanRecord, error)` 按固定 11 级优先级为每个 `PlanNode` 生成 `DeposedKey == ""` 的 `PlanRecord`（错误返回前统一记录脱敏日志）：

| 顺序 | 条件 | 动作 |
| --- | --- | --- |
| 1 | `Block == nil` 且 `Kind == resource` | `Delete` |
| 2 | `Block == nil` 且 `Kind == data` | `Forget` |
| 3 | `Kind == import` 且 `Prior != nil` | `NoOp` |
| 4 | `Kind == import` 且 `Prior == nil` | `Import` |
| 5 | `Kind == data` 且 `Block != nil` | `Read` |
| 6 | `Kind == resource` 且 `Block != nil`、`Prior == nil` 且 `DependOn` 含同目标地址 `import` 节点 | `NoOp` |
| 7 | `Block != nil` 且 `Prior == nil` | `Create` |
| 8 | `ReplacePaths` 或 `TriggeredBy` 非空，且 `EffectiveCBD` | `CreateThenDelete` |
| 9 | `ReplacePaths` 或 `TriggeredBy` 非空 | `DeleteThenCreate` |
| 10 | `HasDiff != nil` | `true` 为 `Update`，`false` 为 `NoOp` |
| 11 | `HasDiff == nil` | `UnknownPaths` 非空，或 `PlannedState` 与 `Prior.State` 深度不等，则为 `Update`，否则为 `NoOp` |

- `results` 以 `PlanNode.ID`（即 `async_flow_task.action_id`）为键。每个非孤儿节点必须存在 `PlanTaskResult` 且 `Status == "Succeeded"`；孤儿节点没有 Plan Task，不查 `results`。`PlanTaskResult` 是对 flow task 状态和 Action 输出加工后的结构，转换层尚未实现。
- `HasDiff` 的 JSON 名为 `has_diff`，类型为 `*bool`，不带 `omitempty`。`HasDiff == nil` 时把 `Prior.State` 解码为 `map[string]any` 再与 `PlannedState` 深度比较；解码失败返回错误且不泄露原始字节。
- 节点记录之后，按 `(block_id, deposed_key)` 字典序扫描 `state` 中所有 `Deposed`，每条追加一条 `Action = Delete`、`DeposedKey = 原键` 的 `PlanRecord`。
- `prevent_destroy` 校验：对 `Block != nil && Block.Lifecycle != nil && Block.Lifecycle.PreventDestroy` 的节点，若合成动作为 `Delete`、`CreateThenDelete` 或 `DeleteThenCreate`，返回 `ErrPreventDestroy`（含 `block_id` 与动作名）。

`PlanDispatcher.CompletePlan(kt, run, nodes, results, state)` 负责收口落盘：
- 调用 `SynthesizePlan(kt, nodes, results, state)`；
- 失败时（含 `ErrPreventDestroy` 或缺少任务结果）调用 `IacRun.Update` 写入 `phase = failed`、`reason = err.Error()` 并返回该错误；
- 成功时将 `[]PlanRecord` 序列化写入 `iac_run.plan_results`，并按 `run.Mode` 推进阶段：`plan_only` → `succeeded`，`plan_and_apply` → `apply_building`。

### 6. 错误哨兵与脱敏

`plan_errors.go` 导出 `ErrMissingDependency`、`ErrGraphCycle`、`ErrPreventDestroy`。通过 `fmt.Errorf("%w: ...", sentinel)` 附带 `block_id`、属性路径名或动作枚举，错误文案与错误日志均不输出 `Prior.State`、`Private` 或 `Config`。

## Risks / Trade-offs

- **[Risk] `task-server` 在 `AddCustomFlow` 时会通过 `action.GetAction(ActionIacPlanNode)` 校验 Action 已注册；在执行器子需求合入前，调用真实 `task-server` 会报 `action not exist`** → **Mitigation**：本变更只负责发起端契约与调用编排，单元测试用 `httptest.NewServer` 配合真实 `ClientSet` 验证路径、请求体与顺序；在后续 task-server 执行器子需求中注册 `ActionIacPlanNode` 后即可端到端跑通。
- **[Risk] `CreateManagementField` 的 `Vendors` / `AccountIDs` 若传 `nil` 会被 validator 拦截** → **Mitigation**：统一显式构造非 nil 空切片 `[]enumor.Vendor{}` 与 `[]string{}`，并在单测中调用真实 `req.Validate()` 断言通过。
- **[Risk] 步骤 6（CreateCustomFlow）成功但步骤 8（回写 `iac_run.plan_flow_id`）失败，可能产生未被 `iac_run` 记录的 `init` 态 Flow** → **Mitigation**：由于 Flow 处于 `init` 态，不会被 `task-server` 调度执行，不会产生云上副作用；同时取消 `task_management` 并将 `iac_run` 标记 `failed`。
- **[Risk] `HasDiff == nil` 时 JSON 解码数值类型差异导致误判 `Update`** → **Mitigation**：`Prior.State` 与 `PlannedState` 使用同一 `map[string]any` 反序列化口径，单测覆盖相等、不等、`UnknownPaths` 非空三种情况。

## Migration Plan

新增 `enumor` 常量和 `orchestrator` 下的 `plan_*.go` 文件，不改已有接口签名和表结构。回滚时删除新增文件与枚举分支即可。

## Open Questions

- `task_detail` 的创建与更新按 `constant.BatchOperationMaxLimit`（100）分批。每个 Plan 节点的 `TaskActionIDs` 不同，不能走要求同一批共用 `TaskActionIDs` 的 `BatchUpdate`。
- 孤儿删除是否遵守历史 `prevent_destroy` 仍待后续确认，本变更只看本次 `Block.Lifecycle`。
