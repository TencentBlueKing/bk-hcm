## Context

在 IaC 能力建设中，`iac_repository`、`iac_spec`、`iac_spec_node`、`iac_state` 四张表的 DDL、DAO、`data-service` 路由及 `pkg/iac/iacstate` 已由关联需求正式落地；同时 DAG 编排层已完成契约冻结、Plan/Apply 建图及异步 Flow 提交封装（`cmd/iac-server/logics/orchestrator/{common,plan,apply}`），并通过 `pkg/client/data-service/global/iac_run.go` 中的 `IacRunClient` 调用 `/iac_runs/create`、`/iac_runs/update`、`/iac_runs/list`、`/iac_runs/delete`。

目前 `IacRunClient` 背后尚无 MySQL 表、Table 模型、DAO 与 `data-service` Handler 实现。此外，随着仓库模型接入，`coreiac.Run` 与 `dataiac.CreateRunField` 已新增 `RepositoryID`、`Mode` 及拆分的 `PlanTaskManagementID` / `ApplyTaskManagementID` 字段。本设计将这些最新契约正式落地为生产级 `iac_run` 存储层。

## Goals / Non-Goals

**Goals:**

- 提供独立的 `iac_run` 建表迁移脚本与 `id_generator` 主键配置，列定义与索引完整覆盖编排检查点推进、中断恢复扫描、任务单反查及仓库级非终态校验场景。
- 实现 `IacRunTable` 与 `IacRun` DAO，通过 ORM 多租户注入选项在存储层强制隔离 `tenant_id`，并确保未写入的 JSON 快照列严格保持 SQL `NULL`。
- 实现 `data-service` 的 `/iac_runs/create`、`/iac_runs/update`、`/iac_runs/list`、`/iac_runs/delete` 四个接口及参数校验，无缝承接现有 `IacRunClient` 调用。

**Non-Goals:**

- 不改动或重复实现 `iac_state` 表、`StateManager` 及设计文档 §11.3 的四类状态写操作。
- 不在本变更中实现 `iac-server` 的双模式串联调度与进程重启恢复协程（归属 #1069995598140287143）。
- 不更改 `IacRunClient` 已冻结并被编排层 `flowtest` 依赖的 HTTP 方法与路由路径。

## Decisions

### 1. `iac_run` 表结构与索引设计

- **决策**：新建独立迁移文件 `scripts/sql/9999_20261204_iac_run.sql`（遵循 `9999_YYYYMMDD_<feature>.sql` 惯例，避免与其他未合入分支产生 SQL 文件冲突），创建 `iac_run` 表并写入 `id_generator('iac_run', '0')`：
  - 核心列：`id varchar(64)`、`bk_biz_id bigint`、`repository_id varchar(64)`、`spec_version varchar(64)`、`mode varchar(32)`、`phase varchar(32)`、`plan_task_management_id varchar(64) DEFAULT ''`、`apply_task_management_id varchar(64) DEFAULT ''`、`plan_flow_id varchar(64) DEFAULT ''`、`apply_flow_id varchar(64) DEFAULT ''`、`plan_graph json DEFAULT NULL`、`plan_results json DEFAULT NULL`、`apply_graph json DEFAULT NULL`、`reason text DEFAULT NULL`，以及标准列 `tenant_id`、`creator`、`reviser`、`created_at`、`updated_at`。
  - 二级索引：
    1. `idx_tenant_biz_phase (tenant_id, bk_biz_id, phase)`：支撑业务维度运行列表与阶段筛选；
    2. `idx_tenant_repository_phase (tenant_id, repository_id, phase)`：支撑按仓库查询运行记录及 `.tfstate` 导入前校验「仓库下无非终态 `iac_run`」；
    3. `idx_plan_task_mgmt (plan_task_management_id)` 与 `idx_apply_task_mgmt (apply_task_management_id)`：支撑从异步任务中心关联反查编排记录。
- **备选方案**：沿用早期设计稿不含 `repository_id` 与 `mode` 的表结构。放弃原因：`coreiac.Run` 已引入 `RepositoryID` 与 `Mode`，中断恢复时必须依赖持久化的 `mode` 决定 `plan_running` 成功后的分流方向，且仓库级非终态查询必须依赖 `repository_id`。

### 2. 可空 JSON 快照与 `NULL` 判据建模（`*types.JsonField` 与 `*string`）

- **决策**：在 `IacRunTable` 中将 `PlanGraph`、`PlanResults`、`ApplyGraph` 定义为指针类型 `*types.JsonField`，将 `Reason` 定义为 `*string`（与 `IacSpecNodeTable.ChildrenNodeIDs` / `Content` 一致）：
  - **写入转换**：当请求中的 `json.RawMessage` 长度为 `0`（未传）或等于 `"null"` 时，创建时置为 `nil` 指针，使 `sqlx` 直接绑定 SQL `NULL`；非空时先校验 `json.Valid(raw)` 再封装为 `&types.JsonField(raw)`。`CreateRunField.Reason == ""` 时置 `Reason = nil`（SQL `NULL`），非空时置 `&item.Reason`。
  - **读取转换（`convertTableToIacRun`）**：当 `*types.JsonField` 为 `nil`、空串或 `IsNull()` 时，`coreiac.Run` 对应字段保持 `nil` `json.RawMessage`（JSON 序列化为 `null`，Go 侧 `len(raw) == 0`）；否则转为 `json.RawMessage(*ptr)`。不使用 `JsonField.ToRawMessage()`。
