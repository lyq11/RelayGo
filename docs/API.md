# RelayGo · 飞鱼网关 API 参考

服务默认监听 `:8080`（`server.addr`），同一端口提供：

- 下游中继：`/v1/*`
- 控制台 API：`/api/v1/*`（JWT）
- 控制台前端：`/`（SPA，内嵌构建产物）
- 健康检查：`/healthz`

（也可用 `server.admin_addr` 把控制台单独放到另一个端口。）

---

## 一、下游中继 API

鉴权：`Authorization: Bearer sk-ml-xxx`，或 Anthropic 客户端常用的 `x-api-key: sk-ml-xxx`。
`model` 字段填**绑定层的对外模型名**。

| 方法与路径 | 说明 |
|---|---|
| `POST /v1/chat/completions` | OpenAI 对话补全（流式 / 非流式） |
| `POST /v1/completions` | OpenAI 文本补全 |
| `POST /v1/embeddings` | OpenAI 向量 |
| `POST /v1/responses` | OpenAI Responses API（流式 / 非流式） |
| `POST /v1/messages` | **Anthropic Messages API**（流式 / 非流式） |
| `POST /v1/messages/count_tokens` | Anthropic 的输入 token 估算端点（本地估算，不转发不计费） |
| `GET /v1/models` | 当前 Key 可用的对外模型列表（OpenAI 格式） |

### 会话粘性路由

同一对话的请求可携带固定的 `X-Session-Id`，例如 `X-Session-Id: chat-42`。每个新对话使用不同的值。网关依次识别 `X-Session-Id`、`Session-Id`、`Session_Id`、`X-Claude-Code-Session-Id`、`Thread-Id`、`Thread_Id`，Responses 还支持请求体中的 `conversation` 字符串或对象的 `id`。请确保反向代理保留相应请求头。

- 按账户、API Key、公开模型和会话 ID 隔离。新会话按原有策略分配，后续请求沿用同一目标。缺少标识或调用 embeddings 时仍按请求调度。单独提供 `previous_response_id` 或 `prompt_cache_key` 不会建立会话绑定。
- 仅在确认连接未建立且允许重试时切换。切换后主用恢复也不切回。HTTP 错误、并发已满、预算不足或已发送后超时不会触发换线。停用、暂停或移除目标后会重新选择。
- 每个网关进程最多记录 65,536 个会话，满后淘汰最久未使用的记录。空闲 60 分钟后过期，重启清空。多实例需在入口保持实例亲和。固定线路不能保证上游缓存命中，也不会在不同上游间复制对话状态。

### 1.1 `/v1/chat/completions`

请求体原样转发到上游，只改写 `model` 为上游真实模型名。流式请求会自动注入
`stream_options.include_usage=true`（站点可用 `inject_stream_usage=false` 关闭；
上游返回 400 且报 `stream_options` 时自动去掉注入重试一次）。

响应：上游响应原样返回（含错误）。

```bash
curl http://127.0.0.1:8080/v1/chat/completions \
  -H "Authorization: Bearer sk-ml-xxx" -H 'Content-Type: application/json' \
  -d '{"model":"my-gpt-4o","messages":[{"role":"user","content":"你好"}],"max_tokens":128}'
```

### 1.2 `/v1/messages`（Anthropic 协议接入）

请求按 Anthropic Messages API 格式，网关转换成 OpenAI `chat/completions` 转发到上游：

| Anthropic 字段 | 转换结果 |
|---|---|
| `system`（字符串或内容块） | 前置一条 `role=system` 消息 |
| `messages[].content`（字符串） | 原样作为 `content` |
| `text` 块 | `{"type":"text","text":...}` |
| `image` 块（base64 / url） | `{"type":"image_url","image_url":{"url":...}}` |
| `tool_use` 块（assistant） | `tool_calls[{id,type:function,function:{name,arguments}}]` |
| `tool_result` 块（user） | 单独的 `role=tool` 消息（`tool_call_id`） |
| `tools[{name,description,input_schema}]` | `tools[{type:function,function:{name,description,parameters}}]` |
| `tool_choice` `auto/any/none/tool` | `auto` / `required` / `none` / `{"type":"function",...}` |
| `max_tokens`,`temperature`,`top_p`,`stream`,`user` | 同名透传 |
| `stop_sequences` | `stop` |
| `metadata`、`thinking`、`top_k` 等 | 丢弃 |

响应转换（非流式）：OpenAI 的 `choices[0].message` → Anthropic message 对象：

