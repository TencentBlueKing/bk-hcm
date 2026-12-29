## Context

一级账号（`root_account`）表结构与 `BaseRootAccount` 核心模型当前均无币种字段（`pkg/dal/table/account-set/root_account.go`、`pkg/api/core/account-set/root_account.go`）。系统里「一级账号币种」实际是三股动态来源叠加的结果：

1. **站点推导的默认值**：`BaseRootAccount.DefaultCurrency()`（`pkg/api/core/account-set/root_account.go:44-49`）按 `site == china` 返回 `CNY`、否则 `USD`。它通过 `BillManager.syncTenantMainControllers`（`cmd/account-server/logics/bill/manager.go:196`）注入 `MainAccountControllerOption.DefaultCurrency`，再沿 `mainaccount_controller.go` → `puller/daily/daily.go:124`（`bill_daily_task.Currency`）→ `summarydaily_controller.go` → `dailysummary.go:143`（日汇总初值）传递。
2. **云厂商账单原始币种**：各 `dailypull` 从账单文件解析币种（AWS `line_item_currency_code`、Azure `BillingCurrency`、GCP `Currency`、华为 `resp.Currency`、Zenlayer CSV 第 4 列），拉取完成后写回 `bill_daily_task.Currency`，并在日汇总 `dailysummary.go:163` 用非空 `item.Currency` 覆盖 `DefaultCurrency`。
3. **汇总任务兜底 USD**：`rootsummary.go:81`、`mainsummary.go:330`、`monthtask.go:342` 均以 `enumor.CurrencyUSD` 为初值，再用下游汇总记录的 `Currency` 覆盖，最终落到 `bill_summary_root.currency`。

展示与校验都消费这份动态值：账单汇总页币种列（`use-columns.tsx` 的 `field: 'currency'`）取自 `root_account_summarys/list` 的 `currency`；调账创建 `CreateBillAdjustmentItem` 用 `buildSummaryRootListReq` 查该一级账号 `currency != ""` 的最新 `bill_summary_root` 记录做比对；预付费同步 `ValidatePrepaidCurrency` 与月汇总 `getAdjustmentSummary` 同样依赖汇总记录币种。

产品经多轮澄清（2026-12-22 与 2026-12-23）确定最终口径：币种以一级账号录入值为唯一权威来源，与站点解耦、允许修改；存量币种上线前一次性提供数据初始化，不做任何按站点默认映射；后台任务不得改写币种，账单币种与录入币种不一致时报错；展示与校验基准统一改为一级账号币种。本变更跨 Access / Service / Resource 三层与 MySQL，并需要内外部版一并生效（二者共用同一套代码）。

## Goals / Non-Goals

**Goals:**

- `root_account` 增加 `currency` 列，录入必填、允许修改、列表与详情返回，枚举复用 `enumor.CurrencyCode`（`USD`/`CNY`）。
- 币种与站点彻底解耦，录入值即权威，站点推导 `DefaultCurrency()` 退出币种生成与兜底职责。
- 存量币种上线前一次性初始化，不按站点默认映射；上线前必须 100% 补齐，缺失不允许上线（Q-001）。
- 账单汇总页展示与调账/预付费/月汇总三类校验统一以一级账号币种为基准，沿用 `RMB = CNY` 等价规则。
- 后台账单任务不改写一级账号币种，账单币种与录入币种不一致时报错提示。
- 币种修改后新币种生效，历史账单与已确认调账不回溯。

**Non-Goals:**

- 不改账单明细、各级账单汇总的计算口径、导出、OBS 财务侧推送的币种来源与换算逻辑。
- 不改「美元转人民币」勾选换算、汇率同步（Jarvis）逻辑。
- 不扩展币种枚举（保持 `USD`/`CNY`）。
- 不做历史账单与已确认调账的币种回溯重算。
- 不含前端改动（归需求 1069995598141050939 前端部分）。

## Decisions

### 决策一：币种作为 `root_account` 的独立列，而非塞进 `extension`

`root_account` 已有 `extension` JSON 列承载各厂商差异字段，但币种是跨所有厂商、参与查询过滤与校验基准的通用属性。

