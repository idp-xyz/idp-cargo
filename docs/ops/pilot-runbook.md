# 试点运行手册 V1.0（V2.171）

依据：`验收标准_阶段9_试点前.md` 六 3。本手册写给部署和值守试点环境的人。

**试点开不开由负责人签核 G0 决定**：
- 现在 G0 仍是 NO-GO；
- 外部确认清单里挡试点的事项没有了结以前，只用模拟数据；
- 第 5 节“不用桩的检查清单”没有全部打勾以前，不放真实业务进来。

## 1 组成

| 部件 | 作用 | 说明 |
|---|---|---|
| PostgreSQL 16 | 全部业务数据 | 两个角色：迁移角色（建表、改表，只在发布时用）、应用角色 `cargo_app`（不是超级用户，不绕过行级安全） |
| `cargo-migrate` | 按清单执行迁移 | 只用迁移角色，只在发布时跑 |
| `cargo-api` | `/v1` 接口、文档页 `/docs`、健康检查 `/healthz`、就绪检查 `/readyz` | 可以跑多份，放在负载均衡后面；入口要按客户端地址限流、限请求体大小（承运人报文接口不要令牌，防洪靠入口） |
| `cargo-worker` | 投递事件、订阅、例外刷新、三年清除、收入确认、交 ERP | **只跑一份**：它按租户排日程，两份会重复交 ERP、重复清除 |
| `cargo-refdata` | 导入参考数据新版（UN/LOCODE） | 迁移角色，按需手工跑 |
| `cargo-mcp` | 给 IDP 网关的只读工具 | 试点可不部署 |
| 证据存储 | 上传的单证、承运人原始报文 | 本地目录或 S3 兼容的对象存储 |
| 身份平台 | 签发令牌（RS256/ES256 的 JWT），公布公钥集合 | 选型由负责人定 |

## 2 部署顺序

1. **建库和角色**：
   - 角色和授权照 `.github/workflows/org-pg16-contract.yml` 里 “grants” 那一步执行，那是 CI 每次验证的那一套；
   - 应用角色的密码换成试点自己的，放进密钥管理，不写进仓库。
2. **迁移**：
   - `IDP_CARGO_MIGRATOR_DSN=… cargo-migrate -manifest migrations/manifest/contexts.txt -apply`；
   - 跑完再跑一遍，应当报告“applied 0”；
   - 已合并的迁移从来不改，只加新的。
3. **参考数据**：
   - 导入联合国欧经委最新的 UN/LOCODE（第 4 节），设为当前版本；
   - 箱型限值用迁移带的 S3 版，冷藏箱、开顶箱的值先核对（外部确认清单）。
4. **启动 `cargo-api`**（配置见第 3 节）：
   - `/readyz` 返回 ready 才放流量；
   - 启动日志 “serving” 一行写着 `dev_tokens=false` 和身份平台的地址。
5. **启动 `cargo-worker`**：
   - `-tenants` 写试点租户；
   - ERP、数电票：在真服务商接好以前不要写 `-erp`、`-einvoice`（第 5 节）。
6. **建租户的基础数据**：法人、财务政策、首个会计月、记账键、角色（身份平台里配）、入站连接（第 6 节）。

## 3 配置

### cargo-api

| 环境变量或参数 | 说明 | 试点取值 |
|---|---|---|
| `IDP_CARGO_POSTGRES_DSN` | 应用角色的连接串 | 必填 |
| `IDP_CARGO_OIDC_ISSUER`、`IDP_CARGO_OIDC_AUDIENCE`、`IDP_CARGO_OIDC_JWKS_URL` | 身份平台：签发方、受众、公钥集合地址（必须 https） | 必填 |
| `IDP_CARGO_OIDC_TENANT_CLAIM`、`IDP_CARGO_OIDC_ROLES_CLAIM` | 令牌里租户、角色的声明名 | 默认 `tenant_id`、`roles`，按身份平台改 |
| `IDP_CARGO_POLICY_FILE` | 角色到权限的对照文件（JSON） | 建议给：把身份平台的角色名对到 Cargo 的权限；不给就用代码里的默认角色表 |
| `-dev-tokens`、`IDP_CARGO_API_TOKEN_KEY` | 开发令牌 | **试点不给** |
| `IDP_CARGO_RATE_PER_ACTOR`、`IDP_CARGO_RATE_PER_TENANT` | 限流，“每秒次数,突发” | 不设即默认 20,40 和 200,400；“0” 是关掉，试点不要关 |
| `IDP_CARGO_EVIDENCE_DIR` 或 `IDP_CARGO_EVIDENCE_S3_ENDPOINT`、`_BUCKET`、`_REGION`、`_ACCESS_KEY`、`_SECRET_KEY` | 证据存储 | 试点用对象存储；不配就不能上传单证、不能收入站报文 |
| `-addr` | 监听地址 | 负载均衡后面的内网地址 |
| `-shutdown-timeout` | 停机时等请求做完的时间 | 默认即可 |
| `-margin-floor-bp`、`-rate-card-discount-bp` | 报价毛利下限、运价折扣 | 按租户的商务规则 |

