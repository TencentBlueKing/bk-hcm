# iac-plan-synthesize Specification

## Purpose

9 类动作合成、HasDiff 缺省回退、历史 Deposed 的 Delete 记录、prevent_destroy 阻断，以及合成结果落盘 iac_run。

## Requirements

### Requirement: 9 类 PlanRecord.Action 按固定优先级合成
`SynthesizePlan(kt *kit.Kit, nodes []PlanNode, results map[string]PlanTaskResult, state map[string]StateRecord) ([]PlanRecord, error)` MUST 为每个 `PlanNode` 合成一条 `DeposedKey == ""` 的 `PlanRecord`（`Action` 使用 `enumor.ApplyAction`），并在返回错误前记录脱敏日志，严格遵循以下优先级（命中即停止）：
1. `Block == nil && Kind == resource` → `Delete`
2. `Block == nil && Kind == data` → `Forget`
3. `Kind == import && Prior != nil` → `NoOp`
4. `Kind == import && Prior == nil` → `Import`
5. `Kind == data && Block != nil` → `Read`
6. `Kind == resource && Block != nil && Prior == nil` 且 `DependOn` 包含同目标地址的 `Kind == import` 节点 → `NoOp`
7. `Block != nil && Prior == nil` → `Create`
8. `len(ReplacePaths) > 0 || len(TriggeredBy) > 0` 且 `EffectiveCBD == true` → `CreateThenDelete`（保留 `ReplacePaths`、`TriggeredBy`）
9. `len(ReplacePaths) > 0 || len(TriggeredBy) > 0` 且 `EffectiveCBD == false` → `DeleteThenCreate`（保留 `ReplacePaths`、`TriggeredBy`）
10. `HasDiff != nil` → `*HasDiff == true` 为 `Update`，`false` 为 `NoOp`
11. `HasDiff == nil` → `len(UnknownPaths) > 0` 或 `PlannedState` 与 `Prior.State` 深度不相等为 `Update`，否则为 `NoOp`

#### Scenario: 替换、导入判重与新建动作合成
- **WHEN** 输入包含：`web`（`TriggeredBy=["sg"]`, `EffectiveCBD=true`）、`db`（`ReplacePaths=["engine_version"]`, `EffectiveCBD=false`）、`imp_done`（`Kind=import`, `Prior!=nil`）、`imp_todo`（`Kind=import`, `Prior==nil`）以及孤儿 `old_cvm`（`resource`）、`old_zone`（`data`）
- **THEN** 依次合成 `CreateThenDelete`、`DeleteThenCreate`、`NoOp`、`Import`、`Delete`、`Forget`，且 `web` 保留 `TriggeredBy`、`db` 保留 `ReplacePaths`

#### Scenario: 首次导入时与同名 import 共存的 resource 合成 NoOp，二次运行正常更新
- **WHEN** `import.tencentcloud_vpc.legacy` 与依赖它的 `tencentcloud_vpc.legacy` 同时存在：首次运行 `state` 中无该地址（两者 `Prior == nil`），二次运行 `state` 中已有该地址（两者 `Prior != nil` 且 `PlannedState` 有变更）
- **THEN** 首次运行 `import.tencentcloud_vpc.legacy` 合成 `Import`、`tencentcloud_vpc.legacy` 合成 `NoOp`（且依赖该 `import` 的其他新资源如 `tencentcloud_subnet.app` 仍合成 `Create`）；二次运行 `import.tencentcloud_vpc.legacy` 合成 `NoOp`、`tencentcloud_vpc.legacy` 合成 `Update`

### Requirement: HasDiff 可选指针三态与缺省回退
`PlanTaskResult.HasDiff` MUST 定义为 `*bool`，JSON tag 为 `has_diff` 且 MUST NOT 使用 `omitempty`。JSON 缺失 `has_diff` 或为 `null` 时反序列化结果 MUST 为 `nil`。当 `HasDiff != nil` 时合成逻辑 MUST 优先遵循 `*HasDiff`（即使 `PlannedState` 与 `Prior.State` 相等，只要 `*HasDiff == true` 仍合成 `Update`）。当 `HasDiff == nil` 时，MUST 将 `Prior.State` 按 JSON 对象解码后与 `PlannedState` 深度比对，并结合 `UnknownPaths` 决定 `Update` 或 `NoOp`；若 `Prior.State` 解码失败，MUST 返回错误且错误消息 MUST NOT 包含原始状态字节。

#### Scenario: HasDiff 显式为 true 覆盖外部漂移
- **WHEN** 存量资源 `sg_drift` 的 `PlannedState` 与 `Prior.State` 相等但 `*HasDiff == true`
- **THEN** 合成动作为 `Update`