**选择独立列 `currency`**：与 `bill_summary_root.currency`、`bill_adjustment_item.currency`、`bill_prepaid_item.currency` 保持同一存储形态，可直接复用 `enumor.CurrencyCode`、`Equal()` 与 `Validate()`，支持在 `list` 的 filter 中按 `currency` 过滤，并让 DDL 对旧版本透明（可空列，向后兼容）。

**否决 extension 的理由**：JSON 内字段无法直接进 `WHERE` 过滤、无法被 DAO 列描述符统一约束，且它与其它账单表的一等 `currency` 列不对称，会迫使所有校验点写一套 JSON 提取逻辑。

### 决策二：币种取值复用 `enumor.CurrencyCode`，不新增 bool 或整型枚举

需求枚举为「美元、人民币」。复用现有 `CurrencyCode string`（`USD`/`CNY`），而非引入 `bool`（如 `is_rmb`）或 `0/1` 整型枚举。

**理由**：全链路币种字段（账单汇总、调账、预付费、汇率、OBS、前端 `CURRENCY_MAP` / `BILLS_CURRENCY`）均为字符串货币代码，云厂商账单原始币种亦为字符串，汇率配置 `fromCurrency` 已含 `EUR` 具备扩展性。bool / 整型枚举无法与 `Validate()` / `Equal()` 对接，且每个校验点都要额外维护编码映射，丢失货币代码语义。

### 决策三：录入与修改接口均开放 `currency`，与站点无联动

- 创建请求 `RootAccountCommonAddReq` 增加 `Currency enumor.CurrencyCode` 且 `validate:"required"`；
- 更新请求 `RootAccountUpdateReq` 增加 `Currency enumor.CurrencyCode` 且 `validate:"omitempty"`，允许纠正填错；
- 服务端不校验币种与 `site` 的一致性，中国站可选 `USD`、国际站可选 `CNY`。

**理由**：产品确认「以录入为准吧，如果不一致就报错」「用户肯定能改吧，不然写错了咋整」。站点推导 `DefaultCurrency()` 仅是历史兜底，并非业务约束，中国站账号实际以美元出账的场景客观存在（云厂商账单币种决定真实币种，站点不必然等于结算币种）。保留 `DefaultCurrency()` 方法本身（避免波及既有调用方），但将其从币种生成与兜底链路中摘除。

### 决策四：存量币种通过上线前一次性数据初始化，不写自动回填规则

上线前由业务/产品一次性提供逐账号的明确币种数据，通过运维数据脚本（一次性 UPDATE）写入 `root_account.currency`。系统不提供「中国站→CNY、国际站→USD」的自动回填，也不以 `DefaultCurrency()` 作为缺失兜底。

**理由**：产品明确「不用，上 Line 前给一次存量数据就行了，不用给这种默认映射」。存量账号的站点与真实结算币种可能不一致，自动映射会引入错误币种且事后难以察觉；一次性明确数据由业务负责，准确性可控。

**缺失处理（Q-001 已确认：上线前补齐）**：初始化数据中未提供币种的账号，不静默填默认值，输出告警与缺失清单；必须在上线前 100% 补齐后方可上线，不允许先上线后补录。

### 决策五：校验基准从「最新汇总记录」改为「一级账号币种」

三处校验的基准来源统一替换：

| 位置 | 变更前 | 变更后 |
|---|---|---|
| `CreateBillAdjustmentItem`（`bill_adjustment.go:68-77,123-141`） | `buildSummaryRootListReq` 查最新 `bill_summary_root.currency`，无记录则报 `summary root not found` | 读一级账号 `currency`；不再依赖汇总记录存在；落库币种取一级账号币种 |
| `ValidatePrepaidCurrency`（`prepaiditem.go:341-348`，经 `billprepaid/mapping.go` / `sync.go` 调用） | 与所属 summary root 币种比对 | 与所属一级账号 `currency` 比对，沿用 `Equal()` |
| `getAdjustmentSummary`（`mainsummary.go:423-425`） | 与汇总币种 `currency` 比对 | 与一级账号 `currency` 比对 |

保留 `CurrencyCode.Equal()` 的 `RMB = CNY` 等价语义，调账接口历史提交值 `RMB` 继续兼容，不破坏调用方。

### 决策六：后台任务不改写币种，不一致时报错

