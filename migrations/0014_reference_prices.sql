CREATE TABLE IF NOT EXISTS binding_reference_prices (
  binding_id BIGINT UNSIGNED NOT NULL PRIMARY KEY,
  input_micro BIGINT NOT NULL,
  output_micro BIGINT NOT NULL,
  read_micro BIGINT NOT NULL,
  write_micro BIGINT NOT NULL,
  FOREIGN KEY (binding_id) REFERENCES bindings(id) ON DELETE CASCADE
) ENGINE=InnoDB;
