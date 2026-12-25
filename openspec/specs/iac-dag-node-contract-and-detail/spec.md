# iac-dag-node-contract-and-detail Specification

## Purpose
定义 IaC DAG 节点调度的公共枚举与常量、跨服务共享契约 DTO（`pkg/api/task-server/iac.go`）及最小防呆校验、`pkg/iacparser` 导出地址解析与 `pkg/tools/maps` 递归深拷贝工具，以及基于 `actionflow` 和 `diagnostics.go` 的任务中心明细联动与敏感信息脱敏规范。

## Requirements
### Requirement: IaC Action, Flow, Apply Operation, Plan Status Enumerations and Constants
系统 SHALL 在 `pkg/criteria/enumor` 与 `pkg/criteria/constant` 中注册 IaC DAG 调度所需的公共枚举与默认常量：
- `pkg/criteria/enumor/async_task_name.go` MUST 注册 `ActionIaCPlanNode ActionName = "iac_plan_node"` 与 `ActionIaCApplyNode ActionName = "iac_apply_node"`，并纳入 `ActionName.Validate()` 合法校验分支；
- `pkg/criteria/enumor/async_flow_name.go` MUST 注册 `FlowIaCPlan FlowName = "iac_plan"` 与 `FlowIaCApply FlowName = "iac_apply"`，并纳入 `defaultFlowNameMap` 合法校验集合；
- `pkg/criteria/enumor/iac.go` MUST 定义 `ApplyOpType`（`ApplyOpApply = "apply"`、`ApplyOpDestroy = "destroy"`、`ApplyOpForget = "forget"`）与 `PlanTaskStatus`（`PlanTaskStatusSucceeded = "Succeeded"`、`PlanTaskStatusFailed = "Failed"`）枚举及各自 `Validate()` 方法；
- `pkg/criteria/constant/iac.go` MUST 定义 `IaCIgnoreChangesAll = "all"` 以及异步调度默认常量：`DefaultIaCAsyncInitialPollIntervalSec = 10`、`DefaultIaCAsyncCancelGracePeriodSec = 30` 与 `DefaultIaCAsyncCancelGracePollIntervalSec = 1`。

#### Scenario: Validate registered IaC action, flow, apply operation, and plan status enums
- **WHEN** 分别调用 `enumor.ActionIaCPlanNode.Validate()`、`enumor.ActionIaCApplyNode.Validate()`、`enumor.FlowIaCPlan.Validate()`、`enumor.FlowIaCApply.Validate()`、`enumor.ApplyOpApply/ApplyOpDestroy/ApplyOpForget.Validate()` 以及 `enumor.PlanTaskStatusSucceeded/PlanTaskStatusFailed.Validate()`
- **THEN** 合法枚举全部返回 `nil`，非法取值（如 `enumor.ApplyOpType("invalid")`、`enumor.PlanTaskStatus("invalid")`）返回明确校验错误

### Requirement: Shared IaC Node DTO Contracts and Minimal Defensive Validation
`pkg/api/task-server/iac.go` SHALL 定义跨服务共享的 `PlanNodeTaskParam`、`PlanTaskResult`、`ApplyNodeTaskParam` 与 `ApplyTaskResult` 结构（历史状态字段直接复用 `*iacstate.StateObject`），并满足以下序列化与最小防呆校验规则（不重复校验 `hc-service` 北向已有规则）：
- `PlanTaskResult.Status` MUST 使用 `enumor.PlanTaskStatus` 类型；`PlanTaskResult.HasDiff` MUST 为 `*bool`（`json:"has_diff,omitempty"`）：孤儿/`data`/`import` 节点为 `nil` 时序列化省略，非孤儿 `resource` 节点为非空指针时显式输出 `true` 或 `false`；
- `ApplyNodeTaskParam` MUST 使用 `RepositoryID string`（`json:"repository_id"`）作为仓库级状态隔离键；
- `ApplyTaskResult` MUST 仅包含 `ApplyID string`（`json:"apply_id,omitempty"`），终态清空（零值结构体）时序列化为 `{}`；
- `PlanNodeTaskParam.Validate()` MUST 校验：接收体非 `nil`、`block_id` 非空、`kind.Validate()` 合法、`task_detail_id` 非空；允许 `block == nil`（孤儿节点）；
- `ApplyNodeTaskParam.Validate()` MUST 校验：接收体非 `nil`、`block_id` 非空、`kind.Validate()` 合法、`op.Validate()` 合法、`repository_id` 非空、`task_detail_id` 非空；`op == "apply"` 时 `block` 必填，且当 `deposed_key != ""` 时 `prior` 必须为 `nil`（CBD 先建后删防呆）；`op == "destroy"` 时 `prior` 必填；`op == "forget"` 允许 `block`/`prior` 为空；
- 所有非法入参 MUST 返回错误码 `errf.InvalidParameter` 及明确字段级原因。

