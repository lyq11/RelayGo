-- 0005_budget_units.sql  预算支持按 token 计量（unit=tokens），与金额（unit=micro）并存

ALTER TABLE budgets ADD COLUMN unit VARCHAR(16) NOT NULL DEFAULT 'micro' COMMENT 'micro=微美元 tokens=token 数';

ALTER TABLE counters
  ADD COLUMN used_tokens    BIGINT NOT NULL DEFAULT 0,
  ADD COLUMN reserved_tokens BIGINT NOT NULL DEFAULT 0;

ALTER TABLE quota_reservations
  ADD COLUMN unit          VARCHAR(16) NOT NULL DEFAULT 'micro' COMMENT 'micro | tokens',
  ADD COLUMN amount_tokens BIGINT      NOT NULL DEFAULT 0;
