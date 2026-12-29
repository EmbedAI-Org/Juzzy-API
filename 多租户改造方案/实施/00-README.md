# 多租户改造 · 分阶段实施文档索引

> **首版现行规则**：租户按网址路径识别，不要求域名，见总方案「租户识别：路径方式」。本文中的域名、Host、换域条款保留备用，冲突时以该节为准。

> [首版范围与决策记录](../多租户改造设计方案.md)适用于本阶段。

本目录是《多租户改造设计方案》第 12 章「分阶段实施」1–9 阶段的落地规格。每份文档自包含、按依赖顺序实施；公共约定与不变量只在这里写一次，各阶段文档引用本文件。

> 总方案见 `../多租户改造设计方案.md`。第 11 阶段（个人实名/企业认证）为后续扩展、可后置；[第 10 阶段（整体验收/分版本发布）](./10-整体验收与分版本发布.md) 是第 8/9 阶段正式发布前的必做门禁，包含确认发布版本、自动化检查、数据库检查、交易版/结算版业务走查和发布签字。

## 阶段依赖图

```
01 核心租户基础与初始化（schema、版本门禁、quota int64、platform/平台受益人/默认规则、`/setup` 初始 Root）
   │
   ├─▶ 02 域名、认证与租户化权限（TenantResolver、租户会话/凭证、Casbin 租户作用域）
   │
   ├─▶ 03 租户管理与管理端（Root 租户 CRUD、Owner 邀请、逐路由 AdminAuth 改造、前端菜单 capability）
   │
   ├─▶ 04 租户业务资源、支付与日志隔离（wallet_funding_lots、补偿、预付兑换、邀请关系、日志）
   │
   ├─▶ 05 模型、渠道、路由与用量统计（tenant_models/sources、listed/hidden/delisted、渠道、quota_data/perf_metrics）
   │
   ├─▶ 06 CNY 定价与 Token 售价边界（统一价格解析器、售价上下限、SyncTopicTenantPricing）
   │
   ├─▶ 07 数据库资金与计费操作（DB 权威预扣、billing_operations、状态机、失败退款、恢复）
   │
   ├─▶ 08 收入、分成与账本恢复（revenue_events/shares、outbox、结算规则冻结、micro_minor 分账）
   │
   └─▶ 09 结算批次、运营报表与付款（settlement_batches、结转、线下付款、运营报表）
```

进入顺序硬约束（总方案第 12 章末尾）：认证与资源隔离先于管理页面；资金来源批次先于充值与补偿入账；模型访问与路由决策先于统一价格；定价先于真实计费；计费资金与收入账本先于结算报表。第 8 阶段及交易版整体验收通过前不开放生产计费。

## 实施跟踪表

状态图例：`☐` 未开始 · `◐` 进行中 · `☑` 已完成。每个阶段文档的「验证与验收」节内含该阶段的逐条勾选清单，本表用于总览与阶段间门禁跟踪。

| 阶段 | 交付范围（摘要） | 上游依赖 | 验收项 | 状态 | 负责人 | 完成日期 | 备注 |
| --- | --- | --- | --- | --- | --- | --- | --- |
| [01 核心租户基础与初始化](./01-核心租户基础与初始化.md) | schema、版本门禁、quota int64、platform/平台受益人/默认规则、`/setup` 初始 Root | 无 | 5 | ☐ | | | 三库矩阵 + 幂等安装 |
| [02 域名、认证与租户化权限](./02-域名认证与租户化权限.md) | TenantResolver、CORS/WebSocket、租户会话/凭证、Casbin 租户作用域、停用/注销、换域转移 | 01 | 9 | ☐ | | | |
| [03 租户管理与管理端](./03-租户管理与管理端.md) | Root 租户 CRUD、Owner 邀请、逐路由 AdminAuth 改造、菜单 capability、移除聊天/Uptime/API 信息 | 01、02 | 9 | ☐ | | | |
| [04 租户业务资源、支付与日志隔离](./04-租户业务资源支付与日志隔离.md) | wallet_funding_lots、人工补偿、预付兑换、邀请关系、Webhook、限流、日志、移除 Stripe/Creem | 01–03 | 13 | ☐ | | | P0 钱包投影落地 |
| [05 模型、渠道、路由与用量统计](./05-模型渠道路由与用量统计.md) | tenant_models/sources、listed/hidden/delisted、单启用渠道、供应方过滤、quota_data/perf_metrics、Playground 本地会话 | 01–04 | 10 | ☐ | | | 本阶段不真实计费 |
| [06 CNY 定价与 Token 售价边界](./06-CNY定价与Token售价边界.md) | 统一价格解析器、售价上下限、指纹、分销统一售价、SyncTopicTenantPricing | 05 | 7 | ☐ | | | |
| [07 数据库资金与计费操作](./07-数据库资金与计费操作.md) | DB 权威预扣、billing_operations、状态机、失败退款、恢复、删信任额度、Playground 真实发送 | 04–06 | 11 | ☐ | | | 只验收资金，收入在 08 |
| [08 收入、分成与账本恢复](./08-收入分成与账本恢复.md) | revenue_events/shares、outbox、规则冻结、micro_minor 分账、欠费与实收分列（交易与逐笔分账版） | 07 | 11 | ☐ | | | 交易版发布门禁 |
| [09 结算批次、运营报表与付款](./09-结算批次运营报表与付款.md) | settlement_batches、结转、half-up 取整到分、线下付款、运营报表（结算与付款版） | 08 | 8 | ☐ | | | 结算版发布门禁 |
| [10 整体验收与分版本发布](./10-整体验收与分版本发布.md) | 发布范围、自动化、真实数据库、交易版/结算版走查、签字 | 08 或 09 | 13 | ☐ | | | 每次正式发布前执行 |

