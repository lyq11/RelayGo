-- 0004_key_ledger.sql  Key 预付费余额与账本

-- 预付费模式：先充值后扣费（走余额），与 budgets 互不影响（可同时生效）
ALTER TABLE api_keys ADD COLUMN prepaid TINYINT NOT NULL DEFAULT 0 COMMENT '1=预付费余额模式';

-- 余额（实时，原子扣减/退还用）
CREATE TABLE IF NOT EXISTS key_balances (
  key_id        BIGINT UNSIGNED NOT NULL,
  balance_micro BIGINT          NOT NULL DEFAULT 0,
  updated_at    DATETIME(3)     NOT NULL DEFAULT CURRENT_TIMESTAMP(3) ON UPDATE CURRENT_TIMESTAMP(3),
  PRIMARY KEY (key_id)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_unicode_ci;

-- 账本（append-only）：topup 充值 / adjust 调整 / usage 用量扣费 / refund 预授权释放退款
CREATE TABLE IF NOT EXISTS ledger (
  id                  BIGINT UNSIGNED NOT NULL AUTO_INCREMENT,
  key_id              BIGINT UNSIGNED NOT NULL,
  delta_micro         BIGINT          NOT NULL COMMENT '正=入账 负=出账',
  balance_after_micro BIGINT          NOT NULL DEFAULT 0 COMMENT '变动后余额快照',
  reason              VARCHAR(32)     NOT NULL,
  ref_request_id      VARCHAR(64)     NOT NULL DEFAULT '',
  note                VARCHAR(255)    NOT NULL DEFAULT '',
  actor               VARCHAR(64)     NOT NULL DEFAULT '',
  created_at          DATETIME(3)     NOT NULL DEFAULT CURRENT_TIMESTAMP(3),
  PRIMARY KEY (id),
  KEY idx_ledger_key (key_id, id),
  KEY idx_ledger_request (ref_request_id)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_unicode_ci;
