# iac-apply-flow-dispatch Specification

## Purpose

Apply 异步任务流枚举注册、任务流创建（task_management + task_detail + async_flow）与 iac_run 在 Apply 发起阶段的更新。

## Requirements

### Requirement: IaC Apply 异步任务流枚举注册
`pkg/criteria/enumor` MUST 定义并纳入对应 `Validate()` 校验：
- `FlowIacApply FlowName = "iac_apply"`（纳入 `FlowName.Validate()`）
- `ActionIacApplyNode ActionName = "iac_apply_node"`（纳入 `ActionName.Validate()`）
- `TaskIacApply TaskOperation = "iac_apply"`

#### Scenario: Apply 新增枚举通过 Validate 校验
- **WHEN** 分别调用 `enumor.FlowIacApply.Validate()` 与 `enumor.ActionIacApplyNode.Validate()`
- **THEN** 两者均返回 `nil`

### Requirement: Apply 异步任务流创建与 iac_run 更新顺序
`ApplyDispatcher.SubmitApplyFlow(kt *kit.Kit, runID string, bkBizID int64, nodes []ApplyNode)` MUST 在校验 `kt != nil && runID != ""` 后按以下固定边界顺序推进：
1. 将 `nodes` JSON 序列化后调用 `IacRun.Update` 写入 `apply_graph`（`phase = enumor.RunPhaseApplyBuilding`）。
2. 若 `len(nodes) == 0`，MUST NOT 创建 `task_management`、`task_detail` 或 `async_flow`，直接调用 `IacRun.Update` 将 `phase` 更新为 `enumor.RunPhaseSucceeded`（清空 `apply_graph` 为 `[]`）并返回空提交结果。
3. 调用 `TaskManagement.Create` 创建任务管理单：`BkBizID = bkBizID`、`Source = TaskManagementSourceAPI.RefineByRequestSource(kt.RequestSource)`、`Vendors = []enumor.Vendor{}`、`AccountIDs = []string{}`、`Resource = TaskManagementResIac`、`State = TaskManagementRunning`、`Operations = []TaskOperation{TaskIacApply}`。
4. 按 `constant.BatchOperationMaxLimit` 分批调用 `TaskDetail.Create`，为每个 `ApplyNode` 创建一条状态为 `TaskDetailInit`、操作为 `TaskIacApply`、携带 `ApplyTaskDetailParam{BlockID, Kind, Op, DeposedKey}` 的 `task_detail`。
5. 调用 `IacRun.Update` 回写 `apply_task_management_id`。
6. 调用 `TaskServer.CreateCustomFlow` 创建 `IsInitState = true`、`Name = FlowIacApply` 的自定义任务流：每个 `ApplyNode` 生成一个 `CustomFlowTask`，`ActionID = action.ActIDType(node.ID)`、`ActionName = ActionIacApplyNode`、`DependOn` 对应 `node.DependOn`、`Params` 携带 `ApplyNodeTaskParam`（含 `BlockID`、`Kind`、`Op`、`DeposedKey`、`DependOn`、`Block`、`Prior` 与 `TaskDetailID`）。
7. 调用 `TaskManagement.Update` 写入 `FlowIDs = []string{flowID}`，并分批调用 `TaskDetail.Update` 为每条 detail 写入 `FlowID = flowID` 与 `TaskActionIDs = []string{node.ID}`。
8. 调用 `IacRun.Update` 写入 `apply_flow_id = flowID`、`phase = enumor.RunPhaseApplyRunning`，并将 `apply_graph` 清空为 `[]`。
9. 调用 `TaskServer.UpdateCustomFlowState` 将 `flowID` 从 `enumor.FlowInit` 推进至 `enumor.FlowPending`。

#### Scenario: 正常提交非空 Apply 异步任务流
- **WHEN** `nodes` 包含有依赖关系的多个 `ApplyNode` 且下游服务正常返回
- **THEN** 按上述顺序依次落盘 `apply_graph`、创建 `task_management` 与 `task_detail`、回写 `apply_task_management_id`、提交 `IsInitState=true` 的 `FlowIacApply`、绑定任务单与明细、更新 `iac_run` 为 `apply_running` 并清空 `apply_graph` 为 `[]`，最后将 Flow 从 `init` 推至 `pending`

#### Scenario: 全 NoOp 产生空 Apply 图时直接推进 run 至 succeeded
- **WHEN** `nodes` 为空切片
- **THEN** 不调用 `TaskManagement.Create`、`TaskDetail.Create` 与 `CreateCustomFlow`，并将 `iac_run.phase` 更新为 `enumor.RunPhaseSucceeded`

### Requirement: Apply 建流失败时的清理与 iac_run 失败落盘
在 `TaskManagement.Create` 成功之后、`UpdateCustomFlowState` 成功之前任意一步返回错误时，`SubmitApplyFlow` MUST 将 `iac_run` 更新为 `phase = enumor.RunPhaseFailed` 并写入脱敏 `reason`；同时 MUST 尝试调用 `TaskManagement.Cancel` 取消已创建的孤立任务单，且取消失败 MUST NOT 掩盖原始错误。

#### Scenario: CreateCustomFlow 失败时取消孤立任务单并标记 run 失败
- **WHEN** `TaskManagement.Create` 与 `TaskDetail.Create` 成功，但 `CreateCustomFlow` 返回错误
- **THEN** 调用 `TaskManagement.Cancel` 取消该任务单，调用 `IacRun.Update` 将 `phase` 置为 `failed` 并写入 `reason`，且返回原始建流错误
