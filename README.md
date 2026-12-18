# RelayGo · 飞鱼网关

[部署指南](DEPLOY.md) · [API 参考](docs/API.md) · [余额适配器](docs/余额适配器.md) · [计费与权限](docs/审计修复说明.md) · [GNU AGPL v3](LICENSE)

RelayGo 是一个带管理后台和客户控制台的多模型 API 网关。管理员接入多个上游、设置公开模型名和价格，客户可以创建 API Key、兑换充值、查询余额和逐笔消费。

> 配置沿用 `MODLES_*` 环境变量，Go 模块名为 `modles`。

- 上游层：`站点(sites)` → `上游模型(site_models)`（真实 model 名 + 单价 + 上下文长度）
  · 站点支持两种协议：`openai`（OpenAI 兼容，默认）与 `anthropic`（Anthropic Messages API 原生）
- 绑定层：`绑定(bindings)` 对外暴露模型名，决定下游请求走哪个上游模型（支持多目标优先级/权重故障转移）
- 下游层：`账户(accounts)` + `API Key(api_keys)`，可限模型白名单、过期时间、RPM/TPM、预算
- 计量层：`预算(budgets)` + `计数器(counters)` + `请求明细(usage_logs)` + `日聚合(usage_daily)`

技术栈：Go（标准库 `net/http`）+ MySQL 8 / MariaDB + 内嵌 Vue3 控制台（Element Plus / ECharts）。

## 特性

- **本地上游** 支持在管理员后台为一个 [CLIProxyAPI 实例](docs/CLIProxyAPI.md) 发起 OAuth 登录，按账号查询额度、启停或删除本地认证文件。

- OpenAI 兼容下游入口：`/v1/chat/completions`、`/v1/completions`、`/v1/embeddings`、`/v1/responses`、`/v1/models`
- **Anthropic 协议入口**：`/v1/messages`（非流式 + 流式）、`/v1/messages/count_tokens`，
  支持 text / thinking / tool_use 内容块，流式事件完整翻译
  （`message_start` → `content_block_*` → `message_delta` → `message_stop`）
- **上游双协议**：站点可设为 `protocol=anthropic` 直连 Claude 官方 API，网关自动做
  「下游协议 ↔ 上游协议」双向转换（4 种组合都能用，见 docs/API.md 的协议矩阵）
- 流式转发和用量追踪。转换为 Anthropic 时，交错的工具参数按索引汇总后输出
- 计量：prompt / completion / total / **cached（缓存命中）/ cache_write / reasoning** token，
  成本（上游价）与扣费（对外价）分开记
- 预算控制：`global / account / key / binding / site` 五个维度 × `total / day / month` 三个周期，
  **先预授权后结算**，预占与实扣差额按账本记录；计量单位支持 **金额（微美元）** 与 **token 数**
- **账户钱包** 同一账户的 Key 共享余额，支持充值、兑换码、请求明细和账单核对。余额不足时返回 HTTP 402。
- **上游余额** 支持 DeepSeek 和自定义 Lua 适配器。新接入的余额查询逻辑可以在后台配置。
- **可观测**：管理面 `/metrics` 暴露 Prometheus 指标（请求/错误/token/成本/限流与预算拒绝/上游尝试/待补偿结算数）
- 限流：账户、Key 与绑定维度的 RPM / TPM 令牌桶
- 上游故障转移：priority / weighted 两种策略，5xx/429/408 自动换下一个上游
- 控制台：账户 / 站点 / 上游模型 / 绑定 / Key / 预算 / 日志 / 统计 / 审计 / 用量图表
  （账户支持余额查看、充值、账本明细；预算页支持选计量单位；前端按需引入 ECharts 与 Element Plus）
- 上游 API Key 用 AES-256-GCM 加密落库，下游 Key 只存 sha256（不可逆）
- **可靠性**：结算以 `request_id` 幂等，失败入 `settle_retries` 队列由后台补账；每次上游尝试写 `upstream_attempts`；
  输出上限同时写入上游请求（预授权=实际封顶）；响应超限报错而不是返回残缺正文
