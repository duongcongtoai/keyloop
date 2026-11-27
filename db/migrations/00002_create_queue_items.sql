-- +goose Up

CREATE TABLE queue_items (
    id UUID PRIMARY KEY,
    created_at TIMESTAMPTZ,
    last_modified_at TIMESTAMPTZ,
    record_id UUID NOT NULL,
    attempts INT NOT NULL DEFAULT 0,
    queue_status TEXT NOT NULL DEFAULT 'queued',
    do_not_execute_before TIMESTAMPTZ NULL,
    started_at TIMESTAMPTZ NULL,
    expires_at TIMESTAMPTZ NULL
);

CREATE INDEX idx_queue_items_queue_status ON queue_items (queue_status);
CREATE INDEX idx_queue_items_record_id ON queue_items (record_id);
CREATE INDEX idx_queue_items_do_not_execute_before ON queue_items (do_not_execute_before);
CREATE INDEX idx_queue_items_expires_at ON queue_items (expires_at);
CREATE INDEX idx_queue_items_status_due_created ON queue_items (queue_status, do_not_execute_before, created_at);

-- +goose Down

DROP TABLE queue_items;