### cargo-worker

| 参数 | 说明 | 试点取值 |
|---|---|---|
| `IDP_CARGO_POSTGRES_DSN` | 应用角色 | 必填 |
| `-tenants` | 处理哪些租户（逗号分隔，`前缀*` 表示一组） | 试点租户 |
| `-check-every` | 例外刷新和日程的间隔 | 默认 5 分钟 |
| `-erp`、`-einvoice` | ERP、数电票服务商；现在只有 `stub`（桩） | 真服务商接好以前不写，指令和开票请求在待办里等着 |
| `-sink` | 事件转发地址 | 不需要就不写 |
| `-batch`、`-lease`、`-poll`、`-max-attempts`、`-max-failures`、`-retry-base`、`-retry-max`、`-sink-timeout` | 投递的节奏 | 默认即可 |

## 4 参考数据：导入 UN/LOCODE

1. 从联合国欧经委下载最新版代码表（`code-list.csv` 的格式），连同 IATA 机场代码对照（IATA 的数据要授权，整理成“IATA,UNLOCODE”两列）。
2. 执行：`IDP_CARGO_MIGRATOR_DSN=… cargo-refdata -unlocode code-list.csv -edition UNLOCODE-2027-1 -source "UNECE 2027-1" -published 2027-01-15 -iata iata.csv -iata-source "IATA …" -current`。
3. 看它打印的结果：
   - 地点数、跳过的行；
   - IATA 代码三个来源各多少；
   - 冲突、不是机场的对照。
   列出来的逐条核对后，再决定是否用 `-current`。
4. 旧版留着；已经写进单证的地点不受影响。

## 5 不用桩的检查清单（放真实业务前逐条打勾）

- [ ] `cargo-api` 启动日志 `dev_tokens=false`，没有 “development tokens are taken” 的警告。
- [ ] `IDP_CARGO_OIDC_*` 指向试点的身份平台；拿一个真令牌调 `/v1/to-dos` 成功，拿过期的令牌得 401。
- [ ] 角色对照文件已经按试点的岗位核过（`IDP_CARGO_POLICY_FILE`），管理员才有 `org:ManageInboundConnections`、`org:ConfirmOnboarding` 等按名字授权的权限。
- [ ] 限流没有关（日志里没有 `RATE_PER_*=0`）。
- [ ] 负载均衡或网关按客户端地址限流，请求体不超过 2 MiB；`/v1/inbound/` 只对约定的承运人地址开放更好。
- [ ] 证据存储是对象存储，已开版本保留和备份。
- [ ] `cargo-worker` 没有 `-erp stub`、`-einvoice stub`。真 ERP、数电票服务商没接好之前，记账和开票留在待办里，财务按旧办法处理（外部确认清单）。
- [ ] UN/LOCODE 导入了完整的当前版；箱型 S3 的冷藏、开顶四个箱型核对过。
- [ ] 入站连接是和承运人约定好的，密钥经约定的渠道交换；试用环境的连接、令牌、租户都不在试点库里。
- [ ] 隐私评估 V1.3 第 13 节“试点前必须完成”的事项已了结，数据保护负责人已签核。
- [ ] 备份和恢复演练做过一次（第 7 节）。

## 6 入站连接（承运人报文）

