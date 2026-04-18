-- +goose Up
-- +goose StatementBegin
ALTER TABLE runners ADD COLUMN job_id BIGINT;
ALTER TABLE runners ADD COLUMN run_id BIGINT;
CREATE INDEX idx_runners_job_id ON runners(job_id);
-- +goose StatementEnd

-- +goose Down
-- +goose StatementBegin
DROP INDEX IF EXISTS idx_runners_job_id;
ALTER TABLE runners DROP COLUMN IF EXISTS job_id;
ALTER TABLE runners DROP COLUMN IF EXISTS run_id;
-- +goose StatementEnd
