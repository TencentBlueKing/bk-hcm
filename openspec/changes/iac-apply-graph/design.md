## Context

Plan 图构建与动作合成（`iac-plan-graph-synthesize`）已经在 `cmd/iac-server/logics/orchestrator` 产出 `[]PlanNode` 与 `[]PlanRecord`（含历史残留 `Deposed` 的 `Delete` 记录），并通过 `PlanDispatcher` 把 `plan_and_apply` 模式的 `iac_run` 推进至 `apply_building`。

此时还差两件事才能把云上变更安全交给 `task-server` 执行：
1. **建 Apply 图**：替换动作要拆分为 `#apply` 与 `#destroy` 双节点，CBD 替换需要确定性的 `d_{run_id}`，且必须结合 `NewDeps`、`OldDeps`、`StateDeps` 执行 Pass 1～4 四趟扫描建边与传递约简，避免云侧引用拒删或正反向边同趟撞环。
2. **发起 Apply 异步任务流并更新 `iac_run`**：与 Plan 阶段对称，创建独立的 Apply `task_management`、`task_detail` 与 `IsInitState=true` 的 `FlowIacApply`，回写 `apply_task_management_id` 与 `apply_flow_id` 后启动 Flow；当全部动作为 `NoOp` 导致 Apply 图为空时，直接将 `iac_run` 收口为 `succeeded`。

`task-server` 中调用 `hc-service` 北向接口的 `ActionIacApplyNode` 执行器与 `iac_state` 写操作不在本变更实现。

## Goals / Non-Goals

**Goals:**

- 为 `ObjectRecord` 补齐 `DependsOn`、`Plugin`、`PluginInstanceID`、`TypeName`、`Identity`（`omitempty` 保持既有测试兼容），使孤儿与历史 `Deposed` 的 `#destroy` 能读取旧依赖与定位三元组。
- 在 `cmd/iac-server/logics/orchestrator` 定义 `ApplyBuildInput`、`ApplyNode`、`ApplyTaskDetailParam`、`ApplyNodeTaskParam`、`ApplyFlowSubmitResult` 与 `ErrInvalidParam`，提供 `BuildApplyGraph(kt *kit.Kit, in ApplyBuildInput) ([]ApplyNode, error)`。
- 严格按设计文档 §8.2～§8.3.2 实现拆点、Pass 1～3 建边与防环反转、Pass 4 Kahn 成环检测与两跳可达 DFS 传递约简，产出确定性编号的无环 `[]ApplyNode`。
- 在 `pkg/criteria/enumor` 注册 `FlowIacApply`、`ActionIacApplyNode`、`TaskIacApply`，并实现 `ApplyDispatcher.SubmitApplyFlow` 完成 Apply 任务流创建与 `iac_run` 阶段推进。
- 1,000 节点、3,000 边稀疏 DAG 输入下，`BuildApplyGraph` P99 耗时小于 35ms。

**Non-Goals:**

- 不实现 `task-server` 侧的 `ActionIacApplyNode` 执行器，不处理 `lifecycle.destroy = false` 跳过北向删除的执行逻辑。
- 不实现 Apply Flow 终态轮询等待、断点恢复与 `Execute` 全链路双模式编排（归属《Flow双模式调度与中断幂等恢复》）。
- 不读写 `iac_state`，不实现 `data-service` 的 `iac_run` / `iac_state` handler、DAO 与建表。

## Decisions

### 1. 代码组织与 `ObjectRecord` 扩展

- **决策**：继续放在 `package orchestrator`：
  - `plan_types.go`：在 `ObjectRecord` 补充 `DependsOn []string`、`Plugin string`、`PluginInstanceID string`、`TypeName string`、`Identity json.RawMessage`（全部带 `omitempty`，不破坏已有 Plan 单测字面量）。
  - `plan_errors.go`：新增 `ErrInvalidParam` 与脱敏构造函数 `InvalidParamError`，以及列出环上 `(BlockID, Op)` 的 `ApplyGraphCycleError`（底层同样 wrap `ErrGraphCycle`）。
  - `apply_types.go`：`ApplyBuildInput`、`ApplyNode`、`ApplyTaskDetailParam`、`ApplyNodeTaskParam`、`ApplyFlowSubmitResult`。
  - `apply_graph.go`：`applyGraphBuilder`，封装拆点、三份依赖集计算、Pass 1～4 与稳定编号。
  - `apply_flow.go`：`ApplyDispatcher`（持有 `*dataservice.Client` 与 `*tsclient.Client`）。
