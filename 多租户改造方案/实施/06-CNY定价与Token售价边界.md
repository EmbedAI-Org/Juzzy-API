# 06 · CNY 定价与 Token 售价边界

> [首版范围与决策记录](../多租户改造设计方案.md)适用于本阶段。

对应总方案第 12 章第 6 阶段。目标：统一租户价格解析器收敛全局价格读取，全部价格输入与结果统一 CNY，实现 `model_token_price_policies` 售价上下限与全分支成交单价校验，分销跨来源统一售价，插件兼容校验，`SyncTopicTenantPricing` 多节点同步与落后节点回退。

上游依赖：阶段 05（模型上架/供应授权/访问决策）。

跨阶段衔接：本阶段只交付统一价格解析及发布校验；阶段 07 创建计费操作时，将本阶段解析结果一次性冻结为 `billing_operations.price_snapshot`，并固定 `pricing_evaluated_at = billing_operations.created_at`。同一 `operation_id` 的重试、恢复、补扣和内部差额退款不得重新解析价格；阶段 08 仅复制该快照，不改读最新价格。完整快照与序号契约见阶段 07「跨阶段快照与序号口径」。

## 1. 范围与目标

交付：统一租户价格解析器并收敛全局价格读取；表达式规范/内置目录/测试统一 CNY；价格结果/`PriceData`/`RelayInfo`/任务计费快照/表达式 quota 转换接 int64 strict 口径；`model_token_price_policies`、全计费模式与全分支成交单价校验、租户只读边界、分销跨来源统一售价、插件兼容校验、价格与约束快照；`SyncTopicTenantPricing` + 事务 revision + 落后节点回退。

## 2. 数据库

- `model_token_price_policies`：`model_name`、`price_item`、`min_price`、`max_price`、状态、`row_version`、时间；`(model_name, price_item)` 唯一。单价 CNY/百万 Token，有限、非负、最多 6 位小数的十进制，`0 <= min_price <= max_price`，`min_price=max_price` 固定售价，最低价 0 才允许免费；`row_version` 每次增 1 作乐观并发 + 指纹；只 Root 维护。
- `tenant_model_pricing`（阶段 06 补建并注册 AutoMigrate，阶段 05 只建了 `TenantModel`/`TenantModelSource`）：销售租户价格配置、版本、完整价格快照、发布时 Token 售价约束版本。
- 删除 `setting/operation_setting/payment_setting_old.go` 的 `Price`/`USDExchangeRate` 及通用美元换算入口；支付设置只存 CNY。

## 3. 后端实现

### 3.1 统一价格解析器（新增 `relay/helper/tenant_price.go` 或 `service/tenant_pricing.go`）

输入销售租户、模型、用户分组/实际使用分组、执行插件、最终映射模型、可选中心选择；输出完整 `PricingValues`/`PriceData`、有效表达式、usage schema、价格版本、Token 售价约束版本、`quota_per_unit` 快照、`pricing_evaluated_at` 及表达式实际需要的白名单请求上下文快照。

- 具智主站中心选择为空 = 自动调度用平台默认价；非空 = 指定中心用中心变体价（服务端校验授权）。最终供应方不是自动调度定价输入，最终结算不改用中心变体价。
- 价格页/预扣/任务提交/最终结算/表达式兼容校验全部走该解析器，不各自拼接继承规则。
- 纳入统一入口的现有读取：`GetModelPrice/GetModelRatio/GetModelRatioOrPrice/GetDefaultModelPriceMap/HasConfiguredModelRatio`、`GetGroupGroupRatio/GetGroupRatio`、`GetCompletionRatio/GetCompletionRatioInfo/GetCacheRatio/GetCreateCacheRatio/GetImageRatio/GetAudioRatio/GetAudioCompletionRatio`、`FormatMatchingModelName/HasModelBillingConfig/HasPriceOrRatioEntry`。归一化规则保持全局一致，配置结果按租户解析。
- `relay/helper/price.go` 只通过解析器在预扣前取得销售价 + 约束版本写 `RelayInfo`；同一操作内实际供应中心改变时终端销售价与约束快照不变。
- `pricing_evaluated_at` 固定为操作原始 `created_at`；`pkg/billingexpr` 的 `hour/minute/weekday/month/day` 改为从快照时间求值，预扣、结算、补扣、退款、迟到调整和恢复不得读取 `time.Now()` 产生另一价格分支。
- 编译时提取表达式实际引用的 `header` 键和 `param` 路径，只持久化这些白名单标量及必要计费标量；所有结算和恢复用其重建完整 `RequestInput`，而非只恢复 Usage。敏感请求头、认证秘密、提示词、图片和正文不得进入快照或日志。

