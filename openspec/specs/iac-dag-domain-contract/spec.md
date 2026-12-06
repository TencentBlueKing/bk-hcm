# iac-dag-domain-contract Specification

## Purpose

调度器调用的编排入口与请求校验。

## Requirements

### Requirement: 调度器调用的编排入口
`cmd/iac-server/logics/orchestrator` MUST 声明编排器接口 `Interface`，提供启动编排方法 `Execute(kt *kit.Kit, req *ExecuteReq) (*ExecuteResp, error)`。这是调度器在解析器产出 `blocks` 之后调用的进程内接口，MUST NOT 暴露为 HTTP 接口，也 MUST NOT 在本变更实例化实现。`ExecuteReq` MUST 包含 `BkBizID`、`SpecVersion`、`Mode`、`Blocks`。`Blocks` 的元素类型 MUST 为 `*iacparser.Block`。`Mode` MUST 使用 `enumor.RunMode`。`ExecuteResp.Phase` MUST 使用 `enumor.RunPhase`。

#### Scenario: 后续任务可以基于 Interface 实例化
- **WHEN** 后续代码或测试声明实现 `Execute` 方法的结构体并赋值给 `orchestrator.Interface`
- **THEN** 赋值可以编译，且当前包不提供编排器的具体实现或构造函数

### Requirement: 编排请求校验
`ExecuteReq.Validate()` MUST 使用项目 `validator`。`BkBizID <= 0`、`SpecVersion` 为空或 `Mode` 为空时 MUST 返回错误。这三项合法时 MUST 返回 `nil`，空的 `Blocks` 仍然合法。本包 MUST NOT 定义 `ErrInvalidParam` 或其他领域错误哨兵。

#### Scenario: 合法请求通过
- **WHEN** `bk_biz_id` 为 `100`、`spec_version` 为 `v1`、`mode` 为 `plan_only`，且 `blocks` 含一个已解析块
- **THEN** `Validate()` 返回 `nil`

#### Scenario: 业务 ID 非法
- **WHEN** `bk_biz_id` 为 `0` 且其余必填字段合法
- **THEN** `Validate()` 返回错误

### Requirement: 图结构留到使用时定义
本变更 MUST NOT 定义 `PlanNode`、`PlanTaskResult`、`PlanRecord`、`ApplyNode`、`StateRecord`、`ObjectRecord`、`FlowSubmit`、`FlowTask`，也 MUST NOT 提供 `StateKey`、`FormatDeposedKey` 或 `ValidateActionID`。

#### Scenario: 契约包不导出图节点
- **WHEN** 查看 `cmd/iac-server/logics/orchestrator`
- **THEN** 可引用 `Interface`、`ExecuteReq`、`ExecuteResp`，且不存在上述图结构类型