- **理由**：与 `plan_graph.go` / `plan_flow.go` 保持完全一致的 Builder 模式与客户端注入方式，同包直接共享 `PlanNode`、`PlanRecord`、`StateRecord` 与脱敏日志辅助函数。

### 2. 节点唯一键、拆点与 `DeposedKey` 规则（F-301）

- **决策**：成图期内部以三元组 `nodeKey{BlockID, Op, DeposedKey}` 唯一标识一个节点：
  - 当 `PlanRecords` 中存在 `CreateThenDelete` 时，校验 `in.RunID` 非空且仅含 `[A-Za-z0-9_-]`，派生 `DeposedKey = "d_" + in.RunID`；若存在任意 `PlanRecord`（非空输入）而 `in.RunID == ""`，直接返回 `ErrInvalidParam`（全空 `PlanRecords` 允许直接返回 `[]ApplyNode{}`；非空输入要求有效 `RunID`）。
  - `DeposedKey == ""` 的记录按 `BlockID` 关联 `PlanNodes` 中的对应 `PlanNode`（缺失对应 `PlanNode` 返回 `ErrInvalidParam`）：
    - `NoOp`：跳过；
    - `Create` / `Update` / `Read` / `Import`：生成 `(BlockID, apply, "")`，携带 `PlanNode.Block` 与 `PlanNode.Prior`；
    - `Delete`：生成 `(BlockID, destroy, "")`，`Block = PlanNode.Block`（孤儿为 `nil`），`Prior = PlanNode.Prior`；
    - `Forget`：生成 `(BlockID, forget, "")`，`Block = nil`，`Prior = PlanNode.Prior`；
    - `DeleteThenCreate`：生成 `(BlockID, destroy, "")` 与 `(BlockID, apply, "")`；
    - `CreateThenDelete`：生成 `(BlockID, apply, "d_"+RunID)` 与 `(BlockID, destroy, "d_"+RunID)`，两者均携带 `PlanNode.Block` 与成图时的 `PlanNode.Prior`（即旧 `Current`）。
  - `DeposedKey != ""` 的记录（仅允许 `Action == Delete`）：不要求出现在 `PlanNodes` 中，直接从 `in.State[rec.BlockID].Deposed[rec.DeposedKey]` 读取 `*ObjectRecord` 作为 `Prior`（缺失或为 `nil` 返回 `ErrInvalidParam`），`Block = nil`，生成 `(BlockID, destroy, rec.DeposedKey)`。

### 3. 三份依赖集合与 `import` 共存下的实例级映射

- **决策**：对每个参与建边的实例维护三份依赖（元素均为上游 `block_id`）：
  - **配置实例（来自 `PlanNode`）**：
    - `NewDeps(V)`：`V.Block != nil` 时取 `V.Block.DependsOn`，否则为空；
    - `OldDeps(V)`：`V.Prior != nil` 时取 `V.Prior.DependsOn`，否则为空；
    - `StateDeps(V)`：`V.Prior != nil` 且 `V.Kind == resource` 时取 `OldDeps(V)`；`V.Prior == nil`（新建资源或 `data`/`import`）时取 `NewDeps(V)`；孤儿节点无 `#apply` 不消费 `StateDeps`。
  - **历史残留 `Deposed` 节点 `D`**：`NewDeps(D) = ∅`，`OldDeps(D) = D.Prior.DependsOn`。
