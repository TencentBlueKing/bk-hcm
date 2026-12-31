# iac-plan-node-schedule Specification

## Purpose
定义 `task-server` 中 `ActionIaCPlanNode`（`iac_plan_node`）的调度与试算规范，涵盖放弃 `ShareData` 的 `async_flow_task` 分批上游产物读取、逐字段 `EvalBlock` 试算、孤儿/`data`/`import`/`resource` 全节点北向分发、`PlanTaskResult` 组装与渐进兼容占位，以及 Plan 阶段严格只读不写 `iac_state` 约束。

## Requirements
### Requirement: Plan Upstream Artifact Loading without ShareData and Per-Field Trial Evaluation
`ActionIaCPlanNode` SHALL 放弃 `ShareData`（全程 `ShareData` 读写调用次数为 `0`），按 `(kt, flow_id, param.DependOn)` 从 `async_flow_task` 加载上游产物并联动 `pkg/iacparser.EvalBlock` 逐字段试算：
- 当 `len(param.DependOn) == 0`，或同时满足 `len(param.Block.PendingExprs) == 0` 且未配置存量 `resource` 的 `replace_triggered_by` 时，MUST 跳过 `async_flow_task` 查询直接返回空上游映射；
- `loadUpstreamPlans` MUST 对 `dependOnActionIDs` 去空去重后按 `core.DefaultMaxPageLimit` 分批（`slice.Split`），携带 `kt` 调用 `actcli.GetDaoSet().AsyncFlowTask().List`（条件 `flow_id = ? AND action_id IN (chunk)`，由 DAO 层经 `kt.TenantID` 自动注入多租户隔离）；反序列化每行 `Result`（`PlanTaskResult`）与 `Params`（`PlanNodeTaskParam.Prior`），优先以 `Result.BlockID`（为空时退回 `Param.BlockID`）为键构建 `map[string]*UpstreamPlanInfo`；
- `trialEvalPlanPendingExprs` MUST 深拷贝 `param.Block.Config`（`maps.DeepCopyMap`），提取 `upstreamMap` 中非空 `PlannedState` 构造 `DependencyStates`，按 `PendingExprs` 字段路径字典序逐条调用 `iacparser.NewParser().EvalBlock`：
  - 求值成功时更新当前配置供后续字段与北向调用使用；
  - 在南北向协议与 `pkg/iacparser` 尚未支持 `unknown` 特殊值的过渡阶段，当上游新建资源未生成属性表现为 `null` 导致单字段求值报错时，记录 `logs.Warnf` 并跳过该字段保留原占位，不中断节点执行（代码中留有 `TODO`：待协议与 `iacparser` 支持 `unknown` 后收紧为直接返回错误）。

#### Scenario: Load upstream PlanTaskResult without ShareData and trial-evaluate PendingExprs
- **WHEN** 上游 `data.bkcmdb_biz.target` 产出 `PlannedState = {"bk_biz_id": 213}`、上游新建资源 `tencentcloud_subnet.app` 产出 `PlannedState = {"id": null}`，下游 Plan 节点 `PendingExprs` 同时包含 `bk_biz_id`（引用数据源）与 `subnet_name`（`"web-${tencentcloud_subnet.app.id}"`）
- **THEN** 全程不读写 `ShareData`；`bk_biz_id` 被求值回填为 `213`，`subnet_name` 因 `null` 拼接求值报错被记录告警并跳过保留原 `nil` 占位，节点继续进入北向调用

### Requirement: ActionIaCPlanNode Registration, Node-Type Northbound Routing, and Read-Only State Guarantee
`ActionIaCPlanNode`（`action_name = "iac_plan_node"`）SHALL 作为零字段结构体注册于 `cmd/task-server/logics/action/init.go`，实现 `action.Action` 与 `action.ParameterAction`，并严格执行以下路由与只读约束：
- 执行前 MUST 校验参数类型非空、`kt.TenantID` 非空及 `param.Validate()`；若 `param.Validate()` 失败且 `param.TaskDetailID` 非空，尝试调用 `failPlanNode` 更新 `task_detail = failed` 后返回错误（北向调用次数为 `0`）；
- 校验通过后调用 `actionflow.BatchUpdateTaskDetailState` 将 `task_detail` 置为 `running`；
- 按节点类型精确分发 `actcli.GetHCService().IaCPlugin` 北向接口：
  - 孤儿节点（`param.Block == nil`）：不查上游、不调北向接口，直接产出 `PlanTaskResult{BlockID: param.BlockID, Status: enumor.PlanTaskStatusSucceeded}`（`PlannedState == nil`、`HasDiff == nil`），更新 `task_detail = success` 并返回；
  - `kind == "data"`：完成逐字段试算后调用 `ReadData`；
  - `kind == "import"`：经 `extractImportID` 校验 `evalConfig["import_id"]` 为非空字符串后调用 `Import`；
  - `kind == "resource"`：完成逐字段试算后，先执行 `evalReplaceTriggeredBy`（仅存量资源生效），未命中时再执行 `applyIgnoreChanges`；调用 `Plan`（新建或命中 `replace_triggered_by` 时 `PriorState`/`PriorPrivate`/`PriorIdentity`/`Recompute` 全为 `nil`，否则透传存量状态与 `Recompute`）；