```json
{
  "id": "msg_chatcmpl-1",
  "type": "message",
  "role": "assistant",
  "model": "my-gpt-4o",
  "content": [
    {"type": "text", "text": "..."},
    {"type": "tool_use", "id": "call_1", "name": "get_weather", "input": {"city": "Paris"}}
  ],
  "stop_reason": "end_turn",
  "stop_sequence": null,
  "usage": {"input_tokens": 60, "output_tokens": 20, "cache_read_input_tokens": 40}
}
```

- `stop_reason`：`stop`→`end_turn`、`length`→`max_tokens`、`tool_calls`→`tool_use`（有工具调用时必为 `tool_use`）。
- `usage` 按 Anthropic 口径：`input_tokens = prompt - 缓存命中 - 缓存写入`，
  另有 `cache_read_input_tokens` / `cache_creation_input_tokens`，三者相加=总输入。
- 深度思考模型（如 DeepSeek）的 `reasoning_content` 输出为 `{"type":"thinking","thinking":"..."}` 块。

流式响应（`stream:true`）把 OpenAI chunks 翻译成 Anthropic 事件流：

```
event: message_start        # usage.input_tokens 为预估值（上游 usage 最后一帧才到）
event: content_block_start  # text / thinking / tool_use 块的开始
event: content_block_delta  # text_delta / thinking_delta / input_json_delta
event: content_block_stop
event: message_delta        # stop_reason + 权威 usage（input/output/cache）
event: message_stop
```

错误也是 Anthropic 结构：`{"type":"error","error":{"type":..., "message":..., "code":...}}`。

```bash
curl http://127.0.0.1:8080/v1/messages \
  -H "x-api-key: sk-ml-xxx" -H 'anthropic-version: 2023-06-01' -H 'Content-Type: application/json' \
  -d '{"model":"my-gpt-4o","max_tokens":64,"messages":[{"role":"user","content":"你好"}]}'
```

### 1.3 错误响应（OpenAI 入口）

```json
{"error": {"message": "...", "type": "insufficient_quota", "param": null, "code": "insufficient_quota"}}
```

| HTTP | code | 说明 |
|---|---|---|
| 401 | `invalid_api_key` | Key 缺失或无效 |
| 403 | `key_disabled` / `key_expired` / `account_disabled` / `model_not_allowed` | 状态与权限 |
| 404 | `model_not_found` | 绑定不存在 / 已下线 |
| 402 | `insufficient_quota` | 预算不足 |
| 429 | `rate_limit_exceeded` | RPM / TPM 限流 |
| 400 | `invalid_request` | 请求不合法 |
| 502 | `upstream_unavailable` | 所有上游均失败 |
| 502 | `upstream_result_unknown` | 上游调用中断（超时/断连），结果未知，不自动换上游重试 |
| 502 | `upstream_response_too_large` | 上游响应超过 `relay.max_response_bytes`（不会返回残缺 JSON） |
| 上游状态码 | 上游错误原样透传 | 4xx/5xx |

响应头带 `X-Request-Id`，可与 `usage_logs.request_id` 对上。

### 1.4 协议矩阵（下游入口 × 上游站点）

站点有 `protocol` 字段：`openai`（默认，OpenAI 兼容）或 `anthropic`（Anthropic Messages 原生）。
网关内部统一转成 OpenAI 形状处理，因此任意组合都可用：

| 下游入口 | 上游 openai 站点 | 上游 anthropic 站点 |
|---|---|---|
| `/v1/chat/completions` | 原样转发 | 请求转成 `/v1/messages`，响应转回 `chat.completion` |
| `/v1/messages` | 请求转成 `chat/completions`，响应转回 Anthropic message | 转换为 Anthropic 请求（仍是 `/v1/messages`） |
| `/v1/responses` | 支持（需 `site_model.supports_responses`） | 不支持，选路时自动跳过该上游 |
| `/v1/completions`、`/v1/embeddings` | 原样转发 | 不支持，自动跳过 |

上游 Anthropic 站点要点：

- `base_url` 填到 `/v1`（如 `https://api.anthropic.com/v1`），网关自动补 `/messages` 路径
- 网关自动带上 `x-api-key: <站点 key>` 和 `anthropic-version: 2023-06-01`（可用站点 `headers` 覆盖）
- `max_tokens` 在 Anthropic 是必填，下游没给时用 4096 兜底
- usage 换算：上游 `input_tokens + cache_read_input_tokens + cache_creation_input_tokens` 合回
  OpenAI 的 `prompt_tokens`，缓存部分进 `prompt_tokens_details.cached_tokens` / `cache_write_tokens`
