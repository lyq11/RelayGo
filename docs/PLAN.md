# RelayGo · 飞鱼网关设计方案

## 1. 目标

平台上接入一个大模型账号（或若干个），把它**分发**给很多下游 Key 使用，
并对每一次调用做**计量（token / 缓存 / 成本）**与**预算控制**。

不做什么：不做模型微调、不做提示词管理、不做计费对账以外的事情；不代理非 HTTP 协议。

## 2. 分层模型

```
上游层   sites(站点: base_url + 加密的上游 key + 超时/并发/额外头)
           · protocol = openai | anthropic（上游说的是哪种协议）
           └─1:N─ site_models(上游模型: 真实 model 名 + 单价 + 上下文长度 + 能力标记)
绑定层   bindings(对外模型名 public_name) ──1:N── binding_targets ──► site_models
           · 决定下游请求走哪个上游模型
           · strategy=priority：按 priority 升序，同优先级内按 weight 加权随机
           · strategy=weighted：完全按 weight 加权随机，其余顺位作为故障转移
           · 可覆盖对外售价（不填则=上游成本价）
           · 可设 rpm_limit / tpm_limit / max_output_tokens_cap（预授权输出上限）
下游层   accounts(账户, 用来归属成本与预算) ──1:N── api_keys(下游 Key)
           · allowed_all_bindings=false 时用 api_key_bindings 限定可用模型
           · 可设过期时间、启用状态、rpm_limit、tpm_limit
计量层   budgets(维度 × 周期) + counters(实时用量/预留) + quota_reservations(预授权)
         + usage_logs(请求明细) + usage_daily(日聚合)
```

下游只认识**绑定层的对外模型名**；上游真实 `model` 在转发时改写。

### 2.1 上游协议适配

网关内部统一以 OpenAI 形状流转（`handleProxy` 只认这一种形状），站点 `protocol=anthropic` 时在两个位置转换：

- **请求侧**：`openAIToAnthropicRequest` 把 chat/completions 请求体转成 `/v1/messages`
  请求体（system 提升为顶层、tool_calls ↔ tool_use、role=tool → user 里的 tool_result 块、
  tools → input_schema、max_tokens 必填兜底）
- **响应侧**：`anthropicToOpenAIResponse`（非流式）/ `anthropicStreamToOpenAI`（io.Pipe 流式翻译，
  `message_start` → 角色帧、`content_block_delta` → `delta.content`/`delta.reasoning_content`/
  `delta.tool_calls`、`message_delta` 记 stop_reason 与输出 token、`message_stop` → 收尾 usage 帧 + `[DONE]`）

好处：计费、日志、预算、限流、下游协议翻译（含 `/v1/messages` 入口）等全部下游逻辑
不需要感知上游说哪种协议；usage 转换时把 Anthropic 的
`input + cache_read + cache_creation` 合回 OpenAI 的 `prompt_tokens`，缓存字段放进 `prompt_tokens_details`。

能力矩阵（`orderTargets` 按此过滤候选）：

| 端点 | 上游 openai | 上游 anthropic |
|---|---|---|
| chat.completions / messages | ✅ | ✅（转换） |
| responses / completions / embeddings | ✅（responses 看 `supports_responses`） | ❌ 自动跳过 |

## 3. 请求链路

```
下游请求 POST /v1/chat/completions (或 /v1/messages)
  ① 鉴权          Bearer / x-api-key → sha256 pepper 查 api_keys → 校验启用/过期/账户状态
  ② 读体+解析     限制 8MB；Anthropic 协议则先转换成 OpenAI 请求
  ③ 解析绑定      路由短 TTL 缓存（2s）避免每请求查 4 张表；校验模型存在/启用/Key 白名单
  ④ 限流          Key 与绑定维度的 RPM 令牌桶（令牌桶为 N/min，桶容量=N）
  ⑤ 候选排序      orderTargets：剔除不支持流式/Responses 的目标，按策略排序
  ⑥ 预估          estPrompt = 请求体字节 / estimate_chars_per_token + 32
                 estOutput = min(请求的 max_tokens, 绑定 max_output_tokens_cap 或默认 4096)
  ⑦ 逐候选尝试：
       站点预算已耗尽 → 跳过
       站点并发已满   → 跳过
       预授权 Reserve（原子）→ 任一维度超限则整体回滚
       转发上游（流式注入 stream_options.include_usage，被拒则去掉重试一次）
       5xx / 429 / 408 且还有候选 → 释放预授权换下一个
  ⑧ 成功
       非流式：读整包 → 解析 usage（无 usage 则估算）→ 原样返回
       流式  ：SSE 逐行透传并 flush，边转发边抓 usage
       Anthropic 接入：把 OpenAI 响应/stream chunks 翻译回 Anthropic 格式
  ⑨ 结算 settle    释放预授权、累加实际用量、写 usage_logs、更新 usage_daily
```

