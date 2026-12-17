-- 0002_site_protocol.sql
-- 上游站点协议：openai = OpenAI 兼容（默认），anthropic = Anthropic Messages API 原生
ALTER TABLE sites
  ADD COLUMN protocol VARCHAR(16) NOT NULL DEFAULT 'openai' COMMENT 'openai | anthropic' AFTER name;