- `stop_reason` ↔ `finish_reason`：`end_turn`↔`stop`、`max_tokens`↔`length`、`tool_use`↔`tool_calls`
- 工具调用：`tools[].function.parameters` ↔ `input_schema`，`tool_calls` ↔ `tool_use` 块，`role=tool` ↔ `tool_result` 块
- 深度思考模型：`thinking` 块 ↔ `reasoning_content`

### 1.5 count_tokens

```bash
curl http://127.0.0.1:8080/v1/messages/count_tokens \
  -H "x-api-key: sk-ml-xxx" -H 'anthropic-version: 2023-06-01' -H 'Content-Type: application/json' \
  -d '{"model":"my-gpt-4o","messages":[{"role":"user","content":"hello world"}]}'
# {"input_tokens": 52}
```

本地按请求体字符数估算（`字节数 / estimate_chars_per_token + 32`），不转发上游、不计费、不占预算。

---

## 二、控制台 API（`/api/v1`）

鉴权：`POST /api/v1/auth/login` 拿 JWT，之后 `Authorization: Bearer <jwt>`。
角色：`admin`（全量）、`account`（只能看/管自己账户的数据）。

### 2.1 登录与用户

| 方法与路径 | 说明 |
|---|---|
| `POST /api/v1/auth/login` | `{username,password}（管理登录还需提供本部署专属路径末段 entry）` → `{token, expires_at, user}` |
| `GET /api/v1/auth/me` | 当前登录用户 |
| `POST /api/v1/auth/password` | `{old_password,new_password}` |
| `GET/POST /api/v1/users`、`PUT/DELETE /api/v1/users/{id}` | 控制台用户管理（admin） |

### 2.2 账户

`GET/POST /api/v1/accounts`，`PUT/DELETE /api/v1/accounts/{id}`

```json
// POST 请求体
{"name": "演示客户", "slug": "demo", "note": "备注"}
```

### 2.3 上游站点（sites）

| 方法与路径 | 说明 |
|---|---|
| `GET/POST /api/v1/sites` | 列表 / 创建 |
| `PUT/DELETE /api/v1/sites/{id}` | 更新 / 删除 |
| `POST /api/v1/sites/{id}/test` | 连通性测试（用上游 key 调 `/models`） |
| `POST /api/v1/sites/{id}/sync-models` | 拉取上游 `/models` 并落库 → `{created, existing, total}` |

```json
// POST /api/v1/sites
{
  "name": "OpenAI 主账号",
  "protocol": "openai",               // openai（默认）| anthropic
  "base_url": "https://api.openai.com/v1",
  "api_key": "sk-upstream-...",       // 加密落库，仅返回 api_key_hint 尾号
  "headers": {"X-Custom": "1"},
  "timeout_ms": 600000,
  "max_concurrency": 0,               // 0=不限
  "inject_stream_usage": true,        // 流式自动注入 include_usage
  "enabled": true
}
```

接入 Claude 官方 API：

```json
{
  "name": "Anthropic 官方",
  "protocol": "anthropic",
  "base_url": "https://api.anthropic.com/v1",
  "api_key": "sk-ant-...",
  "timeout_ms": 600000
}
```

站点字段：`name` `protocol` `base_url` `api_key` `api_key_hint` `headers` `timeout_ms` `max_concurrency`
`inject_stream_usage` `enabled` `note`。

说明：`protocol=anthropic` 时 `inject_stream_usage` 无意义（Anthropic 的 usage 本就在事件流里）；
`/test` 与 `/sync-models` 会自动改用 `x-api-key` + `anthropic-version` 探测上游 `/models`。

`base_url` 会按**出站策略**校验：默认拒绝回环/内网地址（返回 400 `invalid_request`），
自建上游需要在服务端配置 `outbound.allow_private: true` 或把主机加入 `outbound.allow_hosts`。
中转与探测使用同一策略（解析后逐 IP 校验，默认不跟随重定向）。

### 2.4 上游模型（site-models）

| 方法与路径 | 说明 |
|---|---|
| `GET /api/v1/site-models?site_id=` | 列表 |
| `POST /api/v1/site-models` | 手动新增 |
| `PUT /api/v1/site-models/{id}` | 改单价 / 上下文 / 能力 / 启用 |
| `DELETE /api/v1/site-models/{id}` | 删除 |