任何一步失败都会走到 `finish()`：释放该请求未结算的预授权并写一条失败日志（可查账）。

## 4. 计量与计价

### 4.1 单位

- 金额统一 **微美元 int64**（1 USD = 1_000_000 micro），杜绝浮点误差。
- 价格存「微美元 / 百万 token」，`cost = ceil(tokens × price / 1_000_000)`。
- 成本（`cost_micro`，按上游价）与扣费（`charged_micro`，按绑定售价）分开记，方便算毛利。

### 4.2 token 来源（按优先级）

1. 上游响应 `usage`（OpenAI：`prompt_tokens`/`completion_tokens`/`prompt_tokens_details.cached_tokens`/
   `completion_tokens_details.reasoning_tokens`；Responses：`input_tokens`/`output_tokens`）
2. 流式：注入 `stream_options.include_usage=true`，抓最后一帧的 usage
3. 兜底：上游没给 usage 时**按请求体估算输入 + 响应文本估算输出**，并置 `usage_estimated=1`
   （绝不静默按 0 计费）

缓存计价：`prompt` 含 `cached`，`cached` 部分按缓存读价（未配则回退输入价），
`cache_write` 按缓存写价，`completion` 按输出价。

### 4.3 Anthropic 协议口径

`/v1/messages` 响应的 usage 按 Anthropic 语义输出：`input_tokens = prompt - cached - cache_write`，
并附 `cache_read_input_tokens` / `cache_creation_input_tokens`，三者相加等于总输入。
流式时 `message_start.usage.input_tokens` 是预估值（上游 usage 在最后一帧才到），
**权威数字在 `message_delta.usage`**。

## 5. 预算控制

- 维度：`global / account / key / binding / site`；周期：`total / day / month`。
- 计量单位：`unit = micro`（微美元，默认）或 `unit = tokens`（token 数，按 prompt+completion 计）。
  token 口径的预授权用「预估 token（estPrompt + 生效输出上限）」、结算用实际 `total_tokens`。
- 表结构：`budgets(scope, scope_id, period, limit_micro)`；
  `counters(scope, scope_id, period_key, used_micro, reserved_micro, ...)`，
  `period_key`：`*`（total）/ `2025-12-17`（day）/ `2025-12`（month）。
- 价格口径：`global` 与 `site` 维度按**上游成本价**；`account` / `key` / `binding` 维度按**对外售价**。
- **先预授权、后结算**：
  - `Reserve` 在一个事务里对所有命中的规则做
    `INSERT ... ON DUPLICATE KEY` 建行 → `SELECT ... FOR UPDATE` → 校验
    `used + reserved + amount <= limit` → 累加 `reserved_micro` 并写 `quota_reservations`；
    任一超限整体回滚，返回 402 `insufficient_quota`。
  - 规则按 (scope, scope_id, period_key) 排序后再加锁，避免并发互相死锁；
    事务外有重试（`txRetry`）。
  - `Settle` 再按 request_id 取回预授权记录，`reserved -= 预授权额`，`used += 实际金额`，
    同时写日志与日聚合。
  - 换上游重试 / 请求失败：`ReleaseReservations` 释放（state=2）。
  - 进程崩溃残留：后台 janitor 每分钟清理超过 10 分钟的 `state=0` 预授权。
- 只用「预留」就能覆盖流式场景（事前不知输出长度）：预授权按 `max_tokens` 封顶，
  实际用量几乎不可能超过预授权，因此并发下不会击穿预算（有专门的并发测试验证）。

### 5.1 预算口径（硬上限 / 软上限）

- **输出侧是硬上限**：生效的输出上限（`min(请求 max_tokens, 绑定 max_output_tokens_cap / 全局默认)`）
  会**写回发给上游的请求体**（chat 用 `max_tokens` / `max_completion_tokens`，responses 用 `max_output_tokens`），
  预授权与 TPM 用同一个值。上游不可能产出超过预授权的输出。
- **输入侧是估算**：`estimate_prompt = 请求体字节 / estimate_chars_per_token + 32`。CJK 或特殊 tokenizer
  可能低估，此时实际 prompt token 会略高于预授权，结算时按实际金额累加 `used`，可能小幅越过预算上限。
  因此：**对外承诺按「输出硬上限 + 预算软上限」**，需要严格硬上限时把 `estimate_chars_per_token` 调小（2~3）
  或给预算留出系数。

