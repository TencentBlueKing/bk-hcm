# iac-special-lifecycle-processing Specification

## Purpose
定义 IaC Plan 与 Apply 节点中特殊 `lifecycle` 处理规范，涵盖存量资源 `ignore_changes` 原值还原（`applyIgnoreChanges`）、Plan 阶段 `replace_triggered_by` 前置替换判定（`evalReplaceTriggeredBy`）、新建资源豁免以及双配置共存时的优先级规则。

## Requirements
### Requirement: IgnoreChanges Prior Value Restoration for Existing Resources
`applyIgnoreChanges(prior *iacstate.StateObject, lifecycle *iacparser.Lifecycle, evalConfig map[string]any) (map[string]any, error)` SHALL 为 Plan 与 Apply 阶段的存量 `resource` 节点执行 `ignore_changes` 原值还原：
- 执行前 MUST 通过 `maps.DeepCopyMap` 对 `evalConfig` 深拷贝，严禁原地修改调用方入参 `evalConfig` 或 `prior.State`；
- 当 `prior == nil`（新建资源）或 `lifecycle == nil` 或 `len(lifecycle.IgnoreChanges) == 0` 时，直接返回 `evalConfig` 深拷贝不做修改（新建节点豁免）；
- 支持三类路径规则还原为 `prior.State` 中对应路径的深拷贝原值（`maps.DeepCopyAny`）：
  - `constant.IaCIgnoreChangesAll`（`"all"`）：直接返回 `maps.DeepCopyMap(prior.State)`；
  - 精确路径（如 `"description"`、`"tags.owner"`、`"disks[0].size"`、`tags["app.k8s.io/name"]`、`labels_map["app.k8s.io/instance"].tag_id`）：复用 `iacparser.ParseFieldPath` 按结构化路径步骤（区分 `Attr` / `Index([0])` / `MapKey(["key"])`）还原为 `prior.State` 对应原值（中间缺失的 map 层级自动补建）；
  - 前缀路径（如 `"tags"`）：将 `evalConfig` 中该路径整棵子树还原为 `prior.State` 对应子树；
- 零值保真：当 `prior.State` 中对应路径存在且其值为显式 `nil`、`""`、`false` 或 `0` 时，MUST 准确还原该零值，不得误判为路径不存在；
- 缺失键安全处理：当指定路径在 `prior.State` 中不存在时，MUST 安全删除 `evalConfig` 中对应的新增 map 键（遇到 slice 路径校验容器类型为切片且不改变切片长度，中间路径不存在直接跳过），严禁 panic；
- 路径含空段、未加引号首尾空白段、非法括号语法（如 `".tags"`、`"tags..owner"`、`tags["unclosed`）或容器类型不匹配（如对 map 使用 `[0]`、对 slice 使用 `["0"]` 或遇到标量）时，MUST 返回明确错误。

#### Scenario: Restore exact path, prefix path, "all", and zero values without mutating inputs
- **WHEN** 存量资源 `Prior.State` 含 `description: ""`、`count: 0`、`enabled: false`、`nullable: nil`、`tags: {"owner": "alice", "env": "prod"}` 与 `disks: [{"size": 50}]`，分别配置精确路径、前缀路径 `"tags"` 与 `"all"` 调用 `applyIgnoreChanges`
- **THEN** 返回的新配置准确还原全部指定字段及显式零值（含存在且为 `nil` 的键），且原始入参 `evalConfig` 与 `Prior.State` 未被原地修改

#### Scenario: Exempt new resources, safely remove missing keys, and reject malformed paths
- **WHEN** ① `prior == nil` 新建资源配置 `ignore_changes`；② 存量资源配置 `ignore_changes = ["tags.nonexistent", "missing_top.sub"]` 且 `Prior.State` 不含对应键；③ 配置非法路径（`"tags..owner"`、`".tags"`）或 `Prior.State` 中间段为标量
- **THEN** ① 原样返回新建配置深拷贝；② 安全删除 `evalConfig` 中新增的 `tags.nonexistent` 且无 panic；③ 返回明确错误

