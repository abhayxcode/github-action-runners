-- +goose Up
-- +goose StatementBegin
ALTER TABLE runners ADD COLUMN pool_state TEXT NOT NULL DEFAULT 'none'
    CHECK (pool_state IN ('none','idle','assigned','draining'));
CREATE INDEX idx_runners_pool_idle ON runners (runner_class) WHERE pool_state='idle';
-- +goose StatementEnd

-- +goose Down
-- +goose StatementBegin
DROP INDEX IF EXISTS idx_runners_pool_idle;
ALTER TABLE runners DROP COLUMN pool_state;
-- +goose StatementEnd