## 6. 限流

- 内存令牌桶 `internal/ratelimit`，键：`rpm:key:id`、`tpm:key:id`、`rpm:binding:id`、`tpm:binding:id`。
- TPM 预扣按预估 token，结算后按实际用量多退少补。余额可为负，后续补充先偿还差额；这是事后校正，不是单次请求的硬上限。
- 单实例有效；多实例需要换 Redis 实现（接口已在 `Server.limiter` 处隔离）。

## 7. 故障转移与并发

- 目标顺序由 `orderTargets` 给出；候选逐个尝试。
- 跳过条件：站点预算耗尽、站点并发已满（`max_concurrency`）、上游 5xx/429/408（换下一个）。
- 上游最终返回错误时**原样透传**（状态码 + body），并记录 `upstream_status` / `error_code`。
- 客户端断开（context cancel）会中止上游请求，按已收到的部分结算并标记 `client_disconnected`。

## 8. 错误码

| HTTP | code | 场景 |
|---|---|---|
| 401 | `invalid_api_key` | Key 缺失 / 无效 |
| 403 | `key_disabled` / `key_expired` / `account_disabled` / `model_not_allowed` | 权限与状态 |
| 404 | `model_not_found` | 绑定不存在或已下线 |
| 402 | `insufficient_quota` | 预算不足（含预授权将被击穿） |
| 429 | `rate_limit_exceeded` | RPM/TPM 限流 |
| 400 | `invalid_request` / `payload_too_large` | 请求不合法 |
| 502 | `upstream_unavailable` / `upstream_read_error` | 上游不可用 |
| 502 | `upstream_result_unknown` | 上游调用中断（超时/断连），结果未知，**不自动重试** |
| 502 | `upstream_response_too_large` | 上游响应超过 `relay.max_response_bytes`（不再返回残缺响应） |

`/v1/messages` 的响应错误按 Anthropic 结构输出：`{"type":"error","error":{"type":...,"message":...,"code":...}}`。

## 9. 安全

- 上游 API Key：AES-256-GCM 加密（密钥由 `security.key_secret` 派生），库里只存密文 + 尾号提示。
- 下游 API Key：只存 `sha256(key_secret + secret)`，明文只在创建时返回一次；前缀/尾号用于展示。
- 控制台：JWT（`token_ttl_hours`），密码 bcrypt；`admin` 全量、`account` 只能看自己账户的数据。
- 审计日志记录控制台写操作（`audit_logs`）。
- **生产护栏（`server.env=prod`）**：拒绝 <32 位或含占位词的密钥；要求 `admin_addr` 单独监听并绑定回环/内网；
  要求配置 TLS 证书或显式声明 `behind_tls_proxy`。本地开发必须显式 `server.env=dev` 才能跳过。
- **登录限流**：只采信可信代理（`server.trusted_proxies`）传来的 `X-Forwarded-For`，从右往左取第一个不可信地址；
  直连时只用 TCP 对端地址。限流分 IP（30/分）、用户名（10/分）、IP+用户名（10/分）三层。
- **出站策略（`internal/outbound`）**：中转与站点探测共用。默认拒绝回环/内网/链路本地（含云元数据 169.254.169.254）地址，
  DNS 解析后逐 IP 校验，默认不跟随重定向（3xx 直接报错）；保存站点时也用同一策略做静态校验。
  自建上游通过 `outbound.allow_private: true` 或 `outbound.allow_hosts` 放行，并应配合网络层隔离。

## 9.1 结算可靠性

- **幂等**：`usage_logs` 以 `request_id` 唯一，`Settle` 先按 request_id 查已存在则直接返回；
  并发重复结算由唯一键兜底（冲突视为已结算）。计数器/日聚合与明细在同一事务内，不会重复累加。
- **失败补偿**：`Settle` 终态失败时把完整 `SettleRequest`（JSON）写入 `settle_retries`，
  后台 `settleRetryWorker` 每 30s 取到期任务重试（指数退避，最多 10 次后拉长到 24h 并打 Error 日志交人工对账）。
- **预授权不被误清**：`ReleaseStaleReservations` 跳过 `settle_retries` 里还有待补偿任务的 request_id。
- **上游尝试记录**：每次尝试（成功/失败/重试）写一条 `upstream_attempts`，含站点、状态码、错误码、耗时；
  配合 `usage_logs.request_id` 可还原一次请求的完整上游轨迹。

## 9.2 重试与尝试预算

