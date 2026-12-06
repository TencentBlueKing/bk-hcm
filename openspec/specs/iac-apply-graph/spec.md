# iac-apply-graph Specification

## Purpose

Apply 节点拆分、d_{run_id} 确定性键派生、历史残留 Deposed 销毁节点构建、Pass 1～4 四趟扫描建边、防环反转与两跳可达 DFS 传递约简。

## Requirements

### Requirement: ObjectRecord 旧依赖与定位元数据字段及 Apply 输入输出结构
`cmd/iac-server/logics/orchestrator` MUST 为 `ObjectRecord` 定义可选字段 `DependsOn []string`、`Plugin string`、`PluginInstanceID string`、`TypeName string` 与 `Identity json.RawMessage`（保留既有 `State`、`Private`），并定义 `ApplyBuildInput`（含 `RunID`、`PlanNodes`、`PlanRecords`、`State`）与 `ApplyNode`（含 `ID`、`BlockID`、`Kind`、`Op`、`DependOn`、`DeposedKey`、`Block`、`Prior`；其中 `Kind` 使用 `enumor.BlockKind`，`Op` 使用 `enumor.ApplyOp`，`Block` 引用 `*iacparser.Block`）。`BuildApplyGraph(kt *kit.Kit, in ApplyBuildInput) ([]ApplyNode, error)` MUST NOT 修改入参 `in` 中的切片或字典。

#### Scenario: 扩展字段兼容既有字面量与 JSON 序列化
- **WHEN** 构造携带 `DependsOn` 与定位三元组的 `ObjectRecord` 并执行 JSON 往返，同时编译仅指定 `State` 的既有测试
- **THEN** 编译通过且 `DependsOn`、`Plugin`、`PluginInstanceID`、`TypeName`、`Identity` 往返无损

### Requirement: Apply 节点拆分与 d_{run_id} 确定性键派生
`BuildApplyGraph` MUST 遍历 `in.PlanRecords` 按 `Action` 与 `DeposedKey` 拆分节点：
- `NoOp`：不生成节点；当全部记录均为 `NoOp` 且无历史残留 `Deposed` 时，MUST 返回非 `nil` 空切片 `[]ApplyNode{}` 且错误为 `nil`；
- `Create`、`Update`、`Read`、`Import`：生成单个 `Op == ApplyOpApply`、`DeposedKey == ""` 节点；
- `Delete`（`DeposedKey == ""`）：生成单个 `Op == ApplyOpDestroy`、`DeposedKey == ""` 节点，`Prior` 取对应 `PlanNode.Prior`；
- `Delete`（`DeposedKey != ""`，历史残留 `Deposed`）：生成独立 `Op == ApplyOpDestroy` 节点，沿用记录中的原 `DeposedKey`，`Block == nil`，`Prior` 从 `in.State[BlockID].Deposed[DeposedKey]` 读取；
- `Forget`：生成单个 `Op == ApplyOpForget`、`DeposedKey == ""` 节点；
- `DeleteThenCreate`：生成 `Op == ApplyOpDestroy` 与 `Op == ApplyOpApply` 两个节点，`DeposedKey` 均为空；
- `CreateThenDelete`：校验 `in.RunID` 非空且生成的 `"d_" + in.RunID` 匹配 `^d_[A-Za-z0-9_-]+$`，生成共享该 `DeposedKey` 的 `Op == ApplyOpApply` 与 `Op == ApplyOpDestroy` 两个节点；
- 声明 `lifecycle.destroy == false`（或 `PreventDestroy` 未触发拦截的合法配置）时，成图拆点与连边规则 MUST 保持不变。
当需要派生 `DeposedKey` 而 `in.RunID` 为空或含非法字符、非历史记录找不到对应 `PlanNode`、或历史残留 `Deposed` 记录在 `in.State` 中缺失对应 `ObjectRecord` 时，`BuildApplyGraph` MUST 返回可被 `errors.Is` 识别为 `ErrInvalidParam` 的脱敏错误。

#### Scenario: CBD 拆点与历史残留 Deposed 节点构建
- **WHEN** `run_id` 为 `"000001a9"`，`PlanRecords` 包含 `sg` 的 `CreateThenDelete` 记录及一条携带 `DeposedKey == "d_00000100"` 的 `tencentcloud_instance.old` `Delete` 记录（且 `State["tencentcloud_instance.old"].Deposed["d_00000100"]` 存在）
- **THEN** `sg` 拆出 `sg#apply` 与 `sg#destroy` 且 `DeposedKey` 均为 `"d_000001a9"`，同时生成 `tencentcloud_instance.old#destroy`（`Block == nil`、`DeposedKey == "d_00000100"`、`Prior` 指向该历史 `ObjectRecord`）