- 若北向调用返回错误，或响应 `diagnostics` 包含 `EffectiveSeverity() == tfjson.DiagnosticSeverityError` 项（此时返回 `PlanTaskResult{BlockID, Status: enumor.PlanTaskStatusFailed, Diagnostics}`），MUST 调用 `failPlanNode`（汇总诊断并脱敏 `Prior.Private`）将 `task_detail` 置为 `failed` 并返回错误；
- 任何 Plan 节点全程 MUST 严格只读，不持有也不调用 `iacstate.StateManager` 写入 `iac_state`。

#### Scenario: Route orphan, data, import, and resource Plan nodes and fail on invalid import_id or error diagnostics
- **WHEN** 分别执行 ① `block == nil` 孤儿节点、② `kind == "data"`、③ `kind == "import"`（合法 `import_id = "vpc-001"` 及缺失/空串/非字符串 `import_id` 反例）、④ `kind == "resource"`（含北向返回 `error` 级诊断场景）
- **THEN** ① 零北向调用并返回 `Status == PlanTaskStatusSucceeded`、`HasDiff == nil`；② 调用 `ReadData`；③ 合法时调用 `Import`，非法 `import_id` 零北向调用报错；④ 正常调用 `Plan`，含 `error` 诊断时返回 `Status == PlanTaskStatusFailed`、脱敏更新 `task_detail = failed`，且全程零写 `iac_state`

### Requirement: PlanTaskResult Assembly and Progressive Compatibility Placeholders
`ActionIaCPlanNode` SHALL 组装符合契约的 `PlanTaskResult` 并与后续北向协议增强保持平滑兼容：
- 非孤儿 `resource` 节点成功时，`buildResourcePlanTaskResult` 输出 `BlockID`、`Status: enumor.PlanTaskStatusSucceeded`、`PlannedState: resp.State`、`HasDiff`、`ReplacePaths: resp.ReplacePaths`、`TriggeredBy` 与 `Diagnostics: resp.Diagnostics`；
- 在 `proto.PlanResult` 尚未提供 `has_diff` 与 `unknown_paths` 之前：
  - `HasDiff`（`*bool`）暂由 `resolveResourceHasDiff` 兜底计算：`param.Prior == nil`、`len(resp.ReplacePaths) > 0` 或 `len(triggeredBy) > 0` 时返回 `cvt.ValToPtr(true)`，否则通过 `deepEqualJSON(param.Prior.State, resp.State)`（数字与嵌套结构规范化 JSON 比对）返回 `cvt.ValToPtr(!equal)`；代码中保留明确 `TODO` 待北向返回 `has_diff` 后直接透传替换；
  - `UnknownPaths` 保留 `PlanTaskResult` 协议字段并标注 `TODO` 待北向补充后直接透传，不在 `task-server` 侧本地猜测推断；
- 孤儿、`data` 与 `import` 节点 `HasDiff` 保持 `nil`；
- 成功完成时将 `PlanTaskResult` 写入 `async_flow_task.result` 并调用 `actionflow.BatchUpdateTaskDetailResultState` 将 `task_detail` 置为 `success`。

#### Scenario: Compute temporary HasDiff fallback for resource PlanTaskResult across create, unchanged, changed, and replace cases
- **WHEN** 对存量 `resource` 分别以 ① `PlannedState` 与 `Prior.State` 语义相等（如 `int64(80)` vs `float64(80)`）、② 字段值变化、③ 含 `ReplacePaths` 或 `TriggeredBy` 构造 `PlanTaskResult`
- **THEN** ① `*HasDiff == false`；② `*HasDiff == true`；③ `*HasDiff == true` 且透传 `ReplacePaths` 与 `TriggeredBy`