```json
// PUT /api/v1/site-models/{id}
{
  "upstream_name": "gpt-4o",
  "display_name": "GPT-4o",
  "context_window": 128000,
  "price_in_micro": 1000000,            // 微美元/百万 token = $1/Mtok
  "price_out_micro": 2000000,
  "price_cache_read_micro": 100000,
  "price_cache_write_micro": 1250000,
  "supports_stream": true,
  "supports_responses": true,
  "enabled": true
}
```

### 2.5 绑定层（bindings）

| 方法与路径 | 说明 |
|---|---|
| `GET/POST /api/v1/bindings` | 列表（含 targets）/ 创建 |
| `PUT/DELETE /api/v1/bindings/{id}` | 更新 / 删除 |
| `POST /api/v1/bindings/{id}/targets` | 添加目标：`{site_model_id, priority, weight, enabled}` |
| `PUT/DELETE /api/v1/bindings/{id}/targets/{tid}` | 修改 / 移除目标 |

```json
// POST /api/v1/bindings
{
  "public_name": "my-gpt-4o",          // 下游请求里的 model 名
  "description": "对外分发的模型",
  "strategy": "priority",              // priority | weighted
  "price_in_micro": null,              // 对外售价覆盖，null=用上游成本价
  "price_out_micro": null,
  "price_cache_read_micro": null,
  "price_cache_write_micro": null,
  "rpm_limit": 0,
  "tpm_limit": 0,
  "max_output_tokens_cap": 4096,       // 预授权输出上限，0=用全局默认
  "enabled": true
}
```

- `priority`：按 `priority` 升序（数字小的先用），同优先级内按 `weight` 加权随机，其余作为故障转移。
- `weighted`：完全按 `weight` 加权随机，其余顺序作为故障转移。

### 2.6 下游 Key（keys）

| 方法与路径 | 说明 |
|---|---|
| `GET /api/v1/keys` | 列表（不返回明文） |
| `POST /api/v1/keys/{id}/cc-switch` | 仅账户用户可为本账户可用 Key 签发导入凭证 `credential`。与原 Key 等权，所有使用该账户的控制台用户均可签发。共用授权、限额、到期时间和账单。停用时全部暂停，重新启用会恢复，删除原 Key 后全部失效。请勿记录或分享导入链接。 |
| `POST /api/v1/keys` | 创建 → **`{key: "sk-ml-...", data: {...}}`，明文只返回这一次** |
| `PUT /api/v1/keys/{id}` | 改名 / 启停 / 过期时间 / 限流 / 白名单 |
| `DELETE /api/v1/keys/{id}` | 删除 |

```json
// POST /api/v1/keys
{
  "account_id": 1,
  "name": "演示 Key",
  "allowed_all_bindings": true,   // false 时必须给 binding_ids
  "binding_ids": [1, 2],
  "rpm_limit": 0,
  "tpm_limit": 0,
  "expires_at": "2026-01-01T00:00:00+08:00",
  "enabled": true
}
```

#### 账户钱包

`prepaid` 和 `balance_micro` 属于账户；通过账户创建或更新接口设置 `prepaid`。同一账户下的 Key 共用余额，Key 限额独立。旧 Key 钱包接口返回 410。

#### 充值 / 调整余额（管理员）

```
POST /api/v1/accounts/{id}/topup
{"amount_micro": 5000000, "note": "2026-01 预付款"}     // 或 {"amount_usd": "5" }
// amount_micro 为负表示扣减；扣减后余额不得为负，否则 400 insufficient_balance
// → {"ok": true, "account": {...}, "balance_micro": 5000000, "entry": {...}}
```

#### 账本流水

```
GET /api/v1/accounts/{id}/ledger?page=1&page_size=50
// → {"items": [...], "total": 12, "page": 1, "page_size": 50, "balance_micro": 4999896}
```

账本条目：`id` `account_id` `key_id`（用量来源，账户充值为 0） `delta_micro`（正=入账 负=出账）`balance_after_micro` `reason`
（`topup` 充值 / `adjust` 调整 / `usage` 用量扣费 / `refund` 历史预授权退款）`ref_request_id` `note` `actor` `created_at`。冻结和释放预扣不新增账本流水；实际用量扣费只记录一次。历史流水标记 `legacy_key_snapshot=true`，余额快照仍为原 Key 口径，不能当成当时的账户余额。
预付费账户的余额不足时，中继返回 `402 insufficient_quota`（提示余额与本次需要金额）。