- **安全护栏**：`server.env=prod` 强制强密钥 / 管理面隔离 / TLS 声明；出站策略默认拒绝内网与云元数据地址；
  登录限流只采信可信代理传来的转发头

## 快速开始

### Docker Compose 本地部署

需要 Docker Compose v2、Bash、OpenSSL、curl。首次运行会编译前后端、启动 MySQL 8.4 并自动迁移数据库。

```bash
git clone https://github.com/lyq11/RelayGo.git
cd RelayGo
bash scripts/deploy.sh
```

| 用途 | 本机地址 |
|---|---|
| 控制台 | http://127.0.0.1:8081/ |
| OpenAI Base URL | `http://127.0.0.1:8080/v1` |
| 健康检查 | `http://127.0.0.1:8081/healthz` |

根目录为客户首页，部署者请按 [获取管理入口](DEPLOY.md) 的说明在本机查询专属路径。初始管理员为 `admin`，首次密码保存在本地 `.env` 的 `MODLES_ADMIN_PASSWORD`。请备份该文件和数据库。脚本重跑会复用文件，修改初始密码不会重置已有用户。`docker compose down` 停止服务并保留数据卷。不要使用 `down -v` 删除业务数据。

本地配置仅绑定回环地址，使用开发模式。公网部署请按 [生产部署说明](DEPLOY.md) 配置 TLS、独立管理端口、可信代理与密钥。

### 本机构建和 MySQL

```bash
bash scripts/deploy-local.sh build
mysql -u root -p < scripts/mysql/init.sql
```

建库脚本供同机 MySQL 8.4 首次安装使用。请保存 MySQL 返回的随机密码，按 [部署指南](DEPLOY.md) 设置 DSN、管理员密码和密钥后运行 `bash scripts/deploy-local.sh run`。网关按序执行 [版本化迁移](migrations/)，无需手工导入各个文件。

### 第一次调用

1. 在后台添加上游站点、同步模型并配置价格。
2. 创建对外模型绑定，选择主备目标。创建账户和 API Key，预付费账户需要先充值。
3. 将客户端 Base URL 指向上表地址，模型名填对外绑定名，密钥填下游 Key。

### 端到端冒烟

仅限独立本机测试库。安装 jq 和 Python 3，在启动本机网关前设置 `MODLES_OUTBOUND_ALLOW_HOSTS=127.0.0.1`，然后分两个终端运行。脚本会写入演示账户、充值记录和预算。

```bash
# 起一个假上游（无需真实额度）
python3 scripts/fake_upstream.py 19000

# 跑冒烟脚本：建站点 → 同步模型 → 设单价 → 建绑定 → 建 Key → 建预算 → 各协议调用 → 查日志/统计
ADMIN_ENTRY=$(MODLES_ENV=dev ./bin/gateway -config config.example.yaml -admin-entry)
ADMIN_ENTRY="${ADMIN_ENTRY##*/}" ADMIN_PASS="$MODLES_ADMIN_PASSWORD" bash scripts/smoke.sh
```

## 下游怎么接

拿到 Key 后，把它当普通 OpenAI 服务用：

```bash
# OpenAI 兼容
curl http://127.0.0.1:8080/v1/chat/completions \
  -H "Authorization: Bearer sk-ml-xxxx" -H 'Content-Type: application/json' \
  -d '{"model":"my-gpt-4o","messages":[{"role":"user","content":"你好"}]}'

# 流式
curl -N http://127.0.0.1:8080/v1/chat/completions \
  -H "Authorization: Bearer sk-ml-xxxx" -H 'Content-Type: application/json' \
  -d '{"model":"my-gpt-4o","stream":true,"messages":[{"role":"user","content":"你好"}]}'

# Anthropic 协议（Claude Code / Anthropic SDK 等客户端）
curl http://127.0.0.1:8080/v1/messages \
  -H "x-api-key: sk-ml-xxxx" -H 'anthropic-version: 2023-06-01' -H 'Content-Type: application/json' \
  -d '{"model":"my-gpt-4o","max_tokens":64,"messages":[{"role":"user","content":"你好"}]}'
```