#### Scenario: 缺失 RunID 或缺失历史 Deposed 状态返回 ErrInvalidParam
- **WHEN** `CreateThenDelete` 记录在 `RunID == ""` 下建图，或历史 `Deposed` 记录的键在 `State` 中不存在
- **THEN** `BuildApplyGraph` 返回错误满足 `errors.Is(err, ErrInvalidParam)` 且不包含敏感状态字节

### Requirement: Pass 1 新依赖正向连边与 Pass 2 单向清理连边
`BuildApplyGraph` MUST 为每个实例计算 `NewDeps`（`Block.DependsOn`，孤儿与历史 `Deposed` 为空）、`OldDeps`（`Prior.DependsOn`，新建为空，历史 `Deposed` 取对应 `ObjectRecord.DependsOn`）与 `StateDeps`（`Prior != nil` 的资源取 `OldDeps`，`Prior == nil` 的新建资源或 `data`/`import` 取 `NewDeps`），并依次执行：
- **Pass 1**：若 `U ∈ NewDeps(V)` 且 `U#apply`、`V#apply` 均存在，连接 `U#apply → V#apply`；
- **Pass 2**（仅建单向清理边，自动去重平行边）：
  1. 本次替换（`DeleteThenCreate`、`CreateThenDelete`，不含历史 `Deposed`）同时含 `U#destroy` 与 `U#apply` 时，连接 `U#destroy → U#apply`；
  2. 对任意 `V#apply` 与 `U ∈ StateDeps(V)`，若 `U` 存在本次销毁 `U#destroy`，连接 `U#destroy → V#apply`；对历史残留 `Deposed` 节点 `U_hist#destroy`，仅在 `U ∈ OldDeps(V)` 且 `Action(V) == Update` 时连接 `U_hist#destroy → V#apply`；
  3. 若 `U ∈ OldDeps(V)`，存在对应清理节点时连接 `V#destroy → U#destroy`、`V#destroy → U#forget`、`V#forget → U#forget`（含历史 `Deposed`）；当 `V` 为本次 `CreateThenDelete` 且 `U` 为本次 `DeleteThenCreate` 时，MUST 跳过本次 `V#destroy → U#destroy`；
  4. 若 `U ∈ OldDeps(V)`、本次非历史残留 `V#destroy` 存在且 `Action(U) == Update`（`U` 仅有 `U#apply`），连接 `V#destroy → U#apply`；
  5. 当 `U ∈ OldDeps(V)`、`U ∉ NewDeps(V)` 且 `U`、`V` 均为 `Update` 时，MUST NOT 建立直接边。

#### Scenario: 依赖反转时豁免 CBD 到 DBC 的反向销毁边
- **WHEN** 旧依赖为 `U ∈ OldDeps(V)`、新依赖反转为 `V ∈ NewDeps(U)`，且 `Action(U) == DeleteThenCreate`、`Action(V) == CreateThenDelete`
- **THEN** Pass 2 跳过 `V#destroy → U#destroy`，整张图无环且满足 `U#destroy → V#apply`、`V#apply → U#apply` 与 `V#apply → V#destroy`

#### Scenario: 双 Update 解除依赖不建直接边
- **WHEN** `U ∈ OldDeps(V)` 且 `U ∉ NewDeps(V)`，且 `Action(U) == Update`、`Action(V) == Update`
- **THEN** `U#apply` 与 `V#apply` 之间不存在任何有向边

### Requirement: Pass 3 CBD 与解绑反转、清理后继扩散及两档防环回退
在 Pass 2 之后，`BuildApplyGraph` MUST 执行 Pass 3：
1. **初始种子 `initDefer`**：将所有属于本次 `CreateThenDelete` 的 `destroy` 节点、历史残留 `Deposed` 的 `destroy` 节点，以及被某个 `Action(V) == Update` 节点解绑（`d.BlockID ∈ OldDeps(V)` 且 `d.BlockID ∉ NewDeps(V)`）的 `destroy` 节点加入 `initDefer`；
2. **清理后继扩散**：从 `initDefer` 出发沿 Pass 2 的 `destroy → destroy` 边向后遍历，将所有可达 `destroy` 节点并入 `deferDestroy`；
3. **同实例边反转**：对 `deferDestroy` 中属于本次 `CreateThenDelete` 的节点，将 `U#destroy → U#apply` 翻转为 `U#apply → U#destroy`（`DeleteThenCreate` 保持 `U#destroy → U#apply`）；
4. **跨实例边一次性拆出与防环回连**：一次性移除 `deferDestroy` 中所有节点的跨实例 `d → c` 出边（`c` 为 `Op == apply`），按两档优先级排序——从 CBD 或历史 `Deposed` 种子可达的排在前档、仅因解绑可达的排在后档，同档内按 `(d.BlockID, d.DeposedKey, c.BlockID)` 字典序排列；逐条检查当前图是否存在 `d → ... → c` 路径：不存在则立即连 `c → d`，否则恢复 `d → c`。

