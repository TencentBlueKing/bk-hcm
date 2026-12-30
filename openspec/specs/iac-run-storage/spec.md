# iac-run-storage Specification

## Purpose

`iac_run` 编排运行记录的 MySQL 表结构、Table/DAO 多租户持久化、可空 JSON 检查点增量更新与 `data-service` CRUD 接口实现。

## Requirements

### Requirement: iac_run 表结构、主键生成与二级索引
系统 MUST 提供独立的 MySQL 建表迁移脚本创建 `iac_run` 表，并在 `id_generator` 表注册资源 `'iac_run'`（初始 `max_id = '0'`）。`iac_run` 表 MUST 包含以下列：`id`（主键，`varchar(64)`）、`bk_biz_id`（`bigint`）、`repository_id`（`varchar(64)`）、`spec_version`（`varchar(64)`）、`mode`（`varchar(32)`）、`phase`（`varchar(32)`）、`plan_task_management_id`（`varchar(64)`，默认 `''`）、`apply_task_management_id`（`varchar(64)`，默认 `''`）、`plan_flow_id`（`varchar(64)`，默认 `''`）、`apply_flow_id`（`varchar(64)`，默认 `''`）、`plan_graph`（`json`，默认 `NULL`）、`plan_results`（`json`，默认 `NULL`）、`apply_graph`（`json`，默认 `NULL`）、`reason`（`text`，默认 `NULL`），以及 `tenant_id`、`creator`、`reviser`、`created_at`、`updated_at`。表 MUST 建立 `idx_tenant_biz_phase (tenant_id, bk_biz_id, phase)`、`idx_tenant_repository_phase (tenant_id, repository_id, phase)`、`idx_plan_task_mgmt (plan_task_management_id)`、`idx_apply_task_mgmt (apply_task_management_id)` 四个二级索引，并在 `pkg/dal/table/table.go` 注册 `IacRunTable` 且启用 `EnableTenant: true`。

#### Scenario: 建表迁移脚本定义完整列与二级索引
- **WHEN** 检查 `iac_run` 的 SQL 迁移脚本与 `id_generator` 种子配置
- **THEN** 表包含 `repository_id`、`mode`、双任务单 ID、双 Flow ID 及三个默认 `NULL` 的 JSON 快照列，包含上述 4 个二级索引，且存在 `id_generator('iac_run', '0')` 插入语句

#### Scenario: Table 模型注册并开启多租户开关
- **WHEN** 调用 `table.IacRunTable.Validate()` 并读取 `table.TableMap[table.IacRunTable]`
- **THEN** 校验返回 `nil`，且 `EnableTenant` 为 `true`

### Requirement: 创建编排运行记录并保持未生成快照列为 SQL NULL
`data-service` MUST 注册 `POST /iac_runs/create` 接口，接收 `CreateRunReq` 并在事务内通过 `IacRun.BatchCreateWithTx` 分配单调递增主键 `id` 后批量写入 `iac_run`。创建前系统 MUST 校验 `len(Items)` 在 `1..BatchOperationMaxLimit` 范围内、`bk_biz_id > 0`、`repository_id` 与 `spec_version` 非空、`mode` 与 `phase` 为合法枚举，且任何非空的 `plan_graph`、`plan_results`、`apply_graph` 均为合法 JSON。当请求未提供快照列（或传入 `null`）以及 `reason` 为空串时，系统 MUST 将对应列作为 SQL `NULL` 写入数据库，MUST NOT 写入 `"{}"`。

#### Scenario: 新建初始编排记录时未传快照列保持 NULL
- **WHEN** 通过 `IacRunClient.Create` 提交一条 `bk_biz_id=213`、`repository_id="repo-1"`、`spec_version="v1"`、`mode="plan_and_apply"`、`phase="plan_building"` 且未携带 `plan_graph`、`plan_results`、`apply_graph`、`reason` 的请求
- **THEN** 接口返回非空 `IDs`，数据库中该行的 `plan_graph`、`plan_results`、`apply_graph`、`reason` 均为 SQL `NULL`

#### Scenario: 创建请求包含非法枚举、非法 JSON 或超出批量上限时拒绝写入
- **WHEN** 提交 `bk_biz_id <= 0`、非法 `mode` / `phase` 枚举、非合法 JSON 字节的 `plan_graph` 或条数超过 `BatchOperationMaxLimit` 的 `CreateRunReq`
- **THEN** 接口返回参数校验错误，不开启写库事务

