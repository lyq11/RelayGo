CREATE TABLE IF NOT EXISTS binding_price_windows (
  binding_id BIGINT UNSIGNED NOT NULL PRIMARY KEY,
  windows_json JSON NOT NULL,
  FOREIGN KEY (binding_id) REFERENCES bindings(id) ON DELETE CASCADE
) ENGINE=InnoDB;
