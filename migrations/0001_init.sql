-- 0001_init.sql  modles 中转网关初始表结构
-- 兼容 MySQL 8.0 / MariaDB 10.11 (InnoDB, utf8mb4)

CREATE TABLE IF NOT EXISTS accounts (
  id            BIGINT UNSIGNED NOT NULL AUTO_INCREMENT,
  name          VARCHAR(128)    NOT NULL,
  slug          VARCHAR(64)     NOT NULL,
  status        TINYINT         NOT NULL DEFAULT 1 COMMENT '1启用 0停用',
  note          VARCHAR(255)    NOT NULL DEFAULT '',
  created_at    DATETIME(3)     NOT NULL DEFAULT CURRENT_TIMESTAMP(3),
  updated_at    DATETIME(3)     NOT NULL DEFAULT CURRENT_TIMESTAMP(3) ON UPDATE CURRENT_TIMESTAMP(3),
  PRIMARY KEY (id),
  UNIQUE KEY uk_accounts_slug (slug)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_unicode_ci;

CREATE TABLE IF NOT EXISTS console_users (
  id            BIGINT UNSIGNED NOT NULL AUTO_INCREMENT,
  username      VARCHAR(64)     NOT NULL,
  password_hash VARCHAR(255)    NOT NULL,
  role          VARCHAR(16)     NOT NULL DEFAULT 'account' COMMENT 'admin | account',
  account_id    BIGINT UNSIGNED NULL COMMENT 'role=account 时绑定的账户',
  status        TINYINT         NOT NULL DEFAULT 1,
  last_login_at DATETIME(3)     NULL,
  created_at    DATETIME(3)     NOT NULL DEFAULT CURRENT_TIMESTAMP(3),
  updated_at    DATETIME(3)     NOT NULL DEFAULT CURRENT_TIMESTAMP(3) ON UPDATE CURRENT_TIMESTAMP(3),
  PRIMARY KEY (id),
  UNIQUE KEY uk_console_users_username (username),
  KEY idx_console_users_account (account_id)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_unicode_ci;

-- ============================ 上游层 ============================

CREATE TABLE IF NOT EXISTS sites (
  id                 BIGINT UNSIGNED NOT NULL AUTO_INCREMENT,
  name               VARCHAR(128)    NOT NULL,
  base_url           VARCHAR(512)    NOT NULL COMMENT '如 https://api.openai.com/v1',
  api_key_enc        VARBINARY(2048) NULL     COMMENT '上游 key，AES-256-GCM 加密',
  api_key_hint       VARCHAR(64)     NOT NULL DEFAULT '' COMMENT '展示用尾号',
  headers            TEXT            NULL     COMMENT 'JSON: 额外透传请求头',
  timeout_ms         INT             NOT NULL DEFAULT 600000,
  max_concurrency    INT             NOT NULL DEFAULT 0 COMMENT '0=不限',
  inject_stream_usage TINYINT        NOT NULL DEFAULT 1 COMMENT '流式自动注入 include_usage',
  enabled            TINYINT         NOT NULL DEFAULT 1,
  note               VARCHAR(255)    NOT NULL DEFAULT '',
  created_at         DATETIME(3)     NOT NULL DEFAULT CURRENT_TIMESTAMP(3),
  updated_at         DATETIME(3)     NOT NULL DEFAULT CURRENT_TIMESTAMP(3) ON UPDATE CURRENT_TIMESTAMP(3),
  PRIMARY KEY (id),
  UNIQUE KEY uk_sites_name (name)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_unicode_ci;

CREATE TABLE IF NOT EXISTS site_models (
  id                      BIGINT UNSIGNED NOT NULL AUTO_INCREMENT,
  site_id                 BIGINT UNSIGNED NOT NULL,
  upstream_name           VARCHAR(191)    NOT NULL COMMENT '上游真实 model 名',
  display_name            VARCHAR(191)    NOT NULL DEFAULT '',
  context_window          INT             NOT NULL DEFAULT 0,
  price_in_micro          BIGINT          NOT NULL DEFAULT 0 COMMENT '微美元/百万token',
  price_out_micro         BIGINT          NOT NULL DEFAULT 0,
  price_cache_read_micro  BIGINT          NOT NULL DEFAULT 0,
  price_cache_write_micro BIGINT          NOT NULL DEFAULT 0,
  supports_stream         TINYINT         NOT NULL DEFAULT 1,
  supports_responses      TINYINT         NOT NULL DEFAULT 1,
  enabled                 TINYINT         NOT NULL DEFAULT 1,
  created_at              DATETIME(3)     NOT NULL DEFAULT CURRENT_TIMESTAMP(3),
  updated_at              DATETIME(3)     NOT NULL DEFAULT CURRENT_TIMESTAMP(3) ON UPDATE CURRENT_TIMESTAMP(3),
  PRIMARY KEY (id),
  UNIQUE KEY uk_site_models (site_id, upstream_name),
  KEY idx_site_models_site (site_id)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_unicode_ci;

-- ============================ 绑定层 ============================

CREATE TABLE IF NOT EXISTS bindings (
  id                       BIGINT UNSIGNED NOT NULL AUTO_INCREMENT,
  public_name              VARCHAR(191)    NOT NULL COMMENT '对外模型名(下游请求里的 model)',
  description              VARCHAR(255)    NOT NULL DEFAULT '',
  strategy                 VARCHAR(16)     NOT NULL DEFAULT 'priority' COMMENT 'priority | weighted',
  price_in_micro           BIGINT          NULL COMMENT '对外售价覆盖，NULL=用上游成本价',
  price_out_micro          BIGINT          NULL,
  price_cache_read_micro   BIGINT          NULL,
  price_cache_write_micro  BIGINT          NULL,
  rpm_limit                INT             NOT NULL DEFAULT 0,
  tpm_limit                INT             NOT NULL DEFAULT 0,
  max_output_tokens_cap    INT             NOT NULL DEFAULT 0 COMMENT '预授权用输出上限，0=默认4096',
  enabled                  TINYINT         NOT NULL DEFAULT 1,
  created_at               DATETIME(3)     NOT NULL DEFAULT CURRENT_TIMESTAMP(3),
  updated_at               DATETIME(3)     NOT NULL DEFAULT CURRENT_TIMESTAMP(3) ON UPDATE CURRENT_TIMESTAMP(3),
  PRIMARY KEY (id),
  UNIQUE KEY uk_bindings_public_name (public_name)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_unicode_ci;

CREATE TABLE IF NOT EXISTS binding_targets (
  id            BIGINT UNSIGNED NOT NULL AUTO_INCREMENT,
  binding_id    BIGINT UNSIGNED NOT NULL,
  site_model_id BIGINT UNSIGNED NOT NULL,
  priority      INT             NOT NULL DEFAULT 0 COMMENT '数字小的优先',
  weight        INT             NOT NULL DEFAULT 1,
  enabled       TINYINT         NOT NULL DEFAULT 1,
  created_at    DATETIME(3)     NOT NULL DEFAULT CURRENT_TIMESTAMP(3),
  PRIMARY KEY (id),
  UNIQUE KEY uk_binding_targets (binding_id, site_model_id),
  KEY idx_binding_targets_site_model (site_model_id)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_unicode_ci;

-- ============================ 下游层 ============================

CREATE TABLE IF NOT EXISTS api_keys (
  id                   BIGINT UNSIGNED NOT NULL AUTO_INCREMENT,
  account_id           BIGINT UNSIGNED NOT NULL,
  name                 VARCHAR(128)    NOT NULL,
  key_prefix           VARCHAR(32)     NOT NULL DEFAULT '',
  key_last4            VARCHAR(8)      NOT NULL DEFAULT '',
  key_hash             CHAR(64)        NOT NULL COMMENT 'sha256(secret) hex',
  enabled              TINYINT         NOT NULL DEFAULT 1,
  expires_at           DATETIME(3)     NULL,
  allowed_all_bindings TINYINT         NOT NULL DEFAULT 1,
  rpm_limit            INT             NOT NULL DEFAULT 0,
  tpm_limit            INT             NOT NULL DEFAULT 0,
  last_used_at         DATETIME(3)     NULL,
  created_at           DATETIME(3)     NOT NULL DEFAULT CURRENT_TIMESTAMP(3),
  updated_at           DATETIME(3)     NOT NULL DEFAULT CURRENT_TIMESTAMP(3) ON UPDATE CURRENT_TIMESTAMP(3),
  PRIMARY KEY (id),
  UNIQUE KEY uk_api_keys_hash (key_hash),
  KEY idx_api_keys_account (account_id)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_unicode_ci;

CREATE TABLE IF NOT EXISTS api_key_bindings (
  api_key_id BIGINT UNSIGNED NOT NULL,
  binding_id BIGINT UNSIGNED NOT NULL,
  PRIMARY KEY (api_key_id, binding_id),
  KEY idx_akb_binding (binding_id)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_unicode_ci;

-- ============================ 计量 / 预算 ============================

CREATE TABLE IF NOT EXISTS budgets (
  id           BIGINT UNSIGNED NOT NULL AUTO_INCREMENT,
  scope        VARCHAR(16)     NOT NULL COMMENT 'global | account | key | binding | site',
  scope_id     BIGINT UNSIGNED NOT NULL DEFAULT 0,
  period       VARCHAR(16)     NOT NULL DEFAULT 'total' COMMENT 'total | day | month',
  limit_micro  BIGINT          NOT NULL COMMENT '上限，微美元',
  enabled      TINYINT         NOT NULL DEFAULT 1,
  note         VARCHAR(255)    NOT NULL DEFAULT '',
  created_at   DATETIME(3)     NOT NULL DEFAULT CURRENT_TIMESTAMP(3),
  updated_at   DATETIME(3)     NOT NULL DEFAULT CURRENT_TIMESTAMP(3) ON UPDATE CURRENT_TIMESTAMP(3),
  PRIMARY KEY (id),
  UNIQUE KEY uk_budgets (scope, scope_id, period)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_unicode_ci;

-- 计数器：每个 (scope, scope_id, period_key) 一行，预授权/结算都在这上面做原子加减
CREATE TABLE IF NOT EXISTS counters (
  scope         VARCHAR(16)     NOT NULL,
  scope_id      BIGINT UNSIGNED NOT NULL DEFAULT 0,
  period_key    VARCHAR(16)     NOT NULL COMMENT "'*'=总量, 'YYYY-MM-DD'=日, 'YYYY-MM'=月",
  used_micro    BIGINT          NOT NULL DEFAULT 0,
  reserved_micro BIGINT         NOT NULL DEFAULT 0,
  prompt_tokens BIGINT          NOT NULL DEFAULT 0,
  completion_tokens BIGINT      NOT NULL DEFAULT 0,
  cached_tokens BIGINT          NOT NULL DEFAULT 0,
  cache_write_tokens BIGINT     NOT NULL DEFAULT 0,
  updated_at    DATETIME(3)     NOT NULL DEFAULT CURRENT_TIMESTAMP(3) ON UPDATE CURRENT_TIMESTAMP(3),
  PRIMARY KEY (scope, scope_id, period_key)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_unicode_ci;

-- 一次请求的预授权记录（结算/释放按它回滚）
CREATE TABLE IF NOT EXISTS quota_reservations (
  id           BIGINT UNSIGNED NOT NULL AUTO_INCREMENT,
  request_id   VARCHAR(64)     NOT NULL,
  scope        VARCHAR(16)     NOT NULL,
  scope_id     BIGINT UNSIGNED NOT NULL DEFAULT 0,
  period_key   VARCHAR(16)     NOT NULL,
  amount_micro BIGINT          NOT NULL,
  state        TINYINT         NOT NULL DEFAULT 0 COMMENT '0持有 1已结算 2已释放',
  created_at   DATETIME(3)     NOT NULL DEFAULT CURRENT_TIMESTAMP(3),
  closed_at    DATETIME(3)     NULL,
  PRIMARY KEY (id),
  KEY idx_reservations_request (request_id),
  KEY idx_reservations_state (state)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_unicode_ci;

-- ============================ 日志 / 统计 ============================

CREATE TABLE IF NOT EXISTS usage_logs (
  id                 BIGINT UNSIGNED NOT NULL AUTO_INCREMENT,
  request_id         VARCHAR(64)     NOT NULL,
  account_id         BIGINT UNSIGNED NOT NULL DEFAULT 0,
  api_key_id         BIGINT UNSIGNED NOT NULL DEFAULT 0,
  binding_id         BIGINT UNSIGNED NOT NULL DEFAULT 0,
  site_id            BIGINT UNSIGNED NOT NULL DEFAULT 0,
  site_model_id      BIGINT UNSIGNED NOT NULL DEFAULT 0,
  endpoint           VARCHAR(32)     NOT NULL DEFAULT '',
  stream             TINYINT         NOT NULL DEFAULT 0,
  requested_model    VARCHAR(191)    NOT NULL DEFAULT '',
  upstream_model     VARCHAR(191)    NOT NULL DEFAULT '',
  status_code        INT             NOT NULL DEFAULT 0,
  upstream_status    INT             NOT NULL DEFAULT 0,
  error_code         VARCHAR(64)     NOT NULL DEFAULT '',
  error_message      VARCHAR(512)    NOT NULL DEFAULT '',
  prompt_tokens      BIGINT          NOT NULL DEFAULT 0,
  completion_tokens  BIGINT          NOT NULL DEFAULT 0,
  total_tokens       BIGINT          NOT NULL DEFAULT 0,
  cached_tokens      BIGINT          NOT NULL DEFAULT 0,
  cache_write_tokens BIGINT          NOT NULL DEFAULT 0,
  reasoning_tokens   BIGINT          NOT NULL DEFAULT 0,
  usage_estimated    TINYINT         NOT NULL DEFAULT 0,
  cost_micro         BIGINT          NOT NULL DEFAULT 0 COMMENT '上游成本',
  charged_micro      BIGINT          NOT NULL DEFAULT 0 COMMENT '对外扣费',
  latency_ms         INT             NOT NULL DEFAULT 0,
  ttft_ms            INT             NOT NULL DEFAULT 0,
  client_ip          VARCHAR(64)     NOT NULL DEFAULT '',
  created_at         DATETIME(3)     NOT NULL DEFAULT CURRENT_TIMESTAMP(3),
  PRIMARY KEY (id),
  KEY idx_logs_created (created_at),
  KEY idx_logs_request (request_id),
  KEY idx_logs_account_created (account_id, created_at),
  KEY idx_logs_key_created (api_key_id, created_at),
  KEY idx_logs_binding_created (binding_id, created_at),
  KEY idx_logs_site_created (site_id, created_at)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_unicode_ci;

-- 日聚合：控制台趋势图/报表直接读它，避免扫全量明细
CREATE TABLE IF NOT EXISTS usage_daily (
  day               DATE            NOT NULL,
  account_id        BIGINT UNSIGNED NOT NULL,
  api_key_id        BIGINT UNSIGNED NOT NULL,
  binding_id        BIGINT UNSIGNED NOT NULL,
  site_id           BIGINT UNSIGNED NOT NULL,
  requests          BIGINT          NOT NULL DEFAULT 0,
  errors            BIGINT          NOT NULL DEFAULT 0,
  prompt_tokens     BIGINT          NOT NULL DEFAULT 0,
  completion_tokens BIGINT          NOT NULL DEFAULT 0,
  cached_tokens     BIGINT          NOT NULL DEFAULT 0,
  cost_micro        BIGINT          NOT NULL DEFAULT 0,
  charged_micro     BIGINT          NOT NULL DEFAULT 0,
  PRIMARY KEY (day, account_id, api_key_id, binding_id, site_id),
  KEY idx_daily_account (account_id, day),
  KEY idx_daily_key (api_key_id, day),
  KEY idx_daily_binding (binding_id, day)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_unicode_ci;

-- 审计日志（控制台操作）
CREATE TABLE IF NOT EXISTS audit_logs (
  id          BIGINT UNSIGNED NOT NULL AUTO_INCREMENT,
  actor_id    BIGINT UNSIGNED NOT NULL DEFAULT 0,
  actor_name  VARCHAR(64)     NOT NULL DEFAULT '',
  action      VARCHAR(64)     NOT NULL,
  target      VARCHAR(64)     NOT NULL DEFAULT '',
  target_id   BIGINT UNSIGNED NOT NULL DEFAULT 0,
  detail      VARCHAR(512)    NOT NULL DEFAULT '',
  ip          VARCHAR(64)     NOT NULL DEFAULT '',
  created_at  DATETIME(3)     NOT NULL DEFAULT CURRENT_TIMESTAMP(3),
  PRIMARY KEY (id),
  KEY idx_audit_created (created_at)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_unicode_ci;