### Requirement: 阶段检查点按需增量更新与置空语义
`data-service` MUST 注册 `PATCH /iac_runs/update` 接口，接收 `UpdateRunReq` 并在单事务内按 `id` 增量更新 `iac_run`。系统 MUST 校验每条 `UpdateRunField` 至少设置了一个可更新字段，且不可变列（`bk_biz_id`、`repository_id`、`spec_version`、`mode`、`tenant_id`、`creator`）MUST NOT 被更新。未设置的 `phase`（空串）、`nil` 字符串指针（`plan_flow_id`、`apply_flow_id`、`plan_task_management_id`、`apply_task_management_id`、`reason`）以及空的 `json.RawMessage`（`plan_graph`、`plan_results`、`apply_graph`）MUST 被跳过而不覆盖库中已有值；非 `nil` 字符串指针（包括指向空串 `""`）MUST 更新对应列；显式传入 JSON 字面量 `null` 的快照列 MUST 将数据库列置为 SQL `NULL`。

#### Scenario: 按阶段依次增量更新检查点不冲掉已有列且未写列保持 NULL
- **WHEN** 新建 `phase="plan_building"` 的 `iac_run` 后，先更新 `plan_graph`，再更新 `plan_task_management_id`（不传 `phase`），随后更新 `phase="plan_running"`、`plan_flow_id` 与 `plan_graph=[]`，最后更新 `plan_results`
- **THEN** 每次更新后读取该记录，已写入列与最新提交值一致，先前写入但本次未传的列保持不变，从未写入的 `apply_graph` 始终保持 SQL `NULL`

#### Scenario: 显式传入空字符串指针或 JSON null 字面量
- **WHEN** 对已有 `reason` 与 `plan_graph` 的 `iac_run` 提交 `Reason = &""` 且 `PlanGraph = json.RawMessage("null")` 的更新
- **THEN** 生成的更新语句将 `reason` 更新为空字符串并将 `plan_graph` 参数置为 `nil`（SQL `NULL`）

#### Scenario: 拒绝未设置任何可更新字段的空更新请求
- **WHEN** 提交仅含 `ID` 而其余所有可更新字段均为空/`nil` 的 `UpdateRunField`
- **THEN** 请求校验直接失败并返回参数错误

### Requirement: 列表分页查询、Count 计数与按过滤条件删除
`data-service` MUST 注册 `POST /iac_runs/list` 与 `DELETE /iac_runs/delete` 接口。`List` MUST 支持按 `IacRunTableColumns` 定义的全部列（包括 `id`、`bk_biz_id`、`repository_id`、`spec_version`、`mode`、`phase`、`plan_task_management_id`、`apply_task_management_id`、`plan_flow_id`、`apply_flow_id`）组合过滤、字段投影与分页查询；当 `Page.Count == true` 时仅返回匹配总数 `Count`。查询结果转换为 `coreiac.Run` 时，数据库值为 SQL `NULL` 的 `plan_graph`、`plan_results`、`apply_graph` MUST 映射为 `nil` `json.RawMessage`（JSON 编码为 `null`），MUST NOT 回退为 `"{}"`。`Delete` MUST 在事务中按 `Filter` 删除匹配记录。

#### Scenario: 读取记录时 NULL JSON 列映射为空 RawMessage
- **WHEN** 查询一条 `plan_graph` 已写入 `[{"id":"1"}]` 而 `apply_graph` 在库中为 SQL `NULL` 的 `iac_run`
- **THEN** 返回的 `coreiac.Run` 中 `PlanGraph` 为 `[{"id":"1"}]`，`ApplyGraph` 为 `nil`（序列化至响应 JSON 为 `null`）

#### Scenario: 按仓库与非终态阶段过滤查询及 Count 统计
- **WHEN** 以 `repository_id = "repo-1"` 且 `phase IN ("plan_building", "plan_running", "apply_building", "apply_running")` 调用 `/iac_runs/list`（分别设置 `Page.Count = true` 与 `Page.Count = false`）
- **THEN** `Count` 模式返回准确的非终态记录数，明细模式返回匹配的 `coreiac.Run` 列表

#### Scenario: 按过滤条件删除运行记录
- **WHEN** 通过 `IacRunClient.Delete` 按 `id` 过滤条件发起删除请求
- **THEN** 目标记录在当前租户下被删除，再次查询返回空列表

### Requirement: DAO 层透明多租户隔离与业务/仓库过滤边界
`IacRun` DAO 的 `BatchCreateWithTx`、`UpdateWithTx`、`DeleteWithTx`、`List` 方法 MUST 全部通过 `orm.NewInjectTenantIDOpt(kt.TenantID)` 自动注入租户条件，调用方请求体无需携带 `tenant_id`。不同 `tenant_id` 之间以及不同 `bk_biz_id` / `repository_id` 过滤条件之间的数据访问 MUST 严格隔离。

#### Scenario: 跨租户与跨业务查询更新删除隔离
- **WHEN** 租户 `t1` 在 `bk_biz_id=213`、`repository_id="repo-1"` 下创建一条 `iac_run` 后，使用租户 `t2` 的上下文对该 `id` 执行 `List`、`Update` 或 `Delete`，或使用租户 `t1` 但过滤 `bk_biz_id=999` 执行 `List`
- **THEN** 查询结果均为空，且租户 `t1` 下的原记录保持未修改、未删除状态