- **关于同一 `block_id` 存在多个 `#destroy` 节点**：某个 `U` 可能既有本次替换/删除的 `U#destroy`（`DeposedKey == ""` 或 `"d_"+RunID`），又有若干历史残留 `Deposed` 的 `U#destroy`（`DeposedKey == oldKey`）。Pass 2 连边时严格区分「本次销毁节点」与「历史残留 `Deposed` 节点」：
  - 同实例先删后建：仅连本次替换配对的 `U_d → U_a`，不连历史 `Deposed`；
  - `StateDeps` 销毁 → `V_a`：对 `U` 的本次销毁节点（若存在），只要 `U ∈ StateDeps(V)` 即连 `U_d → V_a`；对 `U` 的历史残留 `Deposed` 节点 `U_hist_d`，**仅当 `U ∈ OldDeps(V)` 且 `Action(V) == Update`** 时连 `U_hist_d → V_a`（以便 Pass 3 在 `V` 解绑 `U` 时将其翻转为 `V_a → U_hist_d`）；
  - 旧依赖反向清理：对任意清理节点 `X`（本次 `V_d`、历史 `V_hist_d` 或 `V#forget`）及其 `U ∈ OldDeps(X)`，向 `U` 的本次 `U_d`（豁免 `X` 为本次 CBD 的 `V_d` 且 `U` 为本次 DBC 的 `U_d`）以及 `U#forget` 连边（`V#forget` 仅连 `U#forget`）；若 `U` 同时存在历史 `U_hist_d`，`V_d` / `V_hist_d` 也连向 `U_hist_d`，确保旧下游对象先于旧上游残留对象销毁；
  - 旧下游销毁 → 旧上游原地更新：仅非历史残留的本次 `V_d` 在 `U ∈ OldDeps(V)` 且 `Action(U) == Update`（`U` 仅有 `U_a`）时连 `V_d → U_a`。

### 4. Pass 3 扩散、两档排序与防环反转

- **决策**：
  1. **初始种子 `initDefer`**：扫描全部 `Op == destroy` 节点 `d`：
     - Tier 0 种子：`d` 是本次 `CreateThenDelete` 的销毁节点，或 `d` 是历史残留 `Deposed` 节点；
     - Tier 1 种子：存在某个 `Action(V) == Update` 的实例 `V`，满足 `d.BlockID ∈ OldDeps(V)` 且 `d.BlockID ∉ NewDeps(V)`（若同时命中 Tier 0，归为 Tier 0）。
  2. **清理后继扩散**：沿 Pass 2 建立的 `destroy → destroy` 有向边从 `initDefer` 向后 BFS/DFS，把所有可达 `destroy` 节点并入 `deferDestroy`：
     - 从 Tier 0 种子可达的节点标记为高优档（`tier = 0`，即“CBD 与历史 `Deposed` 及其清理后继”）；
     - 仅从 Tier 1 种子可达而不可从 Tier 0 到达的节点标记为次优档（`tier = 1`，即“仅因解绑进入 `deferDestroy`”）。
  3. **同实例边反转**：对 `deferDestroy` 中属于本次 `CreateThenDelete` 的 `U_d`，移除 `U_d → U_a` 并加入 `U_a → U_d`（即使某 `DeleteThenCreate` 的 `B_d` 因清理后继扩散进入 `deferDestroy`，其同实例边仍保持 `B_d → B_a` 不反转）。
  4. **跨实例边一次性拆出与逐条防环回连**：
     - 找出所有起点 `d ∈ deferDestroy`、终点 `c` 为 `Op == apply` 且非同实例配对边的有向边 `d → c`，**一次性从邻接表中全部移除**并放入待处理切片；
     - 按 `(tier 升序, d.BlockID 字典序, d.DeposedKey 字典序, c.BlockID 字典序)` 排序；
     - 逐条检查当前邻接表中是否存在从 `d` 到 `c` 的有向路径 `d → ... → c`：若**不存在**（连 `c → d` 不会产生 `c → d → ... → c` 环），立即插入 `c → d`；否则恢复原边 `d → c`。

### 5. Pass 4 成环检测、两跳可达 DFS 传递约简与确定性编号

- **决策**：
  1. **Kahn 成环检测与确定性排序**：在内部节点集合上统计入度，使用按 `(BlockID, opOrder(Op), DeposedKey)`（其中 `apply < destroy < forget`）有序出队的最小堆/有序队列做 Kahn 拓扑剥离：
     - 若剥离数 `< len(nodes)`，收集剩余入度 `> 0` 的节点格式化为 `block_id#op`（带 `DeposedKey` 时含键或按 `(BlockID, Op)` 排序去重），通过 `ApplyGraphCycleError` 包装 `ErrGraphCycle` 返回；
     - 若全部剥离，得到的出队序列即为全局唯一确定的拓扑序，按该顺序为节点分配 `"1"`、`"2"`……作为 `ApplyNode.ID`。
  2. **两跳可达 DFS 传递约简**：对每个节点 `u`：
     - 用布尔切片 `visited`（长度 `V`，按节点下标寻址，零 map 分配）记录从 `u` 经 `≥ 2` 跳可达的节点；
     - 遍历 `u` 的每个一跳后继 `v ∈ Adj[u]`，再从 `v` 的后继 `w ∈ Adj[v]` 开始向下 DFS 标记 `visited`；
     - 过滤 `Adj[u]`，删去所有 `visited[w] == true` 的直连边 `u → w`；
     - 最终根据保留下来的入边生成每个 `ApplyNode.DependOn`（按前置节点 `ID` 数值升序排列）。