#### Scenario: HasDiff 为 nil 时按状态深度对比与 UnknownPaths 回退
- **WHEN** `eip` 的 `HasDiff == nil`、`UnknownPaths` 为空且 `PlannedState` 与 `Prior.State` 相等；`subnet` 的 `HasDiff == nil` 且 `PlannedState` 与 `Prior.State` 不等；`cvm` 的 `HasDiff == nil`、状态相等但 `UnknownPaths` 非空
- **THEN** `eip` 合成 `NoOp`，`subnet` 与 `cvm` 合成 `Update`

### Requirement: 非孤儿 PlanTaskResult 完整性校验
`results` MUST 以 `PlanNode.ID` 为键，该值即 `async_flow_task.action_id`。对于每个 `Block != nil` 的 `PlanNode`，`SynthesizePlan` MUST 校验 `results[node.ID]` 存在且 `Status == "Succeeded"`。缺失结果或 `Status != "Succeeded"` 时 MUST 返回同时包含该 `node.ID` 与 `BlockID` 的错误。孤儿节点（`Block == nil`）MUST NOT 要求出现在 `results` 中。`PlanTaskResult` MUST 视为对 flow task 状态与 Action 输出加工后的结构，MUST NOT 直接使用 `async_flow_task` 的原始 state。

#### Scenario: 缺少非孤儿节点结果时合成失败
- **WHEN** 非孤儿节点 `web` 在 `results` 中缺失或其 `Status` 为 `"Failed"`
- **THEN** `SynthesizePlan` 返回包含 `web` 的错误

### Requirement: 历史残留 Deposed 追加 Delete 记录
在所有 `PlanNode` 合成完成后，`SynthesizePlan` MUST 扫描 `state` 中所有条目的 `Deposed` 字典，按 `(block_id, deposed_key)` 字典序为每条残留对象追加一条 `Action == enumor.ApplyActionDelete` 且携带原 `DeposedKey` 的 `PlanRecord`。

#### Scenario: 历史 Deposed 生成带原键的 Delete 记录
- **WHEN** `state["deposed_only"]` 的 `Current == nil` 且包含 `Deposed["d_00000100"]`
- **THEN** 返回的 `[]PlanRecord` 包含一条 `BlockID == "deposed_only"`、`DeposedKey == "d_00000100"`、`Action == Delete` 的记录

### Requirement: prevent_destroy 阻断销毁与替换
对于 `Block != nil && Block.Lifecycle != nil && Block.Lifecycle.PreventDestroy == true` 的节点，若合成动作为 `Delete`、`CreateThenDelete` 或 `DeleteThenCreate`，`SynthesizePlan` MUST 返回可被 `errors.Is` 识别为 `ErrPreventDestroy` 的错误，且错误消息包含该 `BlockID` 与合成动作名，MUST NOT 包含敏感配置值。

#### Scenario: prevent_destroy 阻断替换动作
- **WHEN** `db` 配置 `PreventDestroy == true` 且合成动作为 `DeleteThenCreate` 或 `CreateThenDelete`
- **THEN** `SynthesizePlan` 返回错误满足 `errors.Is(err, ErrPreventDestroy)`，文案包含 `db` 的 `BlockID` 与动作名

### Requirement: Plan 合成结果落盘与 iac_run 阶段推进
`PlanDispatcher.CompletePlan` MUST 调用 `SynthesizePlan` 并根据结果更新 `iac_run`：
- 合成成功时，MUST 将 `[]PlanRecord` JSON 序列化后调用 `IacRun.Update` 写入 `plan_results`，并按 `run.Mode` 更新 `phase`：`RunModePlanOnly` 推进至 `RunPhaseSucceeded`，`RunModePlanAndApply` 推进至 `RunPhaseApplyBuilding`；
- 合成失败时（包括 `ErrPreventDestroy`），MUST 调用 `IacRun.Update` 将 `phase` 置为 `RunPhaseFailed` 并写入 `reason`，然后向调用方返回原始合成错误。

#### Scenario: plan_only 模式合成成功后落盘并结束
- **WHEN** `run.Mode == enumor.RunModePlanOnly` 且 `SynthesizePlan` 返回合法 `[]PlanRecord`
- **THEN** `IacRun.Update` 写入序列化后的 `plan_results` 并将 `phase` 更新为 `enumor.RunPhaseSucceeded`

#### Scenario: plan_and_apply 模式合成成功后推进至 apply_building
- **WHEN** `run.Mode == enumor.RunModePlanAndApply` 且 `SynthesizePlan` 返回合法 `[]PlanRecord`
- **THEN** `IacRun.Update` 写入序列化后的 `plan_results` 并将 `phase` 更新为 `enumor.RunPhaseApplyBuilding`

#### Scenario: 命中 prevent_destroy 时标记 run 失败
- **WHEN** `SynthesizePlan` 返回 `ErrPreventDestroy`
- **THEN** `IacRun.Update` 将 `phase` 更新为 `enumor.RunPhaseFailed` 并写入 `reason`，同时 `CompletePlan` 返回的错误仍满足 `errors.Is(err, ErrPreventDestroy)`