### 3.2 售价边界与指纹（`model/model_token_price_policy.go`、`service/`）

- `price_item` 覆盖基础输入 `p`、输出 `c`、缓存 `cr`、`cc/cc1h/cc12h`、图片 `img/img_o/img_cr`、音频 `ai/ao` 等；任务插件 `unit=token` 的 `u("<field>")` 用 `task_token:<field>`。
- 校验针对所有计费模式：旧倍率换算 CNY/百万 Token，表达式按各计费项系数解析，阶梯/模态/模型倍率/分组倍率/请求倍率全计入最终成交单价；列出每个计费项所有可到达分支的最低/最高可能成交单价，无法静态证明有限且落界内不得发布。
- 具智默认价/租户覆盖价/供应商价格变体同一边界；越界/缺边界保存时明确错误（模型、计费项、实际价、允许区间），不截断/取整/替换默认价。
- 模型级 `token_price_policy_version` = 对当前有效边界行按 `price_item` 排序、对 `(model_name, price_item, min_price, max_price, status, row_version)` 规范化序列化（`min/max` 编码为恰好 6 位小数字符串，`row_version` 十进制整数）计算 SHA-256；不另存自增序号。
- 发布价格时检查全部分支；创建计费操作时再按本次命中分支复核实际成交单价；缺边界/越界在预扣与上游调用前拒绝。
- 边界变更：事务内固定顺序锁定约束与受影响价格/上架记录，重查默认价与全部租户价格；越界可拒绝整个变更或同事务停用受影响模型并保留价格，不自动改价。

### 3.3 分销统一售价（`service/`）

- 分销同一模型在所有获批供应方之间必须统一销售价；继承供应方价不一致时，root 先配租户级统一价或缩小获批来源到售价一致集合，否则不允许上架/新增授权。
- 统一售价持续校验：修改具智默认价/边界/供应表达式/租户售价/分组或请求倍率/插件/usage schema/渠道模型映射/来源状态/授权时，重校验所有受影响已上架模型；校验与变更在事务内通过相关定价/授权记录行锁或版本 CAS 串行化；冲突则阻止或同事务移除冲突来源/停用模型；提交后失效价格/目录/路由缓存，不保留「价格页唯一但路由多价」中间态。

### 3.4 任务价格（`service/task_billing.go`、`relay/relay_task.go`）

- 任务提交确定执行插件后，阶段 06 先把最终表达式、版本、usage schema、CNY 租户模型价、`quota_per_unit`、`pricing_evaluated_at` 和白名单 `header/param` 请求上下文写入 `TaskBillingContext`；`operation_id` 与计费操作由阶段 07 首次受理时创建，并冻结同一次解析结果，不能重新计算另一份价。
- 自动重试只进入兼容冻结表达式与 usage schema 的供应方，不切换插件重读另一份价；不兼容返回错误或留在原供应路径。任务完成、轮询恢复和崩溃恢复都把冻结请求上下文与最新 Usage 一起传给表达式求值。

### 3.5 多节点同步（`model/system_sync_task.go`）

