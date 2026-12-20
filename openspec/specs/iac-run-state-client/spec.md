# iac-run-state-client Specification

## Purpose

`iac_run` 与 `iac_state` 的 data-service 客户端接口。

## Requirements

### Requirement: iac_run 客户端
`pkg/client/data-service/global.Client` MUST 提供 `IacRunClient`，包含 `Create`、`Update`、`List`、`Delete`。路径分别为 `/iac_runs/create`、`/iac_runs/update`、`/iac_runs/list`、`/iac_runs/delete`。`List` MUST 接受 `*core.ListReq` 并返回 `core.ListResultT` 形式的运行记录。运行记录中的 `plan_graph`、`plan_results`、`apply_graph` MUST 为 `json.RawMessage`。运行记录 MUST 分别携带 `plan_task_management_id` 与 `apply_task_management_id`，MUST NOT 再用单个 `task_management_id` 同时关联 plan 与 apply。本变更 MUST NOT 注册 data-service handler 或实现 DAO。

#### Scenario: 后续子需求可以调用创建
- **WHEN** 调用方持有 `*global.Client` 并构造 `CreateRunReq`
- **THEN** 可以通过 `IacRun.Create` 发起请求，而不引用 data-service 的内部 DAO

### Requirement: iac_state 客户端
`pkg/client/data-service/global.Client` MUST 提供 `IacStateClient`，包含 `Create`、`Update`、`List`、`Delete`。路径分别为 `/iac_states/create`、`/iac_states/update`、`/iac_states/list`、`/iac_states/delete`。`current_obj` 与 `deposed_objs` MUST 为 `json.RawMessage`。本变更 MUST NOT 定义 `MutationKind`，也 MUST NOT 实现设计文档 §11.3 的四类写操作。

#### Scenario: 后续子需求可以调用查询
- **WHEN** 调用方持有 `*global.Client` 并构造 `*core.ListReq`
- **THEN** 可以通过 `IacState.List` 发起请求，返回的对象列保持原始 JSON