- 最多尝试次数 = `1 + relay.max_retries`（上限 10），且受 `relay.max_total_duration_ms` 总耗时上限约束。
- 只有**安全可重试**的失败才换下一个上游：上游明确返回 5xx/429/408，或传输层 `dial` 阶段失败（连接未建立）。
- 结果未知的失败（超时、连接中断、读响应失败）**不自动重试**，直接返回 `upstream_result_unknown`，
  避免上游已处理并计费却被重放。
- 上游先返回 400 且报 `stream_options` 时，去掉注入重发一次；这次兼容重发同样计入尝试预算。

## 9.3 部署与单实例限制

- RPM / TPM 令牌桶、站点并发计数都在进程内 → **只对单实例精确**。多副本前需共享限额（Redis）或按实例预分配配额。
- 数据库迁移用 MySQL 咨询锁 `GET_LOCK('modles_migrate')` 串行化，多实例同时启动不会并发执行 DDL；
  生产建议仍用独立发布步骤执行 `cmd/migrate`，再把 `db.auto_migrate` 设为 false。

## 9.4 预付费余额与账本

- `api_keys.prepaid=1` 的 Key 走余额：`key_balances(key_id, balance_micro)` 是实时余额；
  `ledger` 是 append-only 账本（`topup` / `adjust` / `usage` / `refund`，带 `balance_after_micro`、
  `ref_request_id`、`actor`、`note`）。
- 预扣与预算是**同一事务**：`Reserve` 在预算规则之后对 `key_balances` 做 `SELECT ... FOR UPDATE`
  校验并扣减，写一条 `scope='balance'` 的 `quota_reservations`。任一维度不满足整体回滚，
  因此「预算拒绝不会扣余额」。
- 结算：余额维度退还「预扣 − 实际」的差额，写一条 `usage` 账本（实际为 0 时写 `refund`）。
- 释放（换上游重试 / 请求失败 / 超时清理）：全额退回并写 `refund` 账本。
- 与幂等的配合：`Settle` 以 `request_id` 幂等，重复结算不会二次扣余额（有测试覆盖）。

## 9.5 可观测性

- 管理面 `/metrics`（Prometheus 文本格式，`internal/metrics` 自实现，无第三方依赖）：
  进程内计数（请求/token/成本/上游尝试/限流与预算拒绝/inflight）+
  采集时查库的 gauge（`modles_settle_retries_pending`、`modles_reservations_open`、`modles_uptime_seconds`）。
- 指标只在管理面监听端口暴露，不随 relay 端口对外。

## 10. 表结构一览

`accounts` `console_users` `sites` `site_models` `bindings` `binding_targets` `api_keys`
`api_key_bindings` `budgets` `counters` `quota_reservations` `usage_logs` `usage_daily` `audit_logs`

完整 DDL 见 `migrations/0001_init.sql`（内嵌进二进制，启动时 `auto_migrate` 自动执行）。

## 11. 演进路线（已完成 / 待做）

已完成：三层模型与 CRUD、OpenAI 兼容转发（chat/completions/embeddings/responses/流式）、
**Anthropic `/v1/messages` 入口 + `count_tokens`**、**上游 Anthropic 原生站点（双向协议转换）**、
usage 解析与兜底估算、缓存 token 计价、五维度预算预授权与结算、
RPM/TPM 限流、故障转移、控制台（含站点协议选择）、日志与统计、集成与单元测试（60+ 项，含并发不超支）；
审计整改：输出上限落到上游请求、结算幂等 + 失败补偿队列、尝试记录与尝试预算、结果未知不重试、
响应超限/超长行边界、可信代理客户端地址与登录限流、出站策略、生产配置护栏、迁移串行化。
路线图收尾：**Key 预付费余额与账本（充值/调整/流水）**、**预算 token 计量维度**、
**`/metrics` Prometheus 指标**、控制台按需引入（ECharts 与 Element Plus 均按需，vendor 显著瘦身）。
测试补齐：**前端自动化测试**（Vitest + @vue/test-utils + jsdom，11 文件 / 72 用例：
工具函数、api 客户端拦截器、auth store、路由守卫、组件、Login / Keys / Budgets / Sites 页面交互、
以及按需引入解析器的回归测试），并接入 `scripts/test.sh`（后端 + 前端一次验收）。

已明确不做（按要求）：多实例 / Redis 共享限额（多实例直接 Docker 封装）、Gemini 等其他上游协议
（一律反代成 OpenAI 协议）、预付费低余额告警、对账单导出。

待做（按需）：

- 其余页面（Dashboard / Logs / Stats / Bindings / SiteModels / Accounts / Users / AuditLogs / Profile）
  的同类前端测试；前端覆盖率统计（`npm run test:coverage`）
- 端到端浏览器测试（如 Playwright）按需再加