下游请求里的 `model` 填的是**绑定层的对外模型名**（`bindings.public_name`），不是上游真实模型名。
`GET /v1/models` 会返回该 Key 可用的对外模型列表。

### 上游协议矩阵

| 下游入口 | 上游 openai 站点 | 上游 anthropic 站点 |
|---|---|---|
| `/v1/chat/completions` | 原样转发 | 转成 `/v1/messages` 再转回 OpenAI 响应 |
| `/v1/messages` | 转成 chat/completions 再转回 Anthropic | 直达 `/v1/messages`（仍做格式归一） |
| `/v1/responses` `/v1/completions` `/v1/embeddings` | 支持 | 不支持（选路时自动跳过该上游） |

Anthropic 上游的鉴权头（`x-api-key` + `anthropic-version`）由网关自动补齐，
`base_url` 填到 `/v1` 即可（如 `https://api.anthropic.com/v1`）。

## 目录结构

```
cmd/gateway/          主服务（relay + 管理 API + 控制台静态资源 + 预授权清理任务）
cmd/migrate/          独立迁移命令
internal/config/      配置加载（yaml + 环境变量覆盖）
internal/domain/      领域类型与常量
internal/store/       MySQL 访问层：站点/模型/绑定/Key/预算/计数器/日志/统计
internal/quota/       预算预授权编排（Reserve / Settle / SiteOverBudget）
internal/pricing/     微美元计价（输入/输出/缓存读/缓存写）、估算、格式化
internal/ratelimit/   内存令牌桶（RPM/TPM）
internal/relay/       转发核心：鉴权、路由、预授权、重试、SSE、usage 解析、
                      Anthropic 双向协议转换（anthropic.go 下游侧 / anthropic_upstream.go 上游侧）
internal/httpapi/     管理面 API（登录、CRUD、日志、统计、审计）
internal/console/     控制台静态资源（内嵌 dist 或磁盘目录）
internal/auth/        密码哈希、JWT、AES-GCM、Key 哈希
migrations/           数据库结构（embed 进二进制，启动自动执行）
web/                  Vue3 控制台源码 + 构建产物 dist
scripts/              假上游、端到端冒烟脚本
docs/                 设计文档与 API 文档
```

## 测试

首次运行或依赖变更后在 `web/` 下执行 `npm ci`。当前 jsdom 需要 Node.js 22.22.2+（22.x）、24.15.0+（24.x）或 26+。可单独运行 `npm run typecheck` 检查 TypeScript 和 Vue 单文件组件。

Windows 下的 `-race` 需要启用 cgo 并提供兼容的 C 编译器。如果使用 Git Bash 和安装在默认目录的 MSYS2 MinGW64，可先执行 `export CGO_ENABLED=1 PATH="/c/msys64/mingw64/bin:$PATH"`。钱包迁移测试另需将 `MODLES_WALLET_MIGRATION_TEST_DSN` 指向库名以 `modles_test_` 开头的独立空库。

验收请统一用 `scripts/test.sh`：一次跑**后端 Go 串行包测试与竞态检测 + TypeScript 和 Vue 类型检查 + Vitest 测试**。
它要求 `MODLES_TEST_DSN` 必须存在（缺了直接失败，不允许"跳过集成测试仍算通过"），
并强制库名包含 `test`（测试会 TRUNCATE 业务表）：

```bash
# 先为两个独立、可清空的测试库设置 MODLES_TEST_DSN 和 MODLES_WALLET_MIGRATION_TEST_DSN
bash scripts/test.sh

# 只跑后端 / 只跑前端
SKIP_WEB=1 MODLES_TEST_DSN='...' bash scripts/test.sh
cd web && npm test            # vitest run
cd web && npm run test:watch  # 监听模式
```

