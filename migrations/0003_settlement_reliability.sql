-- 0003_settlement_reliability.sql
-- F03/F07：结算幂等、结算失败重试队列、上游尝试记录

-- ① 一个 request_id 只允许一条用量明细（结算幂等的基础约束）。
--    历史数据里若存在重复 request_id 会在此步报错，需先人工去重。
ALTER TABLE usage_logs ADD UNIQUE KEY uk_usage_logs_request (request_id);

-- ② 结算失败重试队列：Settle 终态失败时把完整结算数据落库，由后台任务重试补偿。
CREATE TABLE IF NOT EXISTS settle_retries (
  id            BIGINT UNSIGNED NOT NULL AUTO_INCREMENT,
  request_id    VARCHAR(64)     NOT NULL,
  payload       MEDIUMTEXT      NOT NULL COMMENT 'store.SettleRequest 的 JSON',
  attempts      INT             NOT NULL DEFAULT 0,
  last_error    VARCHAR(512)    NOT NULL DEFAULT '',
  next_retry_at DATETIME(3)     NOT NULL DEFAULT CURRENT_TIMESTAMP(3),
  created_at    DATETIME(3)     NOT NULL DEFAULT CURRENT_TIMESTAMP(3),
  updated_at    DATETIME(3)     NOT NULL DEFAULT CURRENT_TIMESTAMP(3) ON UPDATE CURRENT_TIMESTAMP(3),
  PRIMARY KEY (id),
  UNIQUE KEY uk_settle_retries_request (request_id),
  KEY idx_settle_retries_next (next_retry_at)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_unicode_ci;

-- ③ 上游尝试记录：一次下游请求可能对多个候选/多次尝试，逐条落库便于排查与对账。
CREATE TABLE IF NOT EXISTS upstream_attempts (
  id            BIGINT UNSIGNED NOT NULL AUTO_INCREMENT,
  request_id    VARCHAR(64)     NOT NULL,
  attempt_no    INT             NOT NULL DEFAULT 1,
  site_id       BIGINT UNSIGNED NOT NULL DEFAULT 0,
  site_model_id BIGINT UNSIGNED NOT NULL DEFAULT 0,
  endpoint      VARCHAR(32)     NOT NULL DEFAULT '',
  stream        TINYINT         NOT NULL DEFAULT 0,
  status_code   INT             NOT NULL DEFAULT 0,
  error_code    VARCHAR(64)     NOT NULL DEFAULT '',
  error_message VARCHAR(512)    NOT NULL DEFAULT '',
  latency_ms    INT             NOT NULL DEFAULT 0,
  created_at    DATETIME(3)     NOT NULL DEFAULT CURRENT_TIMESTAMP(3),
  PRIMARY KEY (id),
  KEY idx_attempts_request (request_id),
  KEY idx_attempts_created (created_at)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_unicode_ci;
