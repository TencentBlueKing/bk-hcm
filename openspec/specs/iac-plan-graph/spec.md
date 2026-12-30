# iac-plan-graph Specification

## Purpose

Plan 节点映射、孤儿识别、依赖与无环校验、CBD 向上游 resource 传播。

## Requirements

### Requirement: Plan 节点映射与序号分配
`BuildPlanGraph(kt *kit.Kit, blocks []*iacparser.Block, state map[string]StateRecord) ([]PlanNode, error)` MUST 为每个配置块创建一个 `PlanNode`，按入参 `blocks` 的顺序分配从 `"1"` 开始的单调递增十进制序号 `ID`，并在保留原有配置节点之后按 `block_id` 字典序为孤儿实例继续分配序号。`PlanNode.Kind` MUST 复用 `enumor.BlockKind`，`PlanNode.Block` MUST 引用对应 `*iacparser.Block`（孤儿节点为 `nil`），函数 MUST NOT 修改入参 `blocks` 或 `state`，并在返回错误前记录脱敏错误日志。

#### Scenario: 配置节点与孤儿节点确定性编号
- **WHEN** `blocks` 包含 `sg` 与 `web`，`state` 额外包含两个存量孤儿 `old_b` 与 `old_a`
- **THEN** 返回 4 个 `PlanNode`，序号依次为 `"1"`（`sg`）、`"2"`（`web`）、`"3"`（`old_a`）、`"4"`（`old_b`），且孤儿节点的 `Block` 为 `nil`、`DependOn` 为空

### Requirement: import 目标地址 Prior 映射与重复地址拦截
`BuildPlanGraph` MUST 按状态地址从 `state` 读取 `Current` 填入 `PlanNode.Prior`：非 `import` 节点的状态地址为 `block.BlockID`；`Kind == enumor.BlockKindImport` 的节点 MUST 成对跳过模块前缀 `module.<name>`（忽略方括号下标及引号内的点号）并仅去掉紧跟模块前缀之后、类型名之前的节点级 `import.` 段，映射到 `to` 对应目标地址（例如 `module.net.import.tencentcloud_vpc.v` 映射为 `module.net.tencentcloud_vpc.v`，`module.import.import.tencentcloud_vpc.v` 映射为 `module.import.tencentcloud_vpc.v`，`module.net["a.import.b"].import.tencentcloud_vpc.v` 映射为 `module.net["a.import.b"].tencentcloud_vpc.v`）。目标地址不存在 `Current` 时 `Prior` MUST 为 `nil`。同一个目标状态地址允许存在 1 个 `import` 节点与 1 个同名 `resource` 节点共存并共享目标地址的 `Prior`；除此之外，若多个配置块映射到同一状态地址（如重复的 `resource`、重复的 `import` 或 `import` 与 `data` 碰撞），`BuildPlanGraph` MUST 返回包含该状态地址的错误。

#### Scenario: import 节点读取目标资源地址的 Prior
- **WHEN** `blocks` 包含 `Kind == import`、`BlockID == "module.net.import.tencentcloud_vpc.v"`，且 `state["module.net.tencentcloud_vpc.v"].Current` 非空
- **THEN** 该 `PlanNode.BlockID` 保持 `"module.net.import.tencentcloud_vpc.v"`，其 `Prior` 指向 `state["module.net.tencentcloud_vpc.v"].Current`，且不为 `"module.net.tencentcloud_vpc.v"` 额外生成孤儿节点

#### Scenario: 子模块名或下标键含 import 时精准剥离节点级 import 段
- **WHEN** `blocks` 包含 `Kind == enumor.BlockKindImport` 的 `module.import.import.tencentcloud_vpc.v` 与 `module.net["a.import.b"].import.tencentcloud_vpc.v2`，且 `state` 分别存在 `module.import.tencentcloud_vpc.v` 与 `module.net["a.import.b"].tencentcloud_vpc.v2`
- **THEN** 两个节点的 `Prior` 分别精确指向对应的 `Current`，不误删模块名或下标键中的 `import`

#### Scenario: import 与同名 resource 共存并共享 Prior
- **WHEN** `blocks` 同时包含 `module.net.import.tencentcloud_vpc.v`（`Kind == import`）与依赖它的 `module.net.tencentcloud_vpc.v`（`Kind == resource`），且 `state["module.net.tencentcloud_vpc.v"].Current` 非空
- **THEN** `BuildPlanGraph` 成功返回两个节点，两者 `Prior` 均指向 `state["module.net.tencentcloud_vpc.v"].Current`，且不为目标地址生成孤儿节点

