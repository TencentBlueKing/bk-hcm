# clb-task-action-reentry Specification

## Purpose

规定 `cmd/task-server` 中 12 类负载均衡（CLB）异步任务（共 13 个 Action）在服务重启重入时的状态准入、已终态明细保护以及部署范围约束，避免 `task-server` 重启后 `task_detail` 永久卡在 `running` 状态。

## Requirements

### Requirement: 批次型 CLB Action 重启重入状态准入与终态保护
系统 SHALL 在 `cmd/task-server` 下全部 10 个批次型 CLB 异步 Action（`BatchTaskBindTargetAction`、`BatchTaskDeleteListenerAction`、`BatchTaskSyncLbDeleteAction`、`BatchTaskSyncLbUpsertAction`、`AddTargetToGroupAction`、`RemoveTargetAction`、`ModifyTargetPortAction`、`ModifyTargetWeightAction`、`ListenerRuleAddTargetAction`、`BatchTaskTCloudCreateL7RuleAction`）中放行处于 `init` 或 `running` 状态的 `task_detail` 记录，跳过已取消或全部已成功的批次，并将终态写回范围限定为可执行（`init`/`running`）明细 `RunnableIDs`。

#### Scenario: 服务重启后重入处于 running 状态的批次
- **WHEN** 批次型 Action 将本批 `task_detail` 更新为 `running` 后 `task-server` 发生重启，WatchDog 重新派发该 `async_flow_task`
- **THEN** Action SHALL 放行处于 `running` 状态的明细而不报 `status(running) is not init` 错误（已为 `running` 的明细跳过重复置 `running` 写库），正常执行批次操作并针对 `RunnableIDs` 完成终态写回

#### Scenario: 删除监听器重入且监听器已不存在时收敛为成功
- **WHEN** `BatchTaskDeleteListenerAction` 重入包含可执行（`init` 或 `running`）明细的批次，且数据库查询匹配监听器为空（`len(lblList) == 0`）
- **THEN** Action SHALL 跳过云端删除接口调用，将 `RunnableIDs` 写回 `success` 终态以避免明细卡在 `running`，若写回失败则返回错误

#### Scenario: 包含取消明细或全部已成功的批次直接跳过
- **WHEN** 批次型 Action 检查本批 `task_detail` 列表，发现存在任意 `cancel` 状态明细，或全部明细均已处于 `success` 状态
- **THEN** Action SHALL 跳过云端接口执行并返回 `nil` 错误（附带跳过原因），不覆写已落盘的终态记录

#### Scenario: 含未终态与已终态明细的混合批次保护已终态记录不被覆写
- **WHEN** 批次型 Action 检查本批 `task_detail` 列表，发现同时存在可执行（`init`/`running`）明细与已终态（`success`/`failed`）明细
- **THEN** Action SHALL 放行本批执行，仅将 `InitIDs` 更新为 `running`，终态写回仅针对 `RunnableIDs` 以避免覆写已落盘的 `success`/`failed` 状态与原因；且 `BatchTaskTCloudCreateL7RuleAction` SHALL 在 `checkExistsRule` 中跳过已终态明细

#### Scenario: 全终态含 failed 批次或存在未知状态明细时拒绝执行
- **WHEN** 批次型 Action 检查本批 `task_detail` 列表，遇到 `init`/`running`/`success`/`failed`/`cancel` 之外的未知状态，或全部明细均已终态且至少有一条处于 `failed` 状态
- **THEN** Action SHALL 返回 `errf.InvalidParameter` 错误拦截执行

#### Scenario: ModifyTargetPortAction 重入时过滤已完成改端口的 RS
- **WHEN** `ModifyTargetPortAction` 检测到本次属于重启重入（`len(InitIDs) < len(RunnableIDs)`）
- **THEN** Action SHALL 在每批调用云端改端口接口前查询本地 target 当前端口，过滤掉已更新为 `NewPort` 的 RS；若该批 RS 均已更新则跳过本次云端调用

