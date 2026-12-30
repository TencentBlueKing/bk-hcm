## 1. MySQL 建表迁移与 Table 模型（`iac-run-storage`）

- [x] 1.1 新增 `scripts/sql/9999_20261204_iac_run.sql`，创建 `iac_run` 表（含 `id`、`bk_biz_id`、`repository_id`、`spec_version`、`mode`、`phase`、`plan_task_management_id`、`apply_task_management_id`、`plan_flow_id`、`apply_flow_id`、`plan_graph`、`plan_results`、`apply_graph`、`reason` 及多租户与审计列）、4 个二级索引（`idx_tenant_biz_phase`、`idx_tenant_repository_phase`、`idx_plan_task_mgmt`、`idx_apply_task_mgmt`）及 `id_generator('iac_run', '0')` 种子记录
- [x] 1.2 在 `pkg/dal/table/table.go` 新增 `IacRunTable Name = "iac_run"` 并在 `TableMap` 注册 `{EnableTenant: true}`；新增 `pkg/dal/table/iac/run.go`，定义 `IacRunTable`（`PlanGraph` / `PlanResults` / `ApplyGraph` 为 `*types.JsonField`，`Reason` 为 `*string`）、列描述符与 `InsertValidate()` / `UpdateValidate()`，并在 `pkg/dal/table/iac/iac_test.go` 补充表模型校验单测

## 2. `IacRun` DAO 与多租户持久化（`iac-run-storage`）

- [x] 2.1 在 `pkg/dal/dao/types/iac.go` 新增 `ListIacRunDetails`；新增 `pkg/dal/dao/iac/run.go`，实现 `IacRun` 接口（`BatchCreateWithTx`、`UpdateWithTx`、`DeleteWithTx`、`List`）与 `buildIacRunUpdateSQL`（锁定不可变列，将 5 个字符串指针与 3 个 JSON 指针纳入 `AddBlankedFields`，将 JSON `"null"` 置为 `nil` 以写入 SQL `NULL`，全方法通过 `orm.NewInjectTenantIDOpt(kt.TenantID)` 注入租户隔离）
- [x] 2.2 在 `pkg/dal/dao/dao.go` 的 `Set` 接口与 `pkg/dal/dao/iac.go` 的 `*set` 实现中新增并挂载 `IacRun() daoiac.IacRun`

## 3. API 参数校验完善与 `data-service` 路由 Handler（`iac-run-storage`）

- [x] 3.1 完善 `pkg/api/data-service/iac/run.go` 请求校验：`CreateRunReq.Validate()` / `UpdateRunReq.Validate()` 补充 `BatchOperationMaxLimit` 条数上限、`RunMode` / `RunPhase` 枚举合法性、非空 JSON 快照 `json.Valid` 校验以及 `UpdateRunField` 至少设置一项可更新字段校验；更新 `pkg/client/data-service/global/iac_run.go` 注释
- [x] 3.2 新增 `cmd/data-service/service/iac/run.go` 并在 `cmd/data-service/service/iac/service.go` 调用 `svc.initIacRunRoutes(h)` 注册 `POST /iac_runs/create`、`PATCH /iac_runs/update`、`POST /iac_runs/list`、`DELETE /iac_runs/delete`，实现 `CreateIacRuns`、`UpdateIacRuns`、`ListIacRuns`、`DeleteIacRuns` 及 `convertTableToIacRun`（确保 SQL `NULL` 快照列转换为 `nil` `json.RawMessage`）

## 4. 单元测试与端到端契约验证（`iac-run-storage`）

- [x] 4.1 新增 `pkg/dal/dao/iac/run_test.go`，验证 `buildIacRunUpdateSQL`（部分字段更新、仅回写任务单 ID 不传 `phase`、空字符串指针置空、JSON `"null"` 还原 SQL `NULL`、跳过未传字段）及 DAO 层租户隔离与主键分配逻辑（覆盖 AC-501、AC-504）
- [x] 4.2 新增 `cmd/data-service/service/iac/run_test.go`，验证 `convertTableToIacRun`（SQL `NULL` 与非空 JSON 往返）、请求参数校验边界，以及基于 `IacRunClient` → `data-service` Handler 的闭环测试（创建 → 分步检查点增量更新 → 按业务/仓库/阶段查询与 Count → 跨租户隔离 → 按条件删除）
- [x] 4.3 执行 `go test -v -race ./pkg/dal/table/iac/... ./pkg/dal/dao/iac/... ./pkg/api/data-service/... ./cmd/data-service/service/iac/... ./cmd/iac-server/logics/orchestrator/...`，确认本变更与上游编排层全部测试及竞态检查通过
