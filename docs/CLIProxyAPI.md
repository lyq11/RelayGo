# 在飞鱼管理 CLIProxyAPI 账号

管理员打开「上游接入 → 本地上游」。飞鱼连接一个已运行的 CLIProxyAPI 实例。凭证文件由 CLIProxyAPI 管理，飞鱼不下载认证文件，也无需数据库迁移。

## 服务端配置

两项配置都设置在飞鱼进程。使用仓库 Compose 时可在私有 `.env` 中设置，修改后重新创建 gateway 容器。不要提交密钥。

| 环境变量 | YAML 配置项 | 值 |
| --- | --- | --- |
| MODLES_CLIPROXY_URL | cliproxy.base_url | 默认 `http://127.0.0.1:8317`，只填服务根地址 |
| MODLES_CLIPROXY_KEY | cliproxy.management_key | CLIProxyAPI 管理密钥原值，留空关闭。不要填 bcrypt 哈希或模型请求用的 API Key |

- 同机直接运行时使用回环地址。CLIProxyAPI 的管理密钥设置见 [v8 管理文档](https://help.router-for.me/management/apiv8)。旧版配置见 [v0 管理文档](https://help.router-for.me/management/api)。
- 两个容器要加入同一个受信任的私有网络。例如 CLIProxyAPI 服务名为 cliproxy 时，使用 `http://cliproxy:8317`。容器内的 127.0.0.1 只指向当前容器。若 CLIProxyAPI 视访问来源为远程，先限制管理接口只能由飞鱼所在私网访问，再按版本设置 management.allow-remote 或 remote-management.allow-remote。跨不可信网络必须使用 HTTPS。不要通过反向代理公开管理路径。
- 飞鱼会先读取 v8 的 credentials，仅当该读取返回 404 时再试 v0 的 auth-files。旧版不一定具备所有功能。上游返回 401/403 时检查密钥和来源限制，404 时先确认已启用管理接口。
- 这里的配置只用于管理账号。实际模型调用还需在「站点」配置 CLIProxyAPI 的 OpenAI 兼容地址和调用密钥，按需在 outbound.allow_hosts 中精确放行该内网主机。然后同步模型并设置绑定。管理密钥不可填入站点调用密钥。

## 授权和日常管理

1. 选择服务商，点击「发起授权」和「打开授权页」，在服务商页面完成登录。设备码流程按页面提示输入设备码。
2. 保持飞鱼页面打开。若跳转到浏览器本机的 localhost 后无法访问，可复制该页地址栏里的完整回调 URL，贴回原授权会话并提交。飞鱼校验 state 后只转交授权码和对应会话信息，不访问回调地址。不要把回调 URL 发给其他人。
3. 飞鱼每 2.5 秒检查一次授权进度，最长等待 10 分钟。结束后核对列表。v8 支持取消会话，v0 只能停止本地等待。关闭页面不会自动撤销已经建立的会话。
4. 「查额度」按需读取该账号的上游配额。进度条展示剩余比例，重置时间按浏览器本地时区显示。Codex 可展示主、次窗口、代码审查和积分，Claude 可展示 5 小时、周及分模型窗口。其他已适配格式包括 Antigravity、Gemini CLI、Kimi 和 xAI。具体字段取决于服务商、订阅类型及管理接口版本。Google 系列查询需要列表提供项目 ID。无数据、授权失败或限流时不推算剩余值。查询结果不参与飞鱼余额、扣费或自动调度。
5. 可先停用账号，恢复时点击启用。删除会移除 CLIProxyAPI 的本地认证文件，重新使用需再次授权。运行时记录只读。飞鱼会记录授权与修改操作，不记录回调地址、授权码或原始上游响应。

额度查询通过 CLIProxyAPI 的 api-call 完成，只允许服务端预设的服务商目标。参考 [管理中心额度模块](https://github.com/router-for-me/Cli-Proxy-API-Management-Center/tree/main/src/features/quota/providers)。服务商变更响应格式时可能需要更新适配器。
