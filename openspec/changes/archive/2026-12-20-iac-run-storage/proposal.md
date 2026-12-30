## Why

IaC 仓库、Spec 版本与受管实例状态（`iac_repository`、`iac_spec`、`iac_spec_node`、`iac_state`）四张表已由关联需求正式落地，而记录单次 DAG 编排执行上下文与两阶段检查点快照的 `iac_run` 表在全仓仍仅有客户端骨架（`IacRunClient`），缺少 MySQL 建表脚本、Table/DAO 层与 `data-service` 服务端路由，导致编排层对 `/iac_runs/*` 的真实调用无法落库，也阻塞了后续双模式调度与中断幂等恢复、`iac_spec.last_run_id` 关联以及 `.tfstate` 初始导入时「无非终态 `iac_run`」准入校验。本变更正式补齐 `iac_run` 的完整持久化存储与 `data-service` 接口。

## What Changes

- 新增 MySQL 迁移脚本 `scripts/sql/9999_20261204_iac_run.sql`：创建 `iac_run` 正式表（包含 `id`、`bk_biz_id`、`repository_id`、`spec_version`、`mode`、`phase`、`plan_task_management_id`、`apply_task_management_id`、`plan_flow_id`、`apply_flow_id`、可空 JSON 快照列 `plan_graph` / `plan_results` / `apply_graph`、可空失败原因 `reason` 及多租户与审计列），建立主键及 `idx_tenant_biz_phase`、`idx_tenant_repository_phase`、`idx_plan_task_mgmt`、`idx_apply_task_mgmt` 四个索引，并写入 `id_generator('iac_run', '0')` 种子记录。
- 在 `pkg/dal/table` 注册 `IacRunTable`（启用 `EnableTenant: true`），新增 `pkg/dal/table/iac/run.go` 定义 `IacRunTable` 模型、列描述符及 `InsertValidate` / `UpdateValidate` 校验（可空 JSON 列采用 `*types.JsonField`、`reason` 采用 `*string`，确保未写入的检查点列在数据库中严格保持 SQL `NULL`）。
- 在 `pkg/dal/dao` 新增 `pkg/dal/dao/iac/run.go` 实现 `IacRun` DAO（`BatchCreateWithTx`、`UpdateWithTx`、`DeleteWithTx`、`List`），在 `pkg/dal/dao/types/iac.go` 补充 `ListIacRunDetails` 并在 `dao.Set` 暴露 `IacRun()`；全方法统一注入 `orm.NewInjectTenantIDOpt(kt.TenantID)` 实现租户级透明隔离，并支持指针字段置空及 JSON `"null"` 字面量还原为 SQL `NULL`。
- 完善 `pkg/api/data-service/iac/run.go` 的请求校验（批量条数上限 `BatchOperationMaxLimit`、`RunMode` / `RunPhase` 枚举合法性、有效 JSON 格式及 `UpdateRunField` 至少设置一项可更新字段校验），并更新 `pkg/client/data-service/global/iac_run.go` 注释。
- 在 `cmd/data-service/service/iac/` 新增 `run.go` 并在 `service.go` 注册 `/iac_runs/create`、`/iac_runs/update`、`/iac_runs/list`、`/iac_runs/delete` 四个 Handler，无缝承接 `IacRunClient` 的批量创建、阶段检查点增量更新、列表查询（含 Count 与字段投影）及按过滤条件删除。
- 不重复实现已落地的 `iac_state` 存储层与设计文档 §11.3 四类写操作，不修改 `iac-server` 编排调度与中断恢复逻辑。

## Capabilities

### New Capabilities
- `iac-run-storage`: `iac_run` 编排运行记录的 MySQL 表结构、Table/DAO 多租户持久化、可空 JSON 检查点增量更新与 `data-service` CRUD 接口实现。

### Modified Capabilities
<!-- 无已归档基线 spec 需要变更 -->

## Impact

- **数据库**：新增 `iac_run` 表及 `id_generator` 种子配置（`scripts/sql/9999_20261204_iac_run.sql`）。
- **代码**：
  - `pkg/dal/table/table.go`、`pkg/dal/table/iac/run.go`、`pkg/dal/table/iac/iac_test.go`
  - `pkg/dal/dao/types/iac.go`、`pkg/dal/dao/dao.go`、`pkg/dal/dao/iac.go`、`pkg/dal/dao/iac/run.go`、`pkg/dal/dao/iac/run_test.go`
  - `pkg/api/data-service/iac/run.go`、`pkg/client/data-service/global/iac_run.go`
  - `cmd/data-service/service/iac/service.go`、`cmd/data-service/service/iac/run.go`、`cmd/data-service/service/iac/run_test.go`
- **上下游协同**：直接打通 `cmd/iac-server/logics/orchestrator` 已接入的 `IacRunClient` 调用链路（路由保持 `/iac_runs/*` 零破坏兼容 `flowtest`），并为下游《Flow双模式调度与中断幂等恢复》（#1069995598140287143）、Spec 执行记录回填（#1069995598140524695）与 `.tfstate` 导入非终态校验（#1069995598140233735）提供底层数据支撑。