- **性能保障**：`V = 1000, E = 3000` 时，`O(V · (V + E))` 最多约 `4×10^6` 次整数切片访问，在 Go 中单次耗时约 1～3ms，远低于 35ms 预算。

### 6. Apply 异步任务流提交与 `iac_run` 更新

- **决策**：对齐 `PlanDispatcher.SubmitPlanFlow` 的 9 步边界，新增 `ApplyDispatcher.SubmitApplyFlow(kt, runID, bkBizID, nodes)`：
  - 新增枚举：`FlowIacApply = "iac_apply"`、`ActionIacApplyNode = "iac_apply_node"`、`TaskIacApply = "iac_apply"`（复用已有 `TaskManagementResIac`）。
  - 步骤 1：将 `nodes` 序列化写入 `iac_run.apply_graph`（`phase = apply_building`）。
  - 步骤 2（空图收口）：若 `len(nodes) == 0`（如全部实例为 `NoOp`），不建 `task_management` 与 `async_flow`，直接调用 `IacRun.Update` 将 `phase` 推进至 `enumor.RunPhaseSucceeded` 并清空 `apply_graph` 为 `[]`，返回空的 `ApplyFlowSubmitResult`。
  - 步骤 3～9（非空图）：创建 `task_management`（`Operations = [TaskIacApply]`）→ 分批创建 `task_detail`（携带 `ApplyTaskDetailParam{BlockID, Kind, Op, DeposedKey}`）→ 回写 `iac_run.apply_task_management_id` → `CreateCustomFlow`（`Name = FlowIacApply`、`IsInitState = true`，每节点一个 `ActionIacApplyNode` Task，携带 `ApplyNodeTaskParam`）→ 绑定 `task_management.flow_ids` 与 `task_detail` → 更新 `iac_run`（`apply_flow_id`、`phase = apply_running`、`apply_graph = []`）→ CAS 推 Flow 从 `init` 至 `pending`。
  - 中途失败：取消已建未启动的 `task_management`，更新 `iac_run` 为 `phase = failed` 并写入脱敏 `reason`。

## Risks / Trade-offs

- **[Risk] Pass 3 跨实例边若边拆边检查，前序未拆出的 `deferDestroy` 出边会造成假性可达而阻止合法翻转** → **Mitigation**：严格先一次性把 `deferDestroy` 的全部跨实例 `d → c` 出边从邻接表摘除，再按两档优先级逐条检测并立即回连；用 §9 的 7 实例综合用例和 §8.3 扩散用例锁死。
- **[Risk] 依赖反转（旧 `U ← V`、新 `V ← U`）且 `U=DBC, V=CBD` 时，若 Pass 2 连了 `V_d → U_d` 会在 Pass 3 形成 `V_a → V_d → U_d → V_a` 死环** → **Mitigation**：Pass 2 显式豁免 `Action(V) == CreateThenDelete && Action(U) == DeleteThenCreate` 时的本次 `V_d → U_d` 边，纳入 11 类组合矩阵单测（AC-304）。
- **[Risk] Pass 3 防环可达性检测在千节点稠密反转下重复分配切片** → **Mitigation**：复用预分配的 `[]int` BFS 队列与代次计数 `seenGen []int`（每次查询自增 `gen`，免清零数组），确保千节点压测远低于 35ms。

## Migration Plan

仅在 `enumor` 增加 3 个枚举常量并在 `orchestrator` 新增 `apply_*.go` 及扩展 `ObjectRecord` 可选字段，向后兼容已有 Plan 测试与客户端契约。回滚时移除新增文件与枚举分支即可。

## Open Questions

- Apply Flow 执行完成后的终态轮询与 `iac_run` 从 `apply_running` 收口到 `succeeded`/`failed`，按子需求划分归属下一子需求《Flow双模式调度与中断幂等恢复》。
