## 1. 编排入口（`iac-dag-domain-contract`）

- [x] 1.1 `cmd/iac-server/logics/orchestrator` 定义编排器接口 `Interface`（含 `Execute` 方法）及 `ExecuteReq`、`ExecuteResp`。`ExecuteReq` 包含 `BkBizID`、`SpecVersion`、`Mode`、`Blocks`。不暴露 HTTP 接口，不实例化
- [x] 1.2 `ExecuteReq.Validate` 使用项目 `validator`，不在本包定义参数错误哨兵
- [x] 1.3 删除图节点、状态对象、`validate.go`、`errors.go`、`redact.go` 与 `pkg/iacdag/mock`

## 2. data-service 客户端（`iac-run-state-client`）

- [x] 2.1 新增 `pkg/api/core/iac` 的 `Run`、`State`，图与对象列为 `json.RawMessage`
- [x] 2.2 新增 `pkg/api/data-service/iac` 的 Create / Update / List / Delete 请求与响应
- [x] 2.3 新增 `IacRunClient`、`IacStateClient`，并挂到 `global.Client`。不实现 handler 与 DAO

## 3. 测试

- [x] 3.1 `cmd/iac-server/logics/orchestrator/orchestrator_test.go` 覆盖 `Interface` 可实现赋值，以及合法请求、`bk_biz_id=0`、缺少 `spec_version` 的校验
- [x] 3.2 `go test -count=1 ./cmd/iac-server/logics/orchestrator/... ./pkg/api/core/iac/... ./pkg/api/data-service/iac/... ./pkg/client/data-service/global/` 通过