### Requirement: ReplaceTriggeredBy Pre-Plan Evaluation and Coexistence Precedence
`evalReplaceTriggeredBy(prior *iacstate.StateObject, lifecycle *iacparser.Lifecycle, upstreamMap map[string]*UpstreamPlanInfo) ([]string, error)` SHALL 为 Plan 阶段的存量 `resource` 节点执行 `replace_triggered_by` 前置替换判定：
- 当 `prior == nil`（新建资源）或 `lifecycle == nil` 或 `len(lifecycle.ReplaceTriggeredBy) == 0` 时，直接返回 `nil, nil`（新建节点豁免）；
- 对每条目标引用 MUST 复用 `iacparser.ParseAddress(rawRef)` 解析出上游资源 `BlockID` 与结构化属性步骤 `AttrSteps`（`[]iacparser.FieldPathStep`，区分属性名、`[0]` 整数下标与 `["key"]` 字符串键）；解析失败立即返回错误；
- 若 `parsed.BlockID` 未出现在 `upstreamMap` 中（或上游 `Result == nil`），MUST 立即返回明确的上游依赖缺失错误；
- **整实例目标 `A`（`len(AttrSteps) == 0`）** 满足以下任一条件即命中触发：① `A.Prior == nil`（新建）；② `len(A.Result.ReplacePaths) > 0` 或 `len(A.Result.TriggeredBy) > 0`（替换或级联替换）；③ `A.Result.HasDiff != nil && cvt.PtrToVal(A.Result.HasDiff)`；
- **属性目标 `A.attr`（`len(AttrSteps) > 0`）** 满足以下任一条件即命中触发：① `A.Prior == nil`、`len(A.Result.ReplacePaths) > 0` 或 `len(A.Result.TriggeredBy) > 0`；② `AttrSteps` 经 `matchesUnknownPath`（调用 `iacparser.ParseFieldPath` 按步骤比对）命中 `A.Result.UnknownPaths`（支持精确匹配、父前缀匹配与子前缀匹配，区分切片下标与 Map 键）；③ 按 `AttrSteps` 分别从 `A.Result.PlannedState` 与 `A.Prior.State` 提取值，存在性不同或经 `deepEqualJSON` 比对不相等；若双方均不存在、或均为 `null` 且未命中 `UnknownPaths`、或数字类型不同但语义相等（如 `int64(80)` vs `float64(80)`）则不误触发；
- 返回去重且保持原声明顺序的 `triggeredBy []string`；
- **共存优先级规则**：在 `planResourceNode` 中，当存量 `resource` 节点同时配置 `replace_triggered_by` 与 `ignore_changes` 且命中替换触发（`len(triggeredBy) > 0`）时，MUST 跳过 `applyIgnoreChanges`，调用 `buildResourcePlanReq` 按新建态构造北向 `/plan` 请求（`PriorState`/`PriorPrivate`/`PriorIdentity`/`Recompute` 全为 `nil`），并将命中列表写入 `PlanTaskResult.TriggeredBy`。

#### Scenario: Evaluate whole-instance, attribute, unknown, cascade, cross-module, and non-triggering cases
- **WHEN** 存量资源在 `evalReplaceTriggeredBy` 中分别引用属性变化、位于 `UnknownPaths` 的跨模块带 `[0]` 下标属性、`for_each` 字符串键整实例（`*HasDiff == true`）、上游级联 `TriggeredBy`、双 `null` 非 unknown 属性、数字类型标准化相等属性以及缺失上游地址
- **THEN** 触发场景均准确返回去重保序的命中引用列表；双 `null` 与数字标准化相等场景返回空切片不误触发；缺失上游引用返回明确错误

#### Scenario: Prioritize create-mode Plan when replace_triggered_by and ignore_changes coexist
- **WHEN** 存量 `resource` 节点同时配置 `ignore_changes` 与 `replace_triggered_by` 且命中替换触发
- **THEN** `planResourceNode` 跳过 `applyIgnoreChanges`，北向 `/plan` 请求中 `PriorState`/`PriorPrivate`/`PriorIdentity`/`Recompute` 全为 `nil`（保留新期望配置），且 `PlanTaskResult.TriggeredBy` 记录命中引用列表