- 缓存 key 含 `tenant_id`、模型、用户分组、实际使用分组、执行插件、最终映射模型、价格版本、约束版本、缓存 schema 版本；继承具智配置时含全局配置版本。
- 新增 `SyncTopicTenantPricing`；租户价格/边界/供应表达式/来源变更用事务内 `bumpSyncTopic` 原子提交；具智默认价/边界/全局模型配置变更同时失效相关租户继承缓存。
- 节点落后 revision 直接读库跳过旧缓存，不用过期价建新操作；已冻结快照操作不受刷新影响。
- 路由来源/目录/价格可分 topic，但同一配置提交后的版本必须被解析器统一识别。

## 4. 前端实现

- 定价页（`web/src/routes/_authenticated/system-settings/billing/`、`web/src/features/system-settings/billing/`）：租户只读 Token 售价边界、在区间内定价；Root 维护边界与各租户价格。
- 模型定价编辑器：展示 CNY/百万 Token 单价、边界、跨来源统一售价校验结果。
- 具智主站 `/api/pricing` 展示「自动调度平台默认价 + 可见指定中心变体价」；分销只返回统一销售价不暴露供应方。
- 金额展示复用 `@/lib/format`、`@/lib/currency`，语言走 `toIntlLocale`；7 份 locale 同步。

## 5. 设计思路与边界

- `QuotaPerUnit=500000` 固定为 `1 CNY = 500000 quota`，无修改入口；仍在每个操作冻结该字段，仅为审计/防御。
- Token 表达式系数 = CNY/百万 Token；任务表达式返回任务应收 CNY；按次直接填 CNY；倍率无量纲；插件 usage schema 数值仍是用量。
- 现有美元内置价不混入新项目，初始化只加载审核过的 CNY 表达式，运行时不做汇率换算。
- 售价边界约束的是客户最终 CNY/百万 Token 单价，不是请求总价、也不只是基础系数；只规范 Token 单价，不误套到按次/时长/张数等其他维度。
- 分销来源继承价不一致时的「统一售价」是硬约束，否则 `/api/pricing` 无法在不暴露供应方时给出唯一价。

## 6. 验证与验收

对应总方案第 6 阶段「完成验收」：

- [ ] 租户独立售价：同模型两租户不同 CNY 价，价格页与计费解析一致。
- [ ] 售价上下限：等于下限/上限可发布，低于/高于/非法/缺边界拒绝，不自动改价。
- [ ] 不能绕过边界：不同阶梯、输入/输出/缓存/图片/音频、任务 Token、分组与请求倍率最终成交单价都不越界。
- [ ] 改边界与改价冲突：并发修改不能绕过校验，越界拒绝或同事务停用受影响模型。
- [ ] 版本一致：任一边界变化 `row_version` 递增、模型级指纹改变，不同节点同配置同指纹。
- [ ] 缓存与快照：落后节点不用旧缓存放行新操作；改价后旧操作保留原价格与约束快照；预扣、结算和恢复跨小时/跨日仍使用同一 `pricing_evaluated_at`，任务恢复能重放表达式引用的白名单 `header/param` 分支且不保存秘密或正文。
- [ ] 主站价格选择：自动调度用平台默认价、指定中心用变体价；重试换中心仍按默认价结算不补退价差；无默认价不能自动调度。

## 7. 测试用例与自动化验证

### 后端（Go）

`service/tenant_pricing_test.go`（新）：
- `TestUnifiedResolverOutput`：表驱动（销售租户、模型、分组、插件、中心选择）断言 `PricingValues`/`PriceData`/约束版本/`quota_per_unit`。
- `TestDistributorUnifiedPrice`：多来源继承价不一致 → 无租户统一价拒绝上架/新增授权；配统一价后通过。

`model/model_token_price_policy_test.go`（新）：
- `TestPriceBoundValidation`：表驱动覆盖等于边界/越界/负数/非有限/`min>max`/缺独立计费项边界/`min=0` 免费/`min>0` 显式 0 拒绝。
- `TestPolicyFingerprintDeterministic`：同集合不同节点同 SHA-256；改 `row_version`/边界/增删行指纹改变；`0.1`/`0.10`/`0.100` 归一为 `"0.100000"`。