### 2.7 预算（budgets）

| 方法与路径 | 说明 |
|---|---|
| `GET /api/v1/budgets` | 列表，带实时 `used_micro` / `reserved_micro` / `scope_name` |
| `POST /api/v1/budgets` | 创建 `{scope, scope_id, period, unit, limit_micro, note}` |
| `PUT/DELETE /api/v1/budgets/{id}` | 改上限 / 启停 / 删除 |

- `scope`：`global`（scope_id=0）、`account`、`key`、`binding`、`site`
- `period`：`total` | `day` | `month`
- `unit`：`micro`（默认，微美元）| `tokens`（token 数，按 prompt+completion 计）
- `limit_micro`：上限数值（`unit=micro` 时是微美元，如 `20000` = $0.02；`unit=tokens` 时是 token 数）；`<=0` 视为不限
- 计价口径：`global` / `site` 按上游成本价，`account` / `key` / `binding` 按对外售价

预算对象新增字段：`unit`、`used_tokens`、`reserved_tokens`（token 口径预算的实时用量）。

### 2.10 指标

```
GET /metrics            # 管理面端口，Prometheus 文本格式（无需登录，建议仅内网/回环暴露）
```

指标清单见 README「监控」章节。

### 2.8 日志与统计

| 方法与路径 | 查询参数 |
|---|---|
| `GET /api/v1/logs` | `from` `to`（默认近 7 天）`account_id` `api_key_id` `binding_id` `site_id` `model` `status` `request_id` `endpoint` `page` `page_size`(≤500) |
| `GET /api/v1/logs/{id}` | 单条明细 |
| `GET /api/v1/stats/overview` | 同上过滤条件 → `{totals, from, to}` |
| `GET /api/v1/stats/timeseries` | 额外 `interval=hour\|day` → `{interval, points}` |
| `GET /api/v1/stats/breakdown` | 额外 `dimension=account\|key\|binding\|site\|endpoint` → `{dimension, rows}` |
| `GET /api/v1/audit-logs` | `page` `page_size` |

> 每次上游尝试（成功/失败/重试）另记在 `upstream_attempts`（`request_id` `attempt_no` `site_id` `status_code`
> `error_code` `latency_ms`），与 `usage_logs.request_id` 关联，可还原一次请求的完整上游轨迹。
> 结算失败会写入 `settle_retries` 由后台补偿（同一 `request_id` 的明细与计费幂等，不会重复扣）。

`usage_logs` 关键字段：

```
request_id, account_id, api_key_id, binding_id, site_id, site_model_id,
endpoint, stream, requested_model, upstream_model,
status_code, upstream_status, error_code, error_message,
prompt_tokens, completion_tokens, total_tokens,
cached_tokens, cache_write_tokens, reasoning_tokens, usage_estimated,
cost_micro, charged_micro, latency_ms, ttft_ms, client_ip, created_at
```

`totals` 聚合：`requests errors prompt_tokens completion_tokens total_tokens cached_tokens
cache_write_tokens reasoning_tokens cost_micro charged_micro avg_latency_ms` 等。

### 2.9 管理面错误格式

```json
{"error": {"code": "invalid_request", "message": "..."}}
```

常见：`invalid_request`(400)、`unauthorized`(401)、`forbidden`(403)、`not_found`(404)、
`in_use`(409，被引用的对象不能删)、`duplicate`(409)、`internal_error`(500)。
登录接口 `POST /api/v1/auth/login` 超限返回 429 `rate_limit_exceeded`（按 客户端 IP / 用户名 / IP+用户名 三层限流；
客户端 IP 只在请求来自 `server.trusted_proxies` 时采信 `X-Forwarded-For`）。

---

## 三、健康检查

```bash
curl http://127.0.0.1:8080/healthz
# {"db":true,"ok":true,"time":"2025-12-17T11:56:50+08:00"}
```
### 客户公告

管理员在「绑定层 → 客户公告」发布或撤下当前公告。客户首次进入客户中心时自动弹出，确认后可在模型广场顶部重新打开。每次发布生成新版本，已读状态按登录用户保存在数据库中。公告以纯文本显示。

- 登录后通过 `GET /api/v1/announcement` 获取公告，包含 `published`、`revision`、`title`、`body` 和 `read`。
- 管理员通过 `PUT /api/v1/announcement` 提交 `published: true`、标题和正文，或提交 `{"published":false}` 撤下。标题最多 100 字，正文最多 4000 字。
- 客户通过 `POST /api/v1/announcement/read` 提交当前 `revision`，响应为最新公告和已读状态。