#### Scenario: Accept valid Plan and Apply parameters and reject invalid combinations
- **WHEN** 对合法入参（存量/孤儿/`data`/`import` Plan 参数，以及 `apply` 新建/CBD、`destroy`、`forget` Apply 参数）和各类非法入参（`nil` 参数、缺失 `block_id`/`task_detail_id`/`repository_id`、非法 `kind`/`op`、`apply` 缺失 `block`、CBD `apply` 且 `prior != nil`、`destroy` 缺失 `prior`）执行 `Validate()`
- **THEN** 全部合法入参返回 `nil`，全部非法入参 100% 返回 `errf.InvalidParameter` 且错误信息指明具体非法字段

#### Scenario: Serialize PlanTaskResult and ApplyTaskResult JSON contracts
- **WHEN** 分别序列化 `PlanTaskResult`（`HasDiff == nil` 与 `HasDiff == cvt.ValToPtr(false)`）和 `ApplyTaskResult`（含 `ApplyID` 的挂起态与零值终态）并反序列化还原
- **THEN** `HasDiff == nil` 时输出 JSON 不含 `"has_diff"` 键，`cvt.ValToPtr(false)` 时显式输出 `"has_diff":false`；`ApplyTaskResult{}` 序列化为 `{}`，挂起态 `ApplyID` 可准确反序列化还原

### Requirement: Shared Address Parsing and Recursive Deep Copy Utilities
系统 SHALL 导出并复用公共地址解析与深拷贝工具，避免在 IaC 节点调度层重复实现：
- `pkg/iacparser/address.go` MUST 导出 `ParsedAddress{BlockID, Kind, AttrSteps}`、`ParseAddress(addr string) (*ParsedAddress, error)` 与 `StripImportSegment(blockID string) (string, bool)`，复用内部 `parseAddressString` 与 `consumePairwiseAddress` 实现跨模块、结构化属性步骤（`[]FieldPathStep`，区分属性名、`[0]` 切片下标与 `["key"]` Map 键）与 `import.` 段剥离；
- `pkg/iacparser/eval_block.go` MUST 导出 `FieldPathStepKind`、`FieldPathStep` 与 `ParseFieldPath(path string) ([]FieldPathStep, error)` 供 `task-server` 复用；
- `pkg/iacparser/block_decomposer.go` MUST 统一引用 `constant.IaCIgnoreChangesAll`；
- `pkg/tools/maps/maps.go` MUST 提供 `DeepCopyMap(src map[string]any) map[string]any` 与 `DeepCopyAny(val any) any`，递归深拷贝嵌套 `map[string]any`、`map[string]string`、`[]any`、`[]map[string]any`、`[]string` 并保留 `nil` 与空容器（`[]any{}`/`map[string]any{}`）语义差异，供 `pkg/iacparser/cty_conv.go` 及 `cmd/task-server/logics/action/iac` 复用。

#### Scenario: Deep copy nested maps and slices while preserving nil vs empty semantics
- **WHEN** 调用 `maps.DeepCopyMap` 复制包含嵌套 map、多类 slice、`nil` 容器与非空零长度容器的源 map，并修改副本各层级字段
- **THEN** 源 map 所有层级值均不被修改，且副本中的 `nil` 仍为 `nil`、空 `[]any{}` 与空 `map[string]any{}` 仍保持非 `nil` 空容器

### Requirement: TaskDetail Status Synchronization, Diagnostics Formatting, and Sensitive Redaction
`cmd/task-server/logics/action/iac` SHALL 复用 `cmd/task-server/logics/flow` 既有任务明细更新工具，并在 `diagnostics.go` 中实现诊断信息提炼与敏感信息脱敏：
- Plan 与 Apply 节点 MUST 复用 `actionflow.BatchUpdateTaskDetailState`（更新 `running`）与 `actionflow.BatchUpdateTaskDetailResultState`（更新 `success`/`failed`/`cancel`，内置重试与 `reason` 按 Unicode `rune ≤ 1000` 截断）；
- `diagnostics.go` MUST 提供 `sanitizeSensitive(text string, secrets ...string) string`，将非空敏感串（含 `Prior.Private`）统一替换为 `"[REDACTED]"`；
- `formatDiagnosticsReason(cause error, diags []coreplugin.Diagnostic, secrets ...string) string` MUST 优先筛选 `EffectiveSeverity() == tfjson.DiagnosticSeverityError` 的插件诊断（无 `error` 级诊断时回退使用其余诊断），将路径格式化为 `[attr.[0].["key"]]` 形式并与主因拼接，最终统一执行脱敏；
- 日志输出与 `task_detail.reason` 中 MUST NOT 包含 `Prior.Private` 原文。

#### Scenario: Prioritize error diagnostics, format attribute paths, and redact Prior.Private
- **WHEN** 传入主因错误、同时包含 `warning` 与 `error` 级诊断（带路径 `tags[0]` 且 `Detail` 中含 `Prior.Private` 敏感串）调用 `formatDiagnosticsReason`
- **THEN** 输出仅包含 `error` 级诊断（不含 `warning` 内容）、包含格式化路径 `[tags.[0]]`，且原敏感串被完全替换为 `"[REDACTED]"` 不泄露原文