- 管理员 `POST /v1/inbound-connections` 开连接，记下返回的连接编号和密钥（只显示这一次），经约定的渠道交给承运人或其集成方。
- 承运人按 `docs/api/inbound.md` 签名发送。
- 操作员每天看待办（模块 PLATFORM）里的入站消息：对象没找到的先在 SEA、AIR 里补好再重放，不相干的写明理由关掉。
- 密钥泄露或人员变动：`rotate-key`，旧密钥立刻失效；暂停接收用 `stop`。

## 7 备份与恢复

- **数据库**：
  - 每天全量备份，加 WAL 归档，可以恢复到时间点；
  - 备份留 35 天：隐私评估要求清除后的旧数据随备份轮换过期。
- **证据存储**：对象存储开版本和跨区复制；本地目录则随数据库同一时间点备份。
- **恢复以后**：
  - `cargo-worker` 当天的清除作业会按日期再清一遍到期的访问记录和读取记录，不用另外重放；
  - 交 ERP 的指令按状态继续：已交没回执的会重交，所以 ERP 一侧必须按指令编号去重（选服务商时写进接口要求）；
  - 恢复点之后承运人发来的报文，请承运人重发，同一消息编号只收一次。
- **演练**：试点前至少恢复一次到另一台机器，走一遍第 5 节的检查。

## 8 监控

| 看什么 | 哪里 | 异常时 |
|---|---|---|
| 存活、就绪 | `/healthz`、`/readyz` | `/readyz` 不通：数据库连不上 |
| 认证失败 | 日志 “authentication failed”，按 category 分（NO_BEARER_TOKEN、INVALID_TOKEN、INBOUND_SIGNATURE） | 突然增多：令牌配置错，或有人在试；看 remote 和 cause |
| 身份平台公钥 | 日志 “the identity platform's JWK set was not read” | 一直读不到：令牌都会失败（新密钥认不出）；查身份平台和网络 |
| 限流 | 应答 429 的数量 | 正常用户也被限：调高每人的速率 |
| 大读取 | 平台读取记录表，日志 “the read log” | 某人短时间大量读取：按隐私评估处理 |
| 后台程序 | 日志里的 “purge: a batch failed”，订阅失败、交 ERP、开票、入站消息的待办 | 待办超过一天没人处理：提醒对应角色 |
| 事件积压 | Outbox 未投递的条数 | 持续增长：`cargo-worker` 没在跑或数据库慢 |
| 磁盘、连接数 | 数据库和证据存储 | 常规 |

日志是 JSON，每条请求带关联编号（`correlation_id`），用户报错时请他给出响应头里的编号。

## 9 出错时怎么办

| 情况 | 先做什么 |
|---|---|
| 接口全挂 | 看 `/readyz` 和数据库；数据库好的就重启 `cargo-api`，停机时排队的读取记录会写完或进错误日志 |
| 身份平台挂了 | 已登录用户的令牌在有效期内照常；新令牌签不出来，等平台恢复。Cargo 不能临时改用开发令牌 |
| 密钥泄露（身份平台） | 在平台撤下旧密钥；Cargo 最多 10 分钟后不再认它 |
| 密钥泄露（入站连接） | `rotate-key` 或 `stop` |
| `cargo-worker` 停了 | 重启即可：投递、订阅、日程都能接着做，不会重复记账 |
| ERP 拒收指令 | 财务待办里有，财务经理改好记账键后重开（每条只能重开一次） |
| 数电票开不出 | 财务待办里有，按原因处理后重试 |
| 入站报文对不上 | 操作员待办里有，见第 6 节 |
| 个人信息安全事件 | 按隐私评估第 10 节：软件方立即通知租户，协助报告；保留日志和读取记录 |
| 迁移失败 | 不要手改数据库。每个迁移各在一个事务里，失败的那个没执行，之前的已提交、记在迁移台账里；查原因后重跑，已执行的会跳过（内容被改过的会报 tampering） |

## 10 升级

- 先停 `cargo-worker`，跑新版本的 `cargo-migrate`，再换 `cargo-api`，最后起新的 `cargo-worker`（始终只有一份）。
- 迁移只加不改，但旧程序不保证能在新库上照常跑：新旧同时在线的窗口尽量短，发布放在业务低峰。
- 每个版本的变更说明在档案的 `docs/00_START_HERE` 里，接口文档在 `/docs` 和 `contracts/openapi/cargo.json`。