`relay/helper/price_test.go`（扩展）：
- `TestPriceReadViaResolver`：relay 不直接读全局单例；`GetModelPrice/GetGroupRatio/GetCompletionRatio` 等统一入口。

`model/system_sync_task_test.go`（新/扩展）：
- `TestTenantPricingRevisionFallback`：落后节点不用旧缓存，直接读库；追平后价格页与路由同版本。

`service/tenant_pricing_test.go` / 现有任务计费测试：
- `TestFrozenExpressionEvaluationContext`：同一快照跨小时、跨日、补扣、退款及任务恢复均命中相同时间分支；`header/param` 白名单分支在只带 Usage 的完成求值之外完整恢复，敏感上下文不落快照。

### 并发/故障

- 两节点并发改边界与租户价格：行锁/CAS 串行化，不出现越界放行；改价与 `SyncTopicTenantPricing` 同事务，缓存失效不残留中间态。

### 命令

```bash
go test ./relay/helper ./relay ./model ./service ./pkg/billingexpr
make build-web && GOWORK=off go test ./...
cd web && bun check -b && bun run lint && bun run i18n:sync && bun run build
```

### 端到端

对应总方案 13.3 第 7/12 条（定价与售价边界、CNY 全链路）。

## 8. 实现明细（规格 → 实现，可直接编码）

> **规则/文档同步（阶段 06 编码前必须）**：本阶段把全部价格改为 CNY，需同步两处现有规则/文档——`.agents/rules/billing.md:7` 的「内置价格用 USD/百万 Token」已改为「CNY/百万 Token」；`pkg/billingexpr/expr.md` 的 USD 口径（第 15、109、134、171、194、227、237、384、410、487 行）需改为「Token 系数 CNY/百万 Token、`fixed()` 与任务表达式输出为 CNY、旧倍率按 CNY 转换、不再保留运行时美元汇率换算」。

### 8.1 数据库（`model/` + `AutoMigrate`）

`model/model_token_price_policy.go`：

```go
type ModelTokenPricePolicy struct {
    Id         int64  `json:"id" gorm:"primaryKey"`
    ModelName  string `json:"model_name" gorm:"type:varchar(128);not null;uniqueIndex:ux_model_price_item,priority:1"`
    PriceItem  string `json:"price_item" gorm:"type:varchar(160);not null;uniqueIndex:ux_model_price_item,priority:2"` // p/c/cr/cc/cc1h/cc12h/img/img_o/img_cr/ai/ao/task_token:<field>（完整计费项 ≤ 160：`task_token:` 前缀 11 字符 + 插件字段名 ≤ 117，插件元数据校验单独限制字段名长度）
    MinPrice   string `json:"min_price" gorm:"type:varchar(16);not null"` // 恰好 6 位小数的非负十进制字符串
    MaxPrice   string `json:"max_price" gorm:"type:varchar(16);not null"`
    Status     string `json:"status" gorm:"type:varchar(16);not null"`
    RowVersion int64  `json:"row_version" gorm:"not null;default:1"`
    CreatedAt  int64  `json:"created_at" gorm:"autoCreateTime;column:created_at"`
    UpdatedAt  int64  `json:"updated_at" gorm:"autoUpdateTime;column:updated_at"`
}
```

- 单价 CNY/百万 Token，最多 6 位小数，`0 <= min <= max`，`min=max` 固定售价，最低价 0 才允许免费；存储用 6 位小数字符串避免二进制浮点误差。

`model/tenant_model_pricing.go`（阶段 05 只建了 `TenantModel/TenantModelSource`，**本阶段补全 `TenantModelPricing` 并注册 AutoMigrate**）：