> 设了 `MODLES_TEST_REQUIRED=1`（或 `CI`）但没给 DSN 时，测试会直接失败而不是 Skip。

覆盖点：非流式/流式 chat、Responses API、Anthropic `/v1/messages` 入口（含工具调用、流式翻译、错误格式）、
**Anthropic 协议上游**（非流式/流式、工具调用、双协议互转、端点过滤、错误脱敏、请求体转换逐字段断言）、
`count_tokens`、`stream_options` 被上游拒绝时自动去注入重试、上游不返回 usage 时的兜底估算、
Key 预算拦截、日预算窗口、**预占与实扣差额按账本记录**、上游故障转移、Key 模型白名单、绑定售价覆盖、RPM 限流；
**输出上限落到上游请求**、响应超限/超长 SSE 行边界、最大尝试次数与尝试记录、结果未知不重试、
结算幂等与重试队列、登录限流（伪造 XFF 不生效 / 可信代理下按客户端计数）、出站策略、生产配置护栏；
另有不依赖数据库的计价、限流、协议转换、客户端地址、配置与出站策略单元测试（共 60+ 项）。

### 前端测试（Vitest + @vue/test-utils + jsdom）

`web/` 下有 14 个测试文件，`npm test` 或 `scripts/test.sh` 都会跑：

| 文件 | 覆盖点 |
|---|---|
| `src/utils/format.test.ts` | 微美元格式化/换算（含四舍五入与负数）、时间与百分比格式、日期区间、复制到剪贴板两条路径 |
| `src/api/client.test.ts` | axios 拦截器：Bearer 注入、响应解包、错误提示、**401 清理登录态并跳登录页**；`api.*` 的 method/path/params/body 映射 |
| `src/stores/auth.test.ts` | 登录态持久化与恢复、login/refresh/logout、`isAdmin`/`accountId` getter、登录失败不落 token |
| `src/router.test.ts` | 路由守卫：未登录回客户首页、专属入口校验、普通账户访问管理页回客户中心、管理员正常进入、未知路径兜底 |
| `src/components/StatCard.test.ts` | props 渲染与响应式更新 |
| `src/components/EChart.test.ts` | mock `echarts/core`：按需注册、init/setOption、option 变化复用实例、resize 监听与卸载清理 |
| `src/views/Login.test.ts` | 空表单校验、登录成功写入 token 并跳转、失败不跳转；el-form-item 正常解析渲染 |
| `src/views/Keys.test.ts` | 列表渲染（预付费/按预算、余额、模型白名单、RPM/TPM）、表格列正常渲染、充值默认金额与 payload、金额为 0 校验、账本分页与流水渲染、编辑回填 prepaid、新建后一次性明文弹窗 |
| `src/views/Budgets.test.ts` | 按单位渲染（美元 vs token 数）、token 口径进度、新建 token 预算不乘 1e6、金额预算换算微美元、编辑回填原始值、必填校验、删除确认 |
| `src/views/Sites.test.ts` | 协议标签、新建 Anthropic 站点提交 `protocol=anthropic` 且 `inject_stream_usage=false`、编辑改协议、必填校验、连通性测试/同步模型成功与失败提示 |
| `src/test/resolver.test.ts` | 按需引入解析器回归：控制台用到的每个 `el-*` 都能解析到存在入口+样式，子组件（form-item/table-column/option…）解析到父组件入口 |

## 部署与安全

- **管理面隔离**：prod 要求 `server.admin_addr` 单独监听并绑定回环/内网地址（或用 `admin_allow_public: true` 显式放开）。
- **TLS**：prod 要求配置 `tls_cert_file/tls_key_file` 或声明 `behind_tls_proxy: true`。
- **密钥**：prod 拒绝 <32 位或含占位词（change/example/dev-key…）的密钥；建议用 `MODLES_JWT_SECRET` / `MODLES_KEY_SECRET` 注入。
- **可信代理**：`server.trusted_proxies` 之外的 `X-Forwarded-For` 一律忽略，登录限流按 TCP 对端 + 用户名计数。
- **出站策略**：默认禁止访问回环/内网/链路本地（含云元数据 `169.254.169.254`），不跟随重定向；自建上游请用
  `outbound.allow_private: true` 或 `outbound.allow_hosts` 放行，并配合网络层隔离。