展示链路（`rootsummary.go` 等）与日/月汇总任务的币种不再由 `DefaultCurrency` 或明细币种改写 `root_account.currency`；`bill_summary_root.currency` 等汇总记录的币种为保证历史行为可继续由账单流程生成，但汇总页展示与校验以一级账号币种为准。当账单拉取/汇总产生的币种与一级账号录入币种不一致时，任务报错提示（含期望币种与实际币种），**阻断该账号后续账单汇总任务**（Q-002 已确认），交由人工核对并修正一级账号币种或排查账单，不自动覆盖；待人工处理、币种一致后该账号汇总任务方可恢复。

**微服务交互**：`account-server` 在创建 `MainAccountControllerOption` / `SummaryDailyControllerOption` 时不再只传 `DefaultCurrency`，而是传一级账号的 `currency`（读取自 `root_account`）；`task-server` 的 `dailysummary` / `rootsummary` / `mainsummary` / `monthtask` 以该值为权威基准做展示与一致性比对。

```mermaid
flowchart LR
  RA[(root_account.currency)] -->|读一级账号币种| AS[account-server]
  AS -->|option 传 currency| TS[task-server 汇总/拉取任务]
  AS -->|基准比对| ADJ[调账创建]
  AS -->|基准比对| PRE[预付费同步]
  TS -->|基准比对| MS[月汇总调账校验]
  TS -->|展示取币种| SR[bill_summary_root / 汇总页]
  TS -.->|账单币种不一致则报错、阻断该账号后续汇总任务、不回写| RA
```

## Risks / Trade-offs

**[存量初始化数据缺失]** → 若上线前提供的存量数据未覆盖全部一级账号，缺失账号无币种，影响展示与校验。缓解：初始化脚本执行后校验覆盖率必须 = 100%，缺失项告警并**阻断上线，必须上线前补齐**（Q-001 已确认，不允许先上线后补录）。

**[录入币种与云厂商实际出账币种不一致]** → 如中国站账号录入 `USD` 但实际出账 `CNY`，账单拉取/汇总时会触发不一致报错并**阻断该账号后续账单汇总任务**（Q-002 已确认），需人工核对并修正一级账号币种或排查账单后恢复。这是「以录入为准」的预期行为，报错信息须含期望与实际币种以便定位。

**[币种修改导致新旧校验口径切换]** → 修改后新币种立即生效，但历史账单与已确认调账记录仍保留原币种，不回溯。已确认调账后续参与月汇总时按新币种校验可能出现不一致报错，需人工确认（符合需求「不回溯历史」的既定口径）。

**[回滚]** → 新增 `currency` 为可空列，代码回滚后旧版本忽略该列，DDL 无需回滚；但回滚后展示与校验退回旧的动态币种口径，会重现「拉取完成前币种错误」的问题。存量初始化数据本身不回滚。

**[内外部版一致性]** → 本仓库内外部版共用实现，一次改动两版生效；若存在外部版独立的账号录入入口页面，需前端同期适配（见前端需求范围）。

## Migration Plan

1. **执行 DDL**：`root_account` 新增 `currency` 可空列 `varchar`；对旧版本透明，可先行。
2. **执行存量一次性初始化**：按业务提供的逐账号币种数据 UPDATE 写入，校验覆盖率 100%，缺失项告警并**上线前补齐**（Q-001）；覆盖率未达 100% 则阻断上线。须在新版本服务上线前完成。
3. **发布后端**：account-server、data-service、task-server 同批发布，确保展示与校验基准一致切换。
4. **发布前端**：录入/编辑币种下拉、列表币种列、调账弹窗币种自动带出只读，与后端同批或紧随上线。
5. **验证**：抽查拉取完成前汇总页币种与账号配置一致、调账/预付费/月汇总币种一致性校验的正反例、币种修改生效、账单币种不一致报错并**阻断该账号后续汇总任务**（Q-002）。

**回滚**：代码按服务回滚，DDL 不回滚；存量初始化数据保留。

## Resolved Questions

- **Q-001（已确认，2026-12-24）**：上线前提供的存量数据中若存在币种缺失记录，**必须上线前 100% 补齐**后才能上线，不允许先上线后补录（产品确认）。
- **Q-002（已确认，2026-12-24）**：账单拉取/汇总时检测到账单币种与一级账号录入币种不一致，**阻断该账号后续账单汇总任务**，待人工核对并修正后恢复（产品确认）。