> 验收项数 = 该阶段文档验收清单的顶层勾选项数量，随文档修订同步更新。第 10 阶段是第 8/9 阶段发布前的必做门禁；第 11 阶段（个人实名/企业认证）为后续扩展，另行成文后在此补行。

## 术语速查

| 术语 | 含义 |
| --- | --- |
| `customer_tenant_id` | 客户、API Key、钱包及销售价格所属租户 |
| `provider_tenant_id` | 实际提供算力的渠道所属租户（具智自有渠道也属具智租户） |
| `requested_provider_tenant_id` | 用户通过 `X-Compute-Center` 指定的供应方，仅具智主站可用 |
| `quota` | 计费/额度单位，本部署固定 `1 CNY = 500000 quota` |
| `micro_minor` | 账本高精度金额：`1 micro_minor = 0.000001 分 = 1e-8 CNY`，`1 分 = 1000000 micro_minor` |
| `payable_minor` | 结算批次实际可付整数人民币「分」 |
| `listed / hidden / delisted` | 模型状态：上架展示 / 仅隐藏发现入口仍可调用 / 禁止新调用 |
| `open / settling / finalized / refunding / refunded / failed` | 计费操作状态机 |

## 公共不变量（P0，任一失败即发布阻断）

1. **钱包投影**：对每个 `tenant_id + user_id`，每次资金事务提交前必须满足
   `users.quota = SUM(wallet_funding_lots.remaining_quota)`。事务先锁用户行，再按固定顺序锁涉及批次；不一致整体回滚。独立对账用单语句 JOIN/聚合子查询或只读 `REPEATABLE READ` 一致快照读取；发现差异报警 + 锁行复核后写 `wallet_funding_holds` 冻结，Root 依据原凭证纠错、复核成立后用独立权限解冻，全程不得直接改 `users.quota`。 冻结拦新预扣，支付、退款和在途操作按阶段 04 可靠接收。
2. **原额充值**：实付分 × 5000 = 本次还款 quota + 剩余入钱包 quota。
3. **份额守恒**：`SUM(revenue_shares.payable_micro_minor) = revenue_events.commissionable_micro_minor`，每事件只执行一次高精度最大余数法分配。

## 公共数值口径

- `const QuotaPerUnit int64 = 500000`（编译期常量，禁止运行时改写）。
- `MaxQuota = MaxWalletQuota = int64(1<<53 - 1) = 9007199254740991`，`MinQuota = -MaxQuota`。JSON 保持整数，不超过 JS 安全整数。
- `1 quota = 200 micro_minor`；事件换算 `x quota × 100 × 1000000 ÷ quota_per_unit`，用十进制运算，非整数时 half-away-from-zero 取整到 1 micro_minor（`quota_per_unit=500000` 时恒为整数）。
- 批次可付金额 `payable_minor` 用 half-up 从 `net_micro_minor` 取整到分，尾差结转下期。
- 所有 quota 数据库列 `BIGINT`、Go `int64`、ClickHouse `Int64`；溢出在写入前显式拒绝。

## 公共锁顺序与并发规则

- 多资金来源操作：先按 `funding_policy_snapshot` 定业务扣款顺序，再按「资源类型 + 资源 ID」固定锁顺序；钱包条件更新行锁（`lockForUpdate`）、计费操作、资金动作同事务提交。 对同一用户的消费、结算、兑换、还款和核销均先锁租户内用户行，其余资源按全局固定顺序加锁。多应收和多来源按 ID 锁定，业务分配再按时间及 ID 执行。
- `SELECT ... FOR UPDATE` 一律走 `model` 的 `lockForUpdate(tx)`（PostgreSQL/MySQL 生效，SQLite 为 no-op）。SQLite 下需要全库串行化的场景用 `_txlock=immediate` + `busy_timeout` 等 DSN 参数等效。
- 唯一索引是并发正确性的最终兜底；`Unscoped()` 预查询只用于发现身份占用和缩短无效流程，不承担防并发职责。

## 三库兼容口径

- 生产仅 PostgreSQL 16+（社区支持期内），版本门禁在创建 schema 前强制。
- 兼容回归目标：稳定 SQLite、MySQL 8.4 LTS+、PostgreSQL 16+，三库真实实例矩阵，不参与本部署运行。
- 跨库差异要点：`NULL` 参与唯一约束时多个 `NULL` 允许（用于无邮箱/未配置域名）；避免依赖大小写不敏感排序规则、表达式/部分唯一索引；保留字列用 `commonKeyCol/commonGroupCol`；布尔默认走代码/钩子而非 `gorm:"default:true"`。

## 公共命令

```bash
# 后端
go test ./common ./pkg/billingexpr ./model ./middleware ./service ./controller ./router ./relay/...
make build-web && GOWORK=off go test ./...
# 独立模块（触及 relaykit/tokenkit/pluginkit 时）
(cd relaykit && GOWORK=off go build ./...)
(cd tokenkit  && GOWORK=off go build ./...)
(cd pluginkit && GOWORK=off go build ./...)

# 前端（web/）
cd web
bun check -b
bun run lint
bun run i18n:sync
bun run build
```

## 测试规范（简）

- 后端新测试用 `testify/require`（致命）+ `assert`（非致命），优先表驱动、显式输入/期望输出。
- 前端测试放被测模块 `__tests__/`，从用户视角断言行为，不测实现细节、不做 smoke/sleep/随机/覆盖率凑数。
- 涉及数据库行为用真实实例；涉及多节点/崩溃恢复实际制造并发或故障。
- 各阶段「验证」节列出该阶段受影响测试 + 至少一个并发/崩溃/边界用例。