- **理由**：`pkg/dal/table/types/types.go` 中值类型 `types.JsonField("")` 的 `MarshalJSON` 与 `ToRawMessage` 会回退为 `"{}"`。若使用值类型，新建 `iac_run` 时未生成的数组型快照列（`[]PlanNode` / `[]PlanRecord` / `[]ApplyNode`）会在库中写成 `"{}"`，既破坏中断恢复的 `IS NULL` / 空判据，又会导致 JSON 数组反序列化报错。

### 3. 阶段检查点增量更新（`buildIacRunUpdateSQL`）

- **决策**：在 `pkg/dal/dao/iac/run.go` 中封装独立的 `buildIacRunUpdateSQL(model *tableiac.IacRunTable)`（方便像 `state_test.go` 一样对 SQL 构造做纯单元测试）：
  - `AddIgnoredFields`：`types.DefaultIgnoredFields`（`id`、`creator`、`created_at`、`updated_at`）以及创建后不可变的 `"bk_biz_id"`、`"repository_id"`、`"spec_version"`、`"mode"`、`"tenant_id"`。
  - `AddBlankedFields`：`"plan_flow_id"`、`"apply_flow_id"`、`"plan_task_management_id"`、`"apply_task_management_id"`、`"reason"`、`"plan_graph"`、`"plan_results"`、`"apply_graph"`。
  - 由于上述 8 个字段在 `IacRunTable` 中均为指针类型（`*string` 或 `*types.JsonField`，底层 `Kind` 为 `reflect.String`），`RearrangeSQLDataWithOption` 在指针为 `nil` 时自动跳过该列，在指针非 `nil`（包括 `&""` 置空字符串）时生成 `col = :col`。
  - 对于 `PlanGraph`、`PlanResults`、`ApplyGraph` 三个 JSON 指针列，若非 `nil` 且 `ptr.IsNull()`（即调用方显式传 `null`），在 `buildIacRunUpdateSQL` 中覆盖 `toUpdate[col] = nil`，将数据库列显式更新回 SQL `NULL`。
  - `Phase` 为值类型 `enumor.RunPhase`：非空时校验 `Phase.Validate()` 并生成更新子句；为空串时跳过（兼容 `FlowSubmitter` 仅回写 `plan_task_management_id` / `apply_task_management_id` 而不改 `phase` 的调用）。

### 4. 多租户隔离与路由挂载

- **决策**：
  1. 在 `pkg/dal/table/table.go` 注册 `IacRunTable Name = "iac_run"` 并设置 `TableMap[IacRunTable] = {EnableTenant: true}`；DAO 的 `BatchCreateWithTx`、`UpdateWithTx`、`DeleteWithTx`、`List` 统一调用 `d.Orm.ModifySQLOpts(orm.NewInjectTenantIDOpt(kt.TenantID))`。
  2. 在 `cmd/data-service/service/iac/service.go` 新增 `svc.initIacRunRoutes(h)`，注册：
     - `POST /iac_runs/create` → `CreateIacRuns`
     - `PATCH /iac_runs/update` → `UpdateIacRuns`
     - `POST /iac_runs/list` → `ListIacRuns`
     - `DELETE /iac_runs/delete` → `DeleteIacRuns`
- **备选方案**：将路由改为 `/iac_run/batch/create` 等单数批量路径并同步修改 `IacRunClient` 与 `flowtest/server.go`。放弃原因：`/iac_runs/*` 已在契约子需求（#1069995598140286097）冻结并被 `plan/flow_test.go`、`apply/flow_test.go` 与 `flowtest` 广泛使用，保持原路径可实现零破坏对接。

## Risks / Trade-offs

- **[Risk] 调用方传入非法 JSON 字节流导致 MySQL JSON 列报错才回滚** → **Mitigation**：在 `dataiac.CreateRunField.Validate()` 与 `dataiac.UpdateRunField.Validate()` 中前置校验非空 `PlanGraph` / `PlanResults` / `ApplyGraph` 满足 `json.Valid`，非法 JSON 直接在请求校验层返回 `InvalidParameter`（400）。
- **[Risk] 空更新请求导致生成仅含 `updated_at = now()` 的无意义写操作** → **Mitigation**：在 `UpdateRunField.Validate()` 中校验至少设置了一个可更新字段（`Phase != ""` 或任一指针/JSON 字段非空），否则返回 `InvalidParameter`。
- **[Risk] 单次批量创建或更新条数过大拖慢事务** → **Mitigation**：对齐 `IacStateBatchCreateReq` / `IacStateBatchUpdateReq`，在 `CreateRunReq.Validate()` 与 `UpdateRunReq.Validate()` 中限制 `len(req.Items) <= constant.BatchOperationMaxLimit`（500）。

## Migration Plan

1. 部署或升级环境前执行 `scripts/sql/9999_20261204_iac_run.sql`，完成 `iac_run` 建表与 `id_generator` 初始化（`CREATE TABLE IF NOT EXISTS` 支持幂等执行）。
2. 发布包含 `IacRun` DAO 与 `/iac_runs/*` 路由的 `data-service`，再启用依赖真实落库的 `iac-server` 编排能力。
3. 回滚时直接回退服务版本即可，新增独立表 `iac_run` 不影响既有表与线上业务。
