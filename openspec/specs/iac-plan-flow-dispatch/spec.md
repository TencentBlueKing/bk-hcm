# iac-plan-flow-dispatch Specification

## Purpose

Plan 异步任务流创建（task_management + task_detail + async_flow）与 iac_run 在 Plan 阶段的原子更新。

## Requirements

### Requirement: IaC Plan 异步任务流枚举注册
`pkg/criteria/enumor` MUST 定义并纳入对应 `Validate()` 校验：
- `FlowIacPlan FlowName = "iac_plan"`（纳入 `FlowName.Validate()`）
- `ActionIacPlanNode ActionName = "iac_plan_node"`（纳入 `ActionName.Validate()`）
- `TaskManagementResIac TaskManagementResource = "iac"`（纳入 `TaskManagementResource.Validate()`）
- `TaskIacPlan TaskOperation = "iac_plan"`

#### Scenario: 新增枚举通过 Validate 校验
- **WHEN** 分别调用 `enumor.FlowIacPlan.Validate()`、`enumor.ActionIacPlanNode.Validate()`、`enumor.TaskManagementResIac.Validate()`
- **THEN** 三者均返回 `nil`

### Requirement: Plan 异步任务流创建与 iac_run 更新顺序
`PlanDispatcher.SubmitPlanFlow(kt, runID, bkBizID, nodes)` MUST 在接收有效 `runID`、`bkBizID` 与 `nodes` 后按以下固定边界顺序推进。发起方自行拼装的请求 MUST NOT 在发送前再次 `Validate()`。返回 `error` 前 MUST 记录脱敏错误日志。
1. 将 `nodes` JSON 序列化后调用 `IacRun.Update` 写入 `plan_graph`（`phase = enumor.RunPhasePlanBuilding`）。
2. 若 `len(nodes) == 0`，MUST NOT 创建 `task_management`、`task_detail` 或 `async_flow`，直接返回空提交结果。
3. 调用 `TaskManagement.Create` 创建任务管理单：`BkBizID = bkBizID`、`Source = TaskManagementSourceAPI.RefineByRequestSource(kt.RequestSource)`、`Vendors = []enumor.Vendor{}`、`AccountIDs = []string{}`、`Resource = TaskManagementResIac`、`State = TaskManagementRunning`、`Operations = []TaskOperation{TaskIacPlan}`。
4. 按 `constant.BatchOperationMaxLimit` 分批调用 `TaskDetail.Create`，为每个 `PlanNode` 创建一条状态为 `TaskDetailInit`、操作为 `TaskIacPlan`、`Param` 为 `&PlanTaskDetailParam{BlockID, Kind}` 的 `task_detail`。返回的 detail ID MUST 与 `nodes` 下标一一对应。
5. 调用 `IacRun.Update` 回写 `plan_task_management_id`。
6. 调用 `TaskServer.CreateCustomFlow` 创建 `IsInitState = true`、`Name = FlowIacPlan` 的自定义任务流：每个 `PlanNode` 生成一个 `CustomFlowTask`。`ActionID` 只要求在该 Flow 内唯一并作为 `DependOn` 的引用目标，`PlanNode.ID` 建图时就是这个序号，因此 `ActionID = action.ActIDType(node.ID)`、`DependOn` 直接使用 `node.DependOn`。`ActionName = ActionIacPlanNode`，`Params` 携带 `&PlanNodeTaskParam{BlockID, Kind, DependOn, Block, Prior, EffectiveCBD, TaskDetailID}`（不重复携带 `ActionID`、`bk_biz_id` 或 `run_id`）。
7. 调用 `TaskManagement.Update` 写入 `FlowIDs = []string{flowID}`，并按 `constant.BatchOperationMaxLimit` 分批调用 `TaskDetail.Update` 为每条 detail 写入 `FlowID = flowID` 与 `TaskActionIDs = []string{node.ID}`。
8. 调用 `IacRun.Update` 写入 `plan_flow_id = flowID`、`phase = enumor.RunPhasePlanRunning`，并在同一次更新中将 `plan_graph` 清空为 `[]`（Flow 创建后图已可通过 Flow Task 还原，立即释放大字段存储空间）。
9. 调用 `TaskServer.UpdateCustomFlowState` 将 `flowID` 从 `enumor.FlowInit` 推进至 `enumor.FlowPending`。`init` 不参与调度，关联落盘后必须由发起方做这次 CAS。不创建负载均衡使用的 `FlowSlaveOperateWatch` 从 Flow：该从 Flow 只负责监听主 Flow 终态并解锁 CLB 资源锁，Plan 没有这类资源锁。

#### Scenario: 正常提交 Plan 异步任务流
- **WHEN** `nodes` 包含两个有依赖关系的 `PlanNode` 且各下游客户端正常返回
- **THEN** 按上述 9 步顺序依次落盘 `plan_graph`、创建 `task_management` 与 2 条 `task_detail`、回写 `plan_task_management_id`、以 `IsInitState=true` 提交 2 个 Task 的 `FlowIacPlan`（`Params` 为 `PlanNodeTaskParam`）、回写任务单与明细关联、将 `iac_run` 更新为 `plan_running` 并写入 `plan_flow_id` 同时将 `plan_graph` 清空为 `[]`，最后将 Flow 状态从 `init` 更新为 `pending`

#### Scenario: 空 Plan 图跳过建流
- **WHEN** `nodes` 为空切片
- **THEN** 仅写入空 `plan_graph`，不调用 `TaskManagement.Create`、`TaskDetail.Create` 与 `CreateCustomFlow`

### Requirement: Plan 建流失败时的清理与 iac_run 失败落盘
在 `TaskManagement.Create` 之后、`UpdateCustomFlowState` 成功之前任意一步返回错误时，`SubmitPlanFlow` MUST 将 `iac_run` 更新为 `phase = enumor.RunPhaseFailed` 并写入 `reason`；若 `task_management` 已创建且 Flow 尚未启动，MUST 尝试调用 `TaskManagement.Cancel` 取消该任务单，且取消失败 MUST NOT 掩盖原始错误。

#### Scenario: CreateCustomFlow 失败时取消孤立任务单并标记 run 失败
- **WHEN** `TaskManagement.Create` 与 `TaskDetail.Create` 成功，但 `CreateCustomFlow` 返回错误
- **THEN** `SubmitPlanFlow` 调用 `TaskManagement.Cancel` 取消已创建的任务单，调用 `IacRun.Update` 将 `phase` 置为 `failed` 并写入 `reason`，且向调用方返回原始建流错误

#### Scenario: 启动 Flow 前不得提前推进 iac_run 到 plan_running
- **WHEN** `TaskDetail.Update` 返回错误
- **THEN** 不调用 `UpdateCustomFlowState`，`iac_run` 不会进入 `plan_running`，最终被更新为 `failed`
