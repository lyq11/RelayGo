# RelayGo · 飞鱼网关自动部署

## Docker Compose 本地启动

执行 `bash scripts/deploy.sh`。默认在本机 8081 开放控制台、8080 开放 API。数据库仅在 Compose 网络内可用，由 MySQL 镜像创建专用用户和库，无需运行本机建库脚本。

- 使用 `docker compose ps` 检查状态，`docker compose logs gateway` 查看网关日志。
- 初始管理账号为 `admin`，首次密码见 `.env`。该文件包含数据库密码和加密密钥，需与数据卷一起妥善备份，禁止提交或公开。
- 停机使用 `docker compose down`。升级前先停止写入并备份，验证恢复后再从新版本运行脚本。开发模式只用于本机，勿直接发布到公网。

## 获取本部署的管理入口

网站根目录只展示客户首页。部署者在受信任的终端中执行下面与部署方式对应的命令，得到专属路径，将它接在控制台域名和端口之后并保存为私人书签。

```bash
# Docker Compose
docker compose exec -T gateway /usr/local/bin/gateway -admin-entry
# 本机部署，使用与网关完全相同的配置文件和环境变量
./bin/gateway -config config.yaml -admin-entry
# 本机审查脚本，保持启动时的环境变量
MODLES_ENV=dev ./bin/gateway -config config.example.yaml -admin-entry
```

命令不连接数据库。入口根据当前部署的 JWT 签名密钥派生，更换该密钥时入口也会变更。不要公开终端输出、浏览器历史或登录请求体。入口校验之外仍需输入管理账号和密码。公网运行时请使用 HTTPS，并对管理操作实施访问控制。

## 1. 本地审查：构建、启动、验收

准备 Linux/macOS 或 WSL、Bash、Go（按 `go.mod`，当前为 1.27.5）、Node.js/npm（建议 Node.js 24.15+ 或 26）、OpenSSL、curl，以及可访问的本地 MySQL/MariaDB。依赖首次安装需要能访问 npm 和 Go 模块源。当前版本的数据库迁移已在 MySQL 8.4 上验收；部署到其他数据库版本前先演练。

如使用同机 MySQL 8.4，可以通过 `mysql -u root -p < scripts/mysql/init.sql` 创建 `relaygo` 数据库和专用用户。脚本会显示一次随机密码，请立即保存。若已有数据库与用户则跳过此步。应用会通过 `schema_migrations` 记录升级进度，不要手工重复执行迁移 SQL。

在项目根目录构建。

```bash
bash scripts/deploy-local.sh build
```

脚本先执行 `npm ci` 和前端构建，再将 `web/dist` 嵌入网关，产出 `bin/gateway`、`bin/migrate`。这一步不连接数据库。

在同一终端设置本地配置并启动。输入 DSN 时包含 `parseTime=true`，例如 `relaygo:本地密码@tcp(127.0.0.1:3306)/relaygo?parseTime=true&loc=Local&charset=utf8mb4`。

```bash
read -rsp '本地审查库 DSN: ' MODLES_DSN; printf '\n'
read -rsp '本地初始管理员密码: ' MODLES_ADMIN_PASSWORD; printf '\n'
export MODLES_DSN MODLES_ADMIN_PASSWORD
export MODLES_JWT_SECRET="$(openssl rand -hex 32)"
export MODLES_KEY_SECRET="$(openssl rand -hex 32)"
bash scripts/deploy-local.sh run
```

首次启动会迁移审查库；仅在没有控制台用户时用配置创建管理员（示例用户名 `admin`）。启动脚本强制绑定回环地址，不可作为公网服务。可用 `RELAYGO_RELAY_PORT` 和 `RELAYGO_ADMIN_PORT` 换端口。若复用本地库，保留原 `MODLES_KEY_SECRET`，否则之前的上游密钥无法解密、原下游 Key 无法鉴权；更换 JWT 密钥会使原登录令牌失效。不要把密码或密钥提交到仓库。

另开终端验收：

```bash
curl -fsS http://127.0.0.1:8080/healthz
curl -fsS http://127.0.0.1:8081/healthz
```

浏览器打开 `http://127.0.0.1:8081/`；推理接口在 `http://127.0.0.1:8080/v1/`。可创建一个账户和两把 Key，检查余额归账户、Key 限额独立。前台按 `Ctrl+C` 停止，不会删除审查库。

### 跑回归

使用**另外的**独立测试数据库，不能与审查库或业务库共用：集成测试会清表。`MODLES_TEST_DSN` 的库名须包含 `test`；账户钱包旧库迁移回归还需设置 `MODLES_WALLET_MIGRATION_TEST_DSN`，指向另一个全空、库名以 `modles_test_` 开头的数据库；它会构造旧表并实际升级。每轮之后自行删除一次性测试库。

```bash
# 先在当前 shell 设置上述两个 DSN
bash scripts/test.sh
```

## 2. 已有环境升级：先停旧写入，再迁移

1. 在构建机运行 `bash scripts/deploy-local.sh build`，保留上一版本二进制与部署配置。目标架构不同则在对应构建环境构建；不要直接复制本机产物当跨平台二进制。
2. 在目标数据库同版本的副本上演练备份、恢复与迁移。核对旧 Key 可用余额、冻结、待补账和迁移后的账户余额；不要直接用生产库做回归。
3. 准备从 `config.example.yaml` 派生的生产配置：保持 `prod`，将 `db.auto_migrate` 设为 `false`，管理面用独立的回环/私网监听，使用真实 TLS 或 TLS 终止代理，并保留原有密钥。服务和迁移命令通过受控环境注入同一套 `MODLES_*` 配置；不能只声明有 TLS 代理而不部署它。生产启动交给现有服务管理器，不用本地 `run` 模式。
4. 暂停入口流量、等待请求完成或记录未完成请求，停止所有旧网关副本和写入任务。写入全停后做一致性备份，并记录待结算项。**旧版与新版不能混写。**
5. 用新版的迁移程序执行一次（替换成真实生产配置路径，先核对 DSN）：`./bin/migrate -config /etc/relaygo/config.yaml`。迁移失败就停止发布，检查日志和数据库状态；不要自行删改迁移版本记录或直接恢复旧进程写入。
6. 迁移成功后用服务管理器启动新版 `./bin/gateway -config /etc/relaygo/config.yaml`，先验收 `/healthz`、控制台登录和受控推理，核对账户钱包、冻结、补偿、账本后再恢复流量。
7. 需要回退时先停止所有新版写入。不要只换回旧二进制；应按演练方案恢复与旧程序匹配的数据库及配置。已经接受新版流量时，恢复备份会丢弃备份之后的写入，须先对账并制定补录方案。