#### Scenario: 非法重复状态地址被拒绝
- **WHEN** 两个配置块非法映射到相同的状态地址（如两个同名 `resource`，或 `import` 与 `data` 映射到同一地址）
- **THEN** `BuildPlanGraph` 返回错误，且错误信息包含该状态地址

### Requirement: 孤儿实例识别边界
`BuildPlanGraph` MUST 遍历 `state`：仅对 `Current != nil` 且状态地址未被本次 `blocks` 命中的记录生成孤儿 `PlanNode`（`Kind` 与 `Prior` 取自该 `StateRecord`）。`Current == nil` 但含历史 `Deposed` 的记录 MUST NOT 生成 `PlanNode`。`Kind == import` MUST NOT 产生孤儿节点。当 `blocks` 为空且 `state` 含多个存量实例时，所有含 `Current` 的实例 MUST 全部生成 `DependOn` 为空的孤儿节点。

#### Scenario: 仅含 Deposed 的记录不生成 PlanNode
- **WHEN** `state` 存在孤儿 `resource` `old_cvm`、孤儿 `data` `old_zone` 以及 `Current == nil` 且含 `Deposed["d_00000100"]` 的 `deposed_only`
- **THEN** 仅对 `old_cvm` 与 `old_zone` 生成孤儿 `PlanNode`，`deposed_only` 不出现在返回列表中

### Requirement: 依赖存在性与无环校验
对每个配置节点 `V` 及其 `Block.DependsOn` 中的每个上游 `U`，`BuildPlanGraph` MUST 校验 `U` 存在于本次配置节点集合中，并将 `U.ID` 写入 `V.DependOn`。若 `U` 不存在，MUST 返回可被 `errors.Is` 识别为 `ErrMissingDependency` 的错误，且错误消息包含缺失的 `block_id`。建边完成后 MUST 使用 Kahn 算法检测环路；若存在有向环，MUST 返回可被 `errors.Is` 识别为 `ErrGraphCycle` 的错误，且错误消息包含环路涉及的 `block_id`。两个错误的文案 MUST NOT 包含 `Config`、`Prior.State` 或 `Private` 原始内容。

#### Scenario: 缺失依赖返回 ErrMissingDependency
- **WHEN** `web.DependsOn` 包含不在 `blocks` 中的 `vpc_missing`（即使 `state` 中存在同名孤儿节点 `vpc_missing`）
- **THEN** `BuildPlanGraph` 返回错误满足 `errors.Is(err, ErrMissingDependency)` 且文案包含 `vpc_missing`

#### Scenario: 循环依赖返回 ErrGraphCycle
- **WHEN** `A.DependsOn` 包含 `B` 且 `B.DependsOn` 包含 `A`
- **THEN** `BuildPlanGraph` 返回错误满足 `errors.Is(err, ErrGraphCycle)` 且文案包含 `A` 与 `B`

### Requirement: CBD 沿 resource 链向上游传播
在无环校验通过后，`BuildPlanGraph` MUST 对所有 `Kind == resource` 且 `Block.Lifecycle != nil && Block.Lifecycle.CreateBeforeDestroy == true` 的节点设置 `EffectiveCBD = true`，并沿 `DependsOn` 反向传播至所有可达的上游 `resource` 节点（将其 `EffectiveCBD` 置为 `true`）。遇到 `Kind == data` 或 `Kind == import` 节点时，MUST NOT 将其 `EffectiveCBD` 置为 `true`，且 MUST 停止向该分支更上游继续传播。传播过程 MUST NOT 新增或翻转任何 Plan 边。

#### Scenario: CBD 沿 resource 链传播且保持边方向
- **WHEN** `sg`（`resource`，`cbd=false`）被 `web`（`resource`，`cbd=true`）依赖
- **THEN** `sg.EffectiveCBD` 与 `web.EffectiveCBD` 均为 `true`，且 `web.DependOn` 仍包含 `sg.ID`、`sg.DependOn` 不包含 `web.ID`

#### Scenario: data 或 import 阻断 CBD 传播
- **WHEN** `vpc`（`resource`，`cbd=false`）被 `zone`（`data`）依赖，且 `zone` 被 `web`（`resource`，`cbd=true`）依赖
- **THEN** `web.EffectiveCBD` 为 `true`，`zone.EffectiveCBD` 与 `vpc.EffectiveCBD` 均为 `false`

### Requirement: 千节点 Plan 建图与传播性能
在 1,000 个节点、3,000 条边的稀疏无环图规模下，`BuildPlanGraph` 单次建图、Kahn 环检测与 CBD 传播耗时 MUST 小于 15ms。

#### Scenario: 基准测试验证千节点耗时
- **WHEN** 使用 1,000 个节点、3,000 条边的无环输入运行 `BenchmarkBuildPlanGraph`
- **THEN** 单次平均与 P99 耗时均小于 15ms
