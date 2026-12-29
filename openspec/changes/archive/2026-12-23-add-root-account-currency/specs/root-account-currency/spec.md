## ADDED Requirements

### Requirement: 一级账号币种字段数据模型

系统 SHALL 在 `root_account` 表与 `RootAccountTable`、`BaseRootAccount` 核心模型中新增 `currency` 字段，类型为 `enumor.CurrencyCode`（字符串枚举，取值 `USD` / `CNY`），作为跨所有厂商的一级账号权威币种属性。该列 SHALL 为可空列以向后兼容旧版本，但新版本录入数据 MUST 非空且通过 `CurrencyCode.Validate()` 校验。

`root_account` 已有的 `extension` JSON 列 SHALL NOT 承载币种；币种 SHALL 与其它账单表（`bill_summary_root`、`bill_adjustment_item`、`bill_prepaid_item`）一致，作为一等 `currency` 列存储，以支持 `WHERE` 过滤、DAO 列描述符统一约束及 `CurrencyCode.Equal()` / `Validate()` 复用。

#### Scenario: 创建一级账号时落库币种
- **GIVEN** 录入请求携带合法币种 `CNY` 或 `USD`
- **WHEN** 创建一级账号并写入 `root_account`
- **THEN** `root_account.currency` 落库为该币种值，且 `InsertValidate` 通过非空与 `Validate()` 校验

#### Scenario: 币种枚举非法时被拒绝
- **WHEN** 创建或更新一级账号时传入非 `USD` / `CNY` 的币种值（如 `JPY`、`RMB` 之外的非法值）
- **THEN** 系统 SHALL 返回 `errf.InvalidParameter` 错误，拒绝写入

### Requirement: 一级账号币种录入必填与允许修改

系统 SHALL 在创建请求 `RootAccountCommonAddReq` 中要求 `currency` 必填（`validate:"required"` + `CurrencyCode.Validate()`），在更新请求 `RootAccountUpdateReq` 中支持 `currency` 修改（`validate:"omitempty"` + `Validate()`）。创建与更新接口均 SHALL 透传币种至 data-service 落库；列表与详情接口 SHALL 返回 `currency` 字段，并支持按 `currency` 过滤。

币种与 `site` 彻底解耦：服务端 MUST NOT 校验币种与站点的一致性，中国站可选 `USD`、国际站可选 `CNY`；`BaseRootAccount.DefaultCurrency()` SHALL 保留方法签名但 MUST NOT 再作为币种生成来源或缺失兜底。

#### Scenario: 中国站账号录入美元
- **GIVEN** 一级账号 `site` 为中国站
- **WHEN** 录入时选择 `USD`
- **THEN** 系统接受该币种并落库 `USD`，不按站点强制改写为 `CNY`

#### Scenario: 国际站账号录入人民币
- **GIVEN** 一级账号 `site` 为国际站
- **WHEN** 录入时选择 `CNY`
- **THEN** 系统接受该币种并落库 `CNY`，不按站点强制改写为 `USD`

#### Scenario: 创建一级账号未传币种被拒绝
- **WHEN** 创建请求未提供 `currency`
- **THEN** 系统 SHALL 返回 `errf.InvalidParameter` 错误，指明 `currency` 必填

#### Scenario: 修改已有一级账号币种生效
- **GIVEN** 某一级账号原币种为 `USD`
- **WHEN** 调用更新接口将 `currency` 改为 `CNY`
- **THEN** 系统 SHALL 更新 `root_account.currency` 为 `CNY`，随后详情、列表、汇总页展示及新增校验以 `CNY` 为准

#### Scenario: 列表与详情返回并支持按币种过滤
- **WHEN** 调用 `get_root_account` 或 `list_root_account`
- **THEN** 响应 SHALL 包含 `currency` 字段
- **AND** 当 `list_root_account` 的 filter 指定 `currency` 时，仅返回该币种的一级账号

### Requirement: 存量币种上线前一次性初始化