```go
type TenantModelPricing struct {
    Id                  int64  `json:"id" gorm:"primaryKey"`
    TenantId            int64  `json:"tenant_id" gorm:"not null;uniqueIndex:ux_tenant_model_price,priority:1"`
    ModelName           string `json:"model_name" gorm:"type:varchar(128);not null;uniqueIndex:ux_tenant_model_price,priority:2"`
    PriceConfig         string `json:"price_config" gorm:"type:text"`          // 销售租户价格配置（表达式/倍率）
    PriceSnapshot       string `json:"price_snapshot" gorm:"type:text"`        // 完整有效价格快照
    ConstraintVersion   string `json:"constraint_version" gorm:"type:varchar(64)"` // 发布时 Token 售价约束版本指纹
    Version             int64  `json:"version" gorm:"not null;default:1"`
    CreatedAt           int64  `json:"created_at" gorm:"autoCreateTime;column:created_at"`
    UpdatedAt           int64  `json:"updated_at" gorm:"autoUpdateTime;column:updated_at"`
}
```

### 8.2 统一租户价格解析器（新 `service/tenant_pricing.go`）

```go
func ResolveTenantPrice(ctx context.Context, req TenantPriceRequest) (*PriceData, PricingValues, error)
// 输入：销售租户、模型、用户分组/实际使用分组、执行插件、最终映射模型、可选中心选择
// 输出：完整 PriceData/PricingValues、有效表达式、usage schema、价格版本、Token 售价约束版本、quota_per_unit、pricing_evaluated_at 与白名单请求上下文快照
```

- 具智主站中心选择为空 = 自动调度用平台默认价；非空 = 指定中心用中心变体价（服务端校验授权）。最终供应方不是自动调度定价输入，最终结算不改用中心变体价。
- 收敛现有全局读取入口（`setting/ratio_setting/` 的 `GetModelPrice/GetModelRatio/GetModelRatioOrPrice/GetDefaultModelPriceMap/HasConfiguredModelRatio`、`GetGroupGroupRatio/GetGroupRatio`、`GetCompletionRatio/GetCompletionRatioInfo/GetCacheRatio/GetCreateCacheRatio/GetImageRatio/GetAudioRatio/GetAudioCompletionRatio`、`FormatMatchingModelName/HasModelBillingConfig/HasPriceOrRatioEntry`），归一化规则保持全局一致、配置结果按租户解析。
- `relay/helper/price.go` 的 `ModelPriceHelper`/`modelPriceHelperTiered` 只通过 `ResolveTenantPrice` 在预扣前取销售价 + 约束版本写 `RelayInfo`，不再直接读全局单例。

### 8.3 售价上下限与指纹（`model/model_token_price_policy.go` + `service/tenant_pricing.go`）

- 校验针对所有计费模式：旧倍率换算 CNY/百万 Token，表达式按各计费项系数解析，阶梯/模态/模型倍率/分组倍率/请求倍率全计入最终成交单价；列出每个计费项所有可到达分支的最低/最高可能成交单价，无法静态证明有限且落界内不得发布。
- 模型级 `token_price_policy_version` = 对当前有效边界行按 `price_item` 排序，对 `(model_name, price_item, min_price, max_price, status, row_version)` 规范序列化（`min/max` 编码为恰好 6 位小数字符串、`row_version` 十进制整数）计算 SHA-256；不另存自增序号。
- 发布价格时检查全部分支；创建计费操作时按本次命中分支复核实际成交单价；缺边界/越界在预扣与上游调用前拒绝。

### 8.4 分销统一售价与插件兼容（`service/tenant_pricing.go`）

- 分销同一模型在所有获批供应方之间必须统一销售价；继承供应方价不一致时，root 先配租户级统一价或缩小获批来源到售价一致集合，否则不允许上架/新增授权。
- 统一售价持续校验：修改具智默认价/边界/供应表达式/租户售价/分组或请求倍率/插件/usage schema/渠道模型映射/来源状态/授权时，重校验受影响已上架模型；校验与变更在事务内通过定价/授权记录行锁或版本 CAS 串行化；冲突阻止或同事务移除冲突来源/停用模型；提交后失效价格/目录/路由缓存。

### 8.5 任务价格（`service/task_billing.go`、`relay/relay_task.go`）