- **预算口径**：输出 token 有硬上限（同时写入上游请求的 `max_tokens`），输入 token 是按请求体估算的
  （`estimate_chars_per_token`），估算偏低时预算可能小幅越界——对外承诺请按"软预算 + 硬输出上限"理解。
- **共享限额**：账户、Key、模型的 RPM/TPM 和站点并发使用同一 MySQL 库协调。账户设置中的 0 表示该项不限制，白名单开启后留空会禁止全部模型。登录及注册的来源限流仍按进程计数。

## 计费与预算（两种口径）

- **预算（budgets）**：按维度限上限，单位可选 `micro`（微美元，默认）或 `tokens`（prompt+completion）。
  金额口径下 `global`/`site` 按上游成本价扣、`account`/`key`/`binding` 按对外售价扣。
- **预付费余额（账户级）** 同一账户的 Key 共享 `account_wallets`。预扣按每个输入字节一个 token 加 32 个 token 的开销和输出上限估算，余额不足返回 `402 insufficient_quota`。大请求可能需要比实际费用更高的可用余额。预算与余额检查须同时通过。
  结算时退回多扣部分，补扣最多使用账户未冻结的可用余额。若仍不足，`usage_logs.cost_micro` 保留上游成本，`charged_micro` 和 `account_ledger` 记录实扣金额，`error_message` 中的 `shortfall_micro` 记录未收差额，不自动追扣。
- **流式恢复** 网关在转发首个数据事件、首段文本和上游用量前写入 `settle_retries`，持续输出时约每秒更新一次。正常结算在同一事务中删除该记录。异常退出后，后台任务在请求总时限再加一分钟后按最后保存的用量补账。缺少上游最终用量时使用估算值，可能遗漏最近一次保存后的输出。恢复记录标有 `stream_interrupted`。若保存失败，网关中止转发。
- 控制台操作：账户「充值」按钮（管理员）支持正数充值与负数扣减，「账本」按钮查看流水。

## 监控

管理面 `/metrics`（Prometheus 文本格式，无第三方依赖）。主要指标：

```
modles_relay_requests_total{endpoint,stream,result}      请求数（result=ok|error）
modles_relay_errors_total{code}                          错误数（按错误码）
modles_relay_tokens_total{kind}                          token 数（prompt/completion/cached/cache_write/reasoning）
modles_relay_cost_micro_total / modles_relay_charged_micro_total   成本 / 扣费（微美元）
modles_relay_inflight                                    处理中请求数
modles_upstream_attempts_total{endpoint,result}          上游尝试数（ok/retry/failed）
modles_budget_rejected_total{scope}                      预算/余额拦截数（scope 含 balance）
modles_ratelimit_rejected_total{dimension,kind}          限流拒绝数（dimension=key|binding，kind=rpm|tpm）
modles_settle_retries_pending                            待补偿结算数（DB）
modles_reservations_open                                 未结算预授权数（DB）
modles_uptime_seconds / modles_build_info{env}
```

## 文档

- [docs/PLAN.md](docs/PLAN.md)：设计方案（分层模型、计量与预算、请求链路）
- [docs/API.md](docs/API.md)：下游 API 与管理面 API 参考

## 上游余额与自定义脚本

参见[余额适配器](docs/余额适配器.md)，包括 DeepSeek 官方查询、Lua 试跑、定时刷新和客户钱包查询。

## 开源许可

Copyright © 2026 RelayGo contributors

RelayGo 使用 [GNU Affero General Public License v3.0](LICENSE)，与 [New API](https://github.com/QuantumNous/new-api/blob/main/LICENSE) 采用相同的开源许可证。第三方依赖保留各自的许可和版权声明。

[项目源代码](https://github.com/lyq11/RelayGo)
