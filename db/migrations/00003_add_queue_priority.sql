-- +goose Up

ALTER TABLE queue_items ADD COLUMN IF NOT EXISTS priority SMALLINT NOT NULL DEFAULT 0;
CREATE INDEX idx_queue_items_priority ON queue_items (priority);

-- +goose Down

DROP INDEX IF EXISTS idx_queue_items_priority;
ALTER TABLE queue_items DROP COLUMN IF EXISTS priority;
