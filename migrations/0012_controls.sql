ALTER TABLE accounts ADD COLUMN access_policy JSON NULL;
ALTER TABLE console_users ADD COLUMN session_version BIGINT NOT NULL DEFAULT 0;
ALTER TABLE api_keys ADD COLUMN admin_disabled BOOLEAN NOT NULL DEFAULT FALSE;
UPDATE api_keys SET admin_disabled=1 WHERE enabled=0;
CREATE TABLE IF NOT EXISTS rate_buckets (
 bucket VARCHAR(128) CHARACTER SET ascii PRIMARY KEY,
 tokens DOUBLE NOT NULL,
 touched DATETIME(6) NOT NULL,
 INDEX(touched)
) ENGINE=InnoDB;
CREATE TABLE IF NOT EXISTS site_slots (
 site_id BIGINT NOT NULL,
 request_id VARCHAR(80) CHARACTER SET ascii NOT NULL,
 expires DATETIME(6) NOT NULL,
 PRIMARY KEY(site_id,request_id), INDEX(site_id,expires)
) ENGINE=InnoDB;