#### Scenario: 清理后继扩散防止 CBD 与孤儿删除成环
- **WHEN** 开启 CBD 的实例 `A` 原依赖 `B`，本次删去孤儿 `B`（`Action(B) == Delete`）且 `A` 触发 `CreateThenDelete`
- **THEN** `B#destroy` 经清理边 `A#destroy → B#destroy` 扩散进入 `deferDestroy` 并翻转 `B#destroy → A#apply`，经修剪后得到无环顺序 `A#apply → A#destroy → B#destroy`

#### Scenario: 删中间层改直连无环翻转
- **WHEN** 原拓扑为 `U ← V ← W`，本次删去中间层 `V`（`Delete`），`U` 与 `W` 均为 `Update` 且 `W` 改为直接依赖 `U`（`U ∈ NewDeps(W)`）
- **THEN** 修剪后的执行顺序为 `U#apply → W#apply → V#destroy`

### Requirement: Pass 4 Kahn 成环检测、两跳可达 DFS 传递约简与确定性编号
在 Pass 3 之后，`BuildApplyGraph` MUST 执行 Pass 4：
1. 使用 Kahn 入度剥离检测环路；若剥离节点数小于总节点数，MUST 返回可被 `errors.Is` 识别为 `ErrGraphCycle` 的错误，且错误消息包含环上节点的 `(BlockID, Op)`；
2. 无环时，对每个节点 `u` 从其每个一跳直接后继 `v ∈ Adj[u]` 出发向下执行带 `visited` 去重的 DFS，若途经节点 `w`（即存在长度 `≥ 2` 的路径 `u → v → ... → w`）同时存在直连边 `u → w`，MUST 删除该冗余直连边；
3. 按确定性拓扑与字典序为所有节点分配从 `"1"` 开始的单调递增十进制序号 `ApplyNode.ID`（长度 `≤ 10`），并将保留的前置依赖映射为升序 `DependOn` 列表；相同输入多次调用 MUST 产出完全一致的节点顺序、序号与 `DependOn`。

#### Scenario: 7 实例综合场景 Pass 1～4 建边与传递约简
- **WHEN** 输入设计文档 §9 的 7 实例综合场景（`sg`、`web` 为 `CreateThenDelete`，`listener_new` 为 `Create`，`bind` 为从孤儿 `listener_old` 改绑到 `listener_new` 的 `Update`，`old_bind` 为孤儿 `Delete`，`data_zone` 为孤儿 `Forget`）
- **THEN** 产出 9 个节点、8 条有向边的 5 层无环 DAG，包含 `bind#apply → listener_old#destroy` 与 `bind#apply → web#destroy`，且 `sg#apply → sg#destroy`、`web#apply → sg#destroy`、`web#apply → web#destroy` 三条冗余直连边已被剪除

#### Scenario: 异常有向环被 Pass 4 Kahn 检测拦截
- **WHEN** Pass 4 Kahn 入度剥离面对含环邻接关系执行检测
- **THEN** 返回错误满足 `errors.Is(err, ErrGraphCycle)` 且文案包含环上节点的 `block_id` 与 `op`

### Requirement: 千节点 Apply 建图与传递约简性能
在 1,000 个节点、3,000 条边的稀疏有向无环图输入下，`BuildApplyGraph` 单次完整建图（含拆点、Pass 1～3 建边与反转、Pass 4 Kahn 成环检测与两跳可达 DFS 传递约简）P99 耗时 MUST 小于 35ms。

#### Scenario: 基准测试验证千节点耗时
- **WHEN** 使用 1,000 个节点、3,000 条边的稀疏输入运行 `BenchmarkBuildApplyGraph`
- **THEN** 单次平均与 P99 耗时均小于 35ms
