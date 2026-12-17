ALTER TABLE bindings ADD COLUMN category VARCHAR(48) NOT NULL DEFAULT '' COMMENT '模型广场分类，空值按公开名称自动识别';