- 任务提交确定执行插件后，阶段 06 先把最终表达式、版本、usage schema、CNY 租户模型价、`quota_per_unit`、`pricing_evaluated_at` 和白名单 `header/param` 请求上下文写入 `TaskBillingContext`；`operation_id` 与计费操作由阶段 07 首次受理时创建，并冻结同一次解析结果。自动重试只进入兼容冻结表达式与 usage schema 的供应方，不切换插件重读另一份价；完成与恢复同时恢复请求上下文和 Usage。

### 8.6 多节点同步（`model/system_sync_task.go`）

- 新增 `SyncTopicTenantPricing`（沿用 `bumpSyncTopic`）；租户价格/边界/供应表达式/来源变更用事务内 `bumpSyncTopic` 原子提交；具智默认价/边界/全局模型配置变更同时失效相关租户继承缓存。
- 缓存 key 含 `tenant_id`、模型、用户分组、实际使用分组、执行插件、最终映射模型、价格版本、约束版本、缓存 schema 版本；继承具智配置时含全局配置版本。
- 节点落后 revision 直接读库跳过旧缓存，不用过期价建新操作；已冻结快照操作不受刷新影响。

### 8.7 现有代码迁移图

| 文件 | 改动 |
| --- | --- |
| 新增 `model/model_token_price_policy.go`、`service/tenant_pricing.go` | 边界表 + 统一解析器 |
| `model/main.go` | AutoMigrate 追加 `ModelTokenPricePolicy`、`TenantModelPricing` |
| `types/price_data.go` | `PriceData.Quota/QuotaToPreConsume` 等 quota/预扣/实扣字段改 `int64`；CNY 单价与表达式系数用受控十进制（`decimal`/6 位小数字符串）、倍率无量纲；只有换算成 quota 后才进 int64 strict 边界（阶段 06 认领；阶段 01 只改了 `common/quota_math.go` 与 user/token，未覆盖 `types/price_data.go`） |
| `setting/ratio_setting/*.go` | 全局读取函数保留为解析器的具智默认配置与继承回退，relay 不再直接调用 |
| `relay/helper/price.go` | `ModelPriceHelper`/`modelPriceHelperTiered` 改走 `ResolveTenantPrice` |
| `model/system_sync_task.go` | 新增 `SyncTopicTenantPricing` |
| `pkg/billingexpr/*`、`setting/billing_setting/builtin_billing.go` | 表达式系数 CNY/百万 Token，任务表达式返回任务应收 CNY；时间函数接收冻结的 `pricing_evaluated_at`，请求上下文按表达式引用白名单快照化；删 `payment_setting_old.go` 的 `Price`/`USDExchangeRate` |

### 8.8 测试补充（`testify`）

`service/tenant_pricing_test.go`：`TestUnifiedResolverOutput`（表驱动断言 `PriceData`/`PricingValues`/约束版本/`quota_per_unit`）、`TestDistributorUnifiedPrice`（多来源继承价不一致 → 无租户统一价拒绝上架/新增授权）。
`model/model_token_price_policy_test.go`：`TestPriceBoundValidation`（等于边界/越界/负数/非有限/`min>max`/缺独立计费项/`min=0` 免费/`min>0` 显式 0 拒绝）、`TestPolicyFingerprintDeterministic`（同集合不同节点同 SHA-256，`0.1/0.10/0.100` 归一 `"0.100000"`）。
`relay/helper/price_test.go`：`TestPriceReadViaResolver`（relay 不直接读全局单例）、`TestCnyExpressionRegression`（分别用普通 Token、固定按次 `fixed()`、任务 Token 表达式验证 CNY 数值，确保不是只改文档单位、计算结果仍按美元口径）。
`model/system_sync_task_test.go`：`TestTenantPricingRevisionFallback`（落后节点不用旧缓存、直接读库，追平后价格页与路由同版本）。
并发：两节点并发改边界与租户价格，行锁/CAS 串行化，不越界放行。
