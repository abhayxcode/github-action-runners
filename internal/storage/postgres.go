package storage

import (
	"context"

	"github.com/jackc/pgx/v5/pgxpool"
)

type Store struct {
	pool *pgxpool.Pool
}

func New(pool *pgxpool.Pool) *Store {
	return &Store{pool: pool}
}

type JobEvent struct {
	DeliveryID     string
	Action         string
	JobID          int64
	RunID          int64
	Name           string
	Status         string
	Conclusion     string
	Labels         []string
	RunnerName     string
	RepoFullName   string
	InstallationID int64
	RawPayload     []byte
}

func (s *Store) RecordJobEvent(ctx context.Context, e JobEvent) error {
	_, err := s.pool.Exec(ctx, `
		INSERT INTO job_events (
			delivery_id, action, job_id, run_id, name, status, conclusion,
			labels, runner_name, repo_full_name, installation_id, raw_payload
		) VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12)
		ON CONFLICT (delivery_id) DO NOTHING
	`,
		e.DeliveryID, e.Action, e.JobID, e.RunID, e.Name, e.Status, e.Conclusion,
		e.Labels, nullIfEmpty(e.RunnerName), e.RepoFullName, e.InstallationID, e.RawPayload,
	)
	return err
}

func nullIfEmpty(s string) any {
	if s == "" {
		return nil
	}
	return s
}
