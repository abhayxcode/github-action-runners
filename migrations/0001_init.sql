-- +goose Up
-- +goose StatementBegin
CREATE TABLE orgs (
    id BIGSERIAL PRIMARY KEY,
    github_login TEXT NOT NULL UNIQUE,
    github_org_id BIGINT UNIQUE,
    created_at TIMESTAMPTZ NOT NULL DEFAULT now()
);

CREATE TABLE installations (
    id BIGINT PRIMARY KEY,
    org_id BIGINT REFERENCES orgs(id) ON DELETE CASCADE,
    created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    suspended_at TIMESTAMPTZ
);

CREATE TABLE runners (
    id BIGSERIAL PRIMARY KEY,
    github_runner_id BIGINT UNIQUE,
    installation_id BIGINT NOT NULL REFERENCES installations(id) ON DELETE CASCADE,
    name TEXT NOT NULL,
    labels TEXT[] NOT NULL DEFAULT '{}',
    runner_class TEXT NOT NULL,
    status TEXT NOT NULL,
    host_id TEXT,
    vm_id TEXT,
    created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    registered_at TIMESTAMPTZ,
    started_at TIMESTAMPTZ,
    terminated_at TIMESTAMPTZ
);

CREATE INDEX idx_runners_status ON runners(status);
CREATE INDEX idx_runners_installation ON runners(installation_id);

CREATE TABLE job_events (
    id BIGSERIAL PRIMARY KEY,
    delivery_id TEXT NOT NULL UNIQUE,
    action TEXT NOT NULL,
    job_id BIGINT NOT NULL,
    run_id BIGINT NOT NULL,
    name TEXT NOT NULL,
    status TEXT NOT NULL,
    conclusion TEXT,
    labels TEXT[] NOT NULL DEFAULT '{}',
    runner_name TEXT,
    repo_full_name TEXT NOT NULL,
    installation_id BIGINT NOT NULL,
    raw_payload JSONB NOT NULL,
    received_at TIMESTAMPTZ NOT NULL DEFAULT now()
);

CREATE INDEX idx_job_events_job_id ON job_events(job_id);
CREATE INDEX idx_job_events_installation_id ON job_events(installation_id);
CREATE INDEX idx_job_events_received_at ON job_events(received_at DESC);
CREATE INDEX idx_job_events_action ON job_events(action);
-- +goose StatementEnd

-- +goose Down
-- +goose StatementBegin
DROP TABLE IF EXISTS job_events;
DROP TABLE IF EXISTS runners;
DROP TABLE IF EXISTS installations;
DROP TABLE IF EXISTS orgs;
-- +goose StatementEnd