### 模型广场分类

绑定编辑窗口支持上传不超过 2 MB 的 PNG、JPG 或 WebP。浏览器等比缩放到 96×96 透明画布后提交。绑定接口的 `logo` 为 PNG data URL，省略保留原图，空字符串恢复默认。分类按钮采用该分类首个自定义图标。未自定义的模型卡片按模型系列匹配 [Lobe Icons](https://github.com/lobehub/lobe-icons)，未匹配时显示飞鱼图标。

管理员在绑定层新建或编辑公开模型时可填写 `category`，最多 48 个字符，保留名称“全部”用于取消筛选。更新时省略该字段保留原分类，传空字符串恢复自动识别。模型广场优先使用 `GET /api/v1/catalog` 中的自定义分类，否则按公开模型名识别系列，无法识别时归入“其他”。分类与协议、关键词可组合筛选，仅统计当前账户可见的模型，不改变计价、权限或路由。

### 模型广场官方价

管理员在「绑定层 → 官方价管理」手填或导入 UTF-8 CSV。使用下载的模板，按公开模型名匹配。价格单位为美元 / 百万 Token，最多六位小数。留空会清除对应项，未列出的模型保持不变。导入后需确认保存。

```csv
公开模型,输入,输出,缓存读取,缓存写入
demo,0.50,1.00,,0.60
```

管理员可通过 `GET /api/v1/reference-prices` 按绑定 ID 读取官方价，通过 `POST /api/v1/reference-prices` 一次保存 1 至 1000 个模型。API 金额单位为微美元 / 百万 Token。每条记录覆盖全部四项，零或省略的项表示清除对比。

```json
{"items":[{"id":1,"model":"demo","price":{"In":500000,"Out":1000000,"CacheRead":0,"CacheWrite":600000}}]}
```

`GET /api/v1/catalog` 对已配置的模型返回 `reference_price`。折数为账户实际单价除以对应官方价再乘以 10。官方价不应用账户倍率，也不参与预授权和结算。

### 每日分时定价

管理员在「绑定层 → 分时定价」为每个公开模型单独设置。每日按北京时间（UTC+8）重复，精确到分钟，包含开始时间，不包含结束时间。允许跨午夜，禁止重叠或起止时间相同。未覆盖的时间使用常规价。每段独立设置四个正数售价，再应用账户倍率。免费模型仍免费，上游成本和官方价不变。

管理员通过 `GET /api/v1/bindings/{id}/price-windows` 查看时段，使用 `PUT` 整体替换。金额单位为微美元 / 百万 Token。发送 `{"windows":[]}` 恢复全天常规售价。

```json
{"windows":[{"start":"23:00","end":"07:00","price":{"In":80000,"Out":160000,"CacheRead":40000,"CacheWrite":100000}}]}
```

请求进入网关时锁定时段，预扣、跨时段流式响应与最终结算沿用同一价格。目录的 `price` 是当前账户单价，`period` 为命中的时段，`windows` 是全天各时段的账户单价，`regular_price` 为其余时间的常规账户单价。管理端改价后已有路由缓存最长约 2 秒更新。

### 模型备用组与监测

绑定目标的 `backup` 为 `false`（主用，默认）或 `true`（备用），创建和更新目标时可传入，更新省略时保留原组。路由优先选择未确认故障的主用目标，再选择未确认故障的备用目标；组内沿用绑定策略。已确认故障的目标排在后面。切换受 `relay.max_retries` 和总超时限制；结果未知的请求不重放。

管理员通过 `GET /api/v1/model-health` 查看各上游模型的状态，`items` 以 `site_model_id` 为键。近两分钟的真实请求优先展示，`ok` 表示收到成功响应，`down` 表示请求异常。耗时记录到收到响应，流式请求不包含后续输出时间。此时可通过 `probe` 查看独立的列表探测结果。

没有近期有效请求记录时，顶层展示列表探测结果。每 30 秒查询一次 `/models`，最长等待 10 秒。`listed` 表示列表可见，`timeout` 表示探测超时，`unknown` 表示无法确认。列表异常不会降低调度优先级。真实请求失败后至少等待 30 秒，后续探测重新列出该模型时允许恢复尝试。列表探测不发起推理。两类记录均保存在当前进程，有效期为两分钟。