#### Scenario: ListenerRuleAddTargetAction 查询 LB 基础信息失败时写回失败终态
- **WHEN** `ListenerRuleAddTargetAction` 已将 `RunnableIDs` 置为 `running`，随后调用 `GetResBasicInfo` 返回错误
- **THEN** Action SHALL 通过 `defer` 将 `RunnableIDs` 写回 `failed` 终态，避免明细永久停留在 `running`

### Requirement: 逐条循环型 CLB Action 重启重入与已终态保护
系统 SHALL 在全部 3 个逐条循环型 CLB Action（`BatchTaskUnBindTargetAction`、`BatchTaskModifyRsWeightAction`、`BatchTaskTCloudCreateListenerAction`）中按条检查 `detail.State`，放行 `init` 和 `running` 明细并跳过 `success` 与 `cancel` 明细（不触发外层状态写回），同时支持 `BatchTaskTCloudCreateListenerAction` 在 `AbortOnFailed` 为 `false` 时的批次预检逻辑。

#### Scenario: 逐条循环型 Action 重跑混合批次时跳过 success 与 cancel 明细
- **WHEN** 逐条循环型 Action 重跑同时包含 `success`/`cancel` 与 `init`/`running` 明细的批次
- **THEN** Action SHALL 对每条 `success` 与 `cancel` 明细直接 `continue` 跳过（不调用云端接口、不调用 `BatchUpdateTaskDetailResultState` 覆写原状态），仅执行 `init`/`running` 明细并正常写回 `success` 或 `failed` 终态

#### Scenario: 逐条循环型 Action 重入处于 running 状态的单条明细并写回终态
- **WHEN** `task-server` 在循环执行中途重启导致某条 `task_detail` 滞留在 `running` 状态，WatchDog 重新派发该 Action
- **THEN** Action SHALL 放行该 `running` 明细（跳过重复置 `running` 写库），执行云端操作并正常写回 `success` 或 `failed` 终态

#### Scenario: 逐条循环型 Action 遇到 failed、未知状态或查询失败时报错且不覆写状态
- **WHEN** 逐条循环型 Action（`BatchTaskUnBindTargetAction`、`BatchTaskModifyRsWeightAction` 或 `AbortOnFailed=true` 时的 `BatchTaskTCloudCreateListenerAction`）遇到 `failed` 状态、未知状态或 `ListTaskDetail` 查询失败
- **THEN** Action SHALL 立即返回错误，且不调用 `BatchUpdateTaskDetailResultState` 覆写该明细已落盘的状态

#### Scenario: 创建监听器 Action 在关闭 AbortOnFailed 时重入跳过历史 failed 明细
- **WHEN** `BatchTaskTCloudCreateListenerAction` 以 `AbortOnFailed=false` 运行，且批次中同时包含已落盘的 `failed`/`success` 明细与剩余 `init`/`running` 明细
- **THEN** Action SHALL 先通过 `CheckTaskDetailRunnable` 执行批次预检：遇到 `cancel` 或全 `success` 整批跳过，全终态含 `failed` 拦截报错，混合批次跳过已终态（`success` 与 `failed`）明细并继续执行剩余 `RunnableIDs`

#### Scenario: 创建监听器 Action 在开启 AbortOnFailed 时失败返回创建错误
- **WHEN** `BatchTaskTCloudCreateListenerAction` 以 `AbortOnFailed=true` 运行且 `createSingleListener` 返回错误
- **THEN** Action SHALL 将该明细写回 `failed` 状态，并立即返回该创建错误（而非 `nil`）

### Requirement: 仅限 task-server 的单服务部署范围
系统 SHALL 严格在 `cmd/task-server` 内实现本次 CLB 重启恢复改造，不修改 `data-service`、`pkg/dal`、`pkg/api/data-service`、`cloud-server` 或 `pkg/async`。

#### Scenario: 独立升级 task-server 无跨服务发布耦合
- **WHEN** 仅升级发布 `task-server`，而 `data-service` 与 `cloud-server` 保持不变
- **THEN** 全部 13 个 CLB Action SHALL 复用既有 `TaskDetail` 接口契约与数据库表结构正常运行，无跨服务发布顺序依赖