系统 SHALL 通过上线前一次性数据初始化为存量一级账号写入明确币种，不做任何按站点默认映射的自动回填，也不以 `DefaultCurrency()` 作为缺失兜底。初始化 SHALL 以业务提供的逐账号币种数据为准执行 UPDATE，并校验覆盖率 100%；对未提供币种的账号 MUST NOT 静默填充默认值，而 SHALL 输出告警清单。**存量币种必须在上线前 100% 补齐后方可上线**（Q-001），覆盖率未达 100% 时 MUST 阻断上线，不允许先上线后补录。

#### Scenario: 存量账号按明确数据初始化
- **GIVEN** 业务提供的存量币种数据明确指定每个一级账号的 `currency`
- **WHEN** 上线前执行一次性初始化
- **THEN** 各账号 `root_account.currency` 被写为指定值，且校验覆盖率为 100%

#### Scenario: 站点与真实结算币种不一致的存量账号
- **GIVEN** 某中国站存量账号实际以美元出账，初始化数据给出 `USD`
- **WHEN** 执行初始化
- **THEN** 系统 SHALL 写入 `USD`，不按中国站默认映射覆盖为 `CNY`

#### Scenario: 初始化数据存在缺失记录
- **GIVEN** 初始化数据未覆盖全部一级账号
- **WHEN** 执行初始化覆盖率校验
- **THEN** 系统 SHALL 输出缺失账号告警清单，MUST NOT 为缺失账号填入站点推导的默认币种
- **AND** SHALL 阻断上线，直至上线前 100% 补齐（Q-001）

### Requirement: 后台账单任务不得改写一级账号币种并在不一致时报错

后台账单拉取、日汇总、月汇总等任务 MUST NOT 自动改写 `root_account.currency`。`account-server` 在创建 `MainAccountControllerOption` / `SummaryDailyControllerOption` 时 SHALL 读取并传递一级账号的 `currency`，而非 `DefaultCurrency()`；`task-server` 的 `dailysummary` / `rootsummary` / `mainsummary` / `monthtask` SHALL 以该值为权威基准做展示与一致性比对。

当账单拉取或汇总产生的币种与一级账号录入币种不一致时，任务 SHALL 报错提示（含期望币种与实际币种），**阻断该账号后续账单汇总任务**（Q-002），交由人工核对并修正一级账号币种或排查账单，MUST NOT 自动覆盖一级账号币种；待人工处理、币种一致后该账号汇总任务方可恢复。

#### Scenario: 账单币种与录入币种一致
- **GIVEN** 某一级账号录入币种为 `CNY`，账单拉取/汇总产出币种为 `CNY`
- **WHEN** 后台任务执行币种一致性比对
- **THEN** 校验通过，一级账号币种保持不变

#### Scenario: 账单币种与录入币种不一致时报错、阻断且不回写
- **GIVEN** 某一级账号录入币种为 `USD`，账单拉取/汇总产出币种为 `CNY`
- **WHEN** 后台任务执行币种一致性比对
- **THEN** 任务 SHALL 返回含期望币种（`USD`）与实际币种（`CNY`）的错误提示
- **AND** SHALL 阻断该账号后续账单汇总任务（Q-002），直至人工处理、币种一致后恢复
- **AND** MUST NOT 改写 `root_account.currency`

#### Scenario: 人工纠正币种后汇总任务恢复
- **GIVEN** 某一级账号此前因币种不一致被阻断后续账单汇总任务
- **WHEN** 人工核对并修正一级账号币种或排查账单使币种一致
- **THEN** 该账号后续账单汇总任务 SHALL 恢复执行

#### Scenario: 人民币别名 RMB 与 CNY 等价不误报
- **GIVEN** 某一级账号录入币种为 `CNY`，账单币种为 `RMB`
- **WHEN** 执行币种一致性比对
- **THEN** 依据 `CurrencyCode.Equal()` 的 `RMB = CNY` 等价语义，视为一致，不报不匹配错误
