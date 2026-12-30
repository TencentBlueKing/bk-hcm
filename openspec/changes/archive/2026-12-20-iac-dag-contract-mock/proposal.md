## Why

调度器在 HCL 解析完成后，需要一个稳定的编排入口。图节点、状态对象和校验规则在真正建图之前无法核对，提前冻结会把未证实的结构扩散到后续子需求。本变更只留下调度器入口，以及后续存储子需求可以直接调用的 `iac_run` / `iac_state` data-service 客户端。

## What Changes

- 在 `cmd/iac-server/logics/orchestrator` 定义编排器接口 `Interface`，提供启动编排方法 `Execute(kt *kit.Kit, req *ExecuteReq) (*ExecuteResp, error)`。入参为已解析的 `blocks`、`bk_biz_id`、`spec_version`、`mode`。不暴露 HTTP 接口，后续任务基于该 `Interface` 实现并实例化注入到 `iac-server`。
- 执行模式与编排阶段复用 `pkg/criteria/enumor` 中的 `RunMode`、`RunPhase`。9 类 `ApplyAction` 与 3 类 `ApplyOp` 仍留在 `enumor`，等动作合成子需求使用时再接入。
- 提供 `IacRunClient` 与 `IacStateClient` 的 Create / Update / List / Delete。图快照和实例对象使用 `json.RawMessage`，不在本变更定义节点或对象结构。
- 不实现 data-service handler、DAO 和建表。
- 删除提前定义的图节点、状态对象、`stateKey`、`DeposedKey`、本地错误哨兵和内存 Mock。

## Capabilities

### New Capabilities

- `iac-dag-domain-contract`：调度器调用的编排入口与请求校验。
- `iac-run-state-client`：`iac_run` 与 `iac_state` 的 data-service 客户端接口。

### Modified Capabilities

（无。`openspec/specs/` 中尚无 DAG 编排相关基线 spec。）

## Impact

- **代码**：`cmd/iac-server/logics/orchestrator/orchestrator.go`；`pkg/api/core/iac`；`pkg/api/data-service/iac`；`pkg/client/data-service/global` 增加两个客户端并挂到 `Client`。
- **依赖**：复用 `pkg/iacparser.Block`、`pkg/criteria/enumor`、`pkg/criteria/validator` 与现有 data-service client。
- **消费方**：后续 Plan / Apply 子需求定义自己的图结构；存储子需求实现这两个客户端背后的 handler 与 DAO。
- **不改动**：`cmd/iac-server` 路由、`cmd/data-service` handler、数据库表、`task-server`。
