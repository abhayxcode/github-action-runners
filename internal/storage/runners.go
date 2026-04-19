package storage

import (
	"context"
	"time"
)

type Runner struct {
	ID             int64      `json:"id"`
	InstallationID int64      `json:"installation_id"`
	Name           string     `json:"name"`
	Labels         []string   `json:"labels"`
	RunnerClass    string     `json:"runner_class"`
	Status         string     `json:"status"`
	PoolState      string     `json:"pool_state"`
	HostID         *string    `json:"host_id,omitempty"`
	VMID           *string    `json:"vm_id,omitempty"`
	JobID          *int64     `json:"job_id,omitempty"`
	RunID          *int64     `json:"run_id,omitempty"`
	CreatedAt      time.Time  `json:"created_at"`
	RegisteredAt   *time.Time `json:"registered_at,omitempty"`
	StartedAt      *time.Time `json:"started_at,omitempty"`
	TerminatedAt   *time.Time `json:"terminated_at,omitempty"`
}

type CreateRunnerParams struct {
	InstallationID int64
	Name           string
	Labels         []string
	RunnerClass    string
	Status         string
	JobID          *int64
	RunID          *int64
}

func (s *Store) EnsureInstallation(ctx context.Context, installationID int64) error {
	_, err := s.pool.Exec(ctx, `
		INSERT INTO installations (id) VALUES ($1)
		ON CONFLICT (id) DO NOTHING
	`, installationID)
	return err
}

func (s *Store) CreateRunner(ctx context.Context, p CreateRunnerParams) (*Runner, error) {
	if err := s.EnsureInstallation(ctx, p.InstallationID); err != nil {
		return nil, err
	}
	var r Runner
	err := s.pool.QueryRow(ctx, `
		INSERT INTO runners (installation_id, name, labels, runner_class, status, job_id, run_id)
		VALUES ($1,$2,$3,$4,$5,$6,$7)
		RETURNING id, installation_id, name, labels, runner_class, status, pool_state, job_id, run_id, created_at
	`, p.InstallationID, p.Name, p.Labels, p.RunnerClass, p.Status, p.JobID, p.RunID).
		Scan(&r.ID, &r.InstallationID, &r.Name, &r.Labels, &r.RunnerClass, &r.Status, &r.PoolState, &r.JobID, &r.RunID, &r.CreatedAt)
	return &r, err
}

func (s *Store) UpdateRunnerStatus(ctx context.Context, id int64, status string) error {
	_, err := s.pool.Exec(ctx, `
		UPDATE runners SET status=$1,
			terminated_at = CASE WHEN $1 IN ('terminated','failed','cancelled') AND terminated_at IS NULL THEN now() ELSE terminated_at END
		WHERE id=$2
	`, status, id)
	return err
}

func (s *Store) MarkRunnerRegistered(ctx context.Context, id int64, vmID, hostID string) error {
	_, err := s.pool.Exec(ctx, `
		UPDATE runners SET status='registered', vm_id=$1, host_id=$2, registered_at=now()
		WHERE id=$3 AND status IN ('pending','launching')
	`, vmID, hostID, id)
	return err
}

func (s *Store) MarkRunnerRunning(ctx context.Context, jobID int64) (int64, error) {
	cmd, err := s.pool.Exec(ctx, `
		UPDATE runners SET status='running', started_at=now()
		WHERE job_id=$1 AND status IN ('registered','launching','pending')
	`, jobID)
	if err != nil {
		return 0, err
	}
	return cmd.RowsAffected(), nil
}

func (s *Store) FindRunnerByJobID(ctx context.Context, jobID int64) (*Runner, error) {
	var r Runner
	err := s.pool.QueryRow(ctx, `
		SELECT id, installation_id, name, labels, runner_class, status, pool_state, job_id, run_id, created_at, vm_id, host_id
		FROM runners WHERE job_id=$1 ORDER BY id DESC LIMIT 1
	`, jobID).Scan(&r.ID, &r.InstallationID, &r.Name, &r.Labels, &r.RunnerClass, &r.Status, &r.PoolState,
		&r.JobID, &r.RunID, &r.CreatedAt, &r.VMID, &r.HostID)
	return &r, err
}

func (s *Store) ListRunners(ctx context.Context, limit int) ([]Runner, error) {
	if limit <= 0 {
		limit = 100
	}
	rows, err := s.pool.Query(ctx, `
		SELECT id, installation_id, name, labels, runner_class, status, pool_state, job_id, run_id,
		       created_at, registered_at, started_at, terminated_at, vm_id, host_id
		FROM runners ORDER BY id DESC LIMIT $1
	`, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var runners []Runner
	for rows.Next() {
		var r Runner
		if err := rows.Scan(&r.ID, &r.InstallationID, &r.Name, &r.Labels, &r.RunnerClass, &r.Status, &r.PoolState,
			&r.JobID, &r.RunID, &r.CreatedAt, &r.RegisteredAt, &r.StartedAt, &r.TerminatedAt,
			&r.VMID, &r.HostID); err != nil {
			return nil, err
		}
		runners = append(runners, r)
	}
	return runners, rows.Err()
}

// PurgeStaleRunners marks as 'terminated' any active-status runner row that
// belongs to a different host (or no host at all — an orphan from an
// interrupted launch). Called at controlplane startup so DB rows from prior
// EC2 hosts don't poison the pool gate or orchestrator claims.
func (s *Store) PurgeStaleRunners(ctx context.Context, currentHostID string) (int64, error) {
	cmd, err := s.pool.Exec(ctx, `
		UPDATE runners SET status='terminated',
			terminated_at = COALESCE(terminated_at, now())
		WHERE status IN ('pending','launching','registered','running')
		  AND (host_id IS NULL OR host_id <> $1)
	`, currentHostID)
	if err != nil {
		return 0, err
	}
	return cmd.RowsAffected(), nil
}

// --- Warm pool ------------------------------------------------------------

type InsertPoolRunnerParams struct {
	InstallationID int64
	Name           string
	Labels         []string
	RunnerClass    string
}

// InsertPoolRunner inserts a new runner row for a warm-pool member.
// status='pending', pool_state='idle', job_id/run_id=NULL.
func (s *Store) InsertPoolRunner(ctx context.Context, p InsertPoolRunnerParams) (*Runner, error) {
	if err := s.EnsureInstallation(ctx, p.InstallationID); err != nil {
		return nil, err
	}
	var r Runner
	err := s.pool.QueryRow(ctx, `
		INSERT INTO runners (installation_id, name, labels, runner_class, status, pool_state)
		VALUES ($1,$2,$3,$4,'pending','idle')
		RETURNING id, installation_id, name, labels, runner_class, status, pool_state, job_id, run_id, created_at
	`, p.InstallationID, p.Name, p.Labels, p.RunnerClass).
		Scan(&r.ID, &r.InstallationID, &r.Name, &r.Labels, &r.RunnerClass, &r.Status, &r.PoolState,
			&r.JobID, &r.RunID, &r.CreatedAt)
	return &r, err
}

// CountIdleRunners returns the number of pool members for a class that are
// either in flight (pending/launching) or already registered & idle. Used by
// the pool manager to compute per-tick shortfall.
func (s *Store) CountIdleRunners(ctx context.Context, runnerClass string) (int, error) {
	var n int
	err := s.pool.QueryRow(ctx, `
		SELECT COUNT(*) FROM runners
		WHERE runner_class=$1
		  AND pool_state='idle'
		  AND status IN ('pending','launching','registered')
	`, runnerClass).Scan(&n)
	return n, err
}

// CountActivePoolMembers returns the number of non-terminated pool members
// for a class, irrespective of pool_state. Snapshot classes use this instead
// of CountIdleRunners because Firecracker v1.15.1 forces one live resumed VM
// per class (shared TAP + MAC); firing a second resume while the first is
// still running tears down the first's network mid-job.
func (s *Store) CountActivePoolMembers(ctx context.Context, runnerClass string) (int, error) {
	var n int
	err := s.pool.QueryRow(ctx, `
		SELECT COUNT(*) FROM runners
		WHERE runner_class=$1
		  AND pool_state IN ('idle','assigned')
		  AND status IN ('pending','launching','registered','running')
	`, runnerClass).Scan(&n)
	return n, err
}

// ClaimIdlePoolMember atomically picks one registered idle pool member for the
// class and flips it to pool_state='assigned' with job_id/run_id populated.
// Returns sql.ErrNoRows when the pool is empty — caller falls back to on-demand.
func (s *Store) ClaimIdlePoolMember(ctx context.Context, runnerClass string, jobID, runID int64) (*Runner, error) {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback(ctx)

	var id int64
	err = tx.QueryRow(ctx, `
		SELECT id FROM runners
		WHERE runner_class=$1 AND pool_state='idle' AND status='registered'
		ORDER BY id
		LIMIT 1
		FOR UPDATE SKIP LOCKED
	`, runnerClass).Scan(&id)
	if err != nil {
		return nil, err
	}

	var r Runner
	err = tx.QueryRow(ctx, `
		UPDATE runners SET pool_state='assigned', job_id=$2, run_id=$3
		WHERE id=$1
		RETURNING id, installation_id, name, labels, runner_class, status, pool_state,
		          job_id, run_id, created_at, vm_id, host_id
	`, id, jobID, runID).Scan(&r.ID, &r.InstallationID, &r.Name, &r.Labels, &r.RunnerClass,
		&r.Status, &r.PoolState, &r.JobID, &r.RunID, &r.CreatedAt, &r.VMID, &r.HostID)
	if err != nil {
		return nil, err
	}
	if err := tx.Commit(ctx); err != nil {
		return nil, err
	}
	return &r, nil
}

// ListIdleRunnersByClass is used by the pool manager at drain time.
func (s *Store) ListIdleRunnersByClass(ctx context.Context, runnerClass string) ([]Runner, error) {
	rows, err := s.pool.Query(ctx, `
		SELECT id, installation_id, name, labels, runner_class, status, pool_state,
		       job_id, run_id, created_at, vm_id, host_id
		FROM runners
		WHERE runner_class=$1 AND pool_state='idle'
		ORDER BY id
	`, runnerClass)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Runner
	for rows.Next() {
		var r Runner
		if err := rows.Scan(&r.ID, &r.InstallationID, &r.Name, &r.Labels, &r.RunnerClass,
			&r.Status, &r.PoolState, &r.JobID, &r.RunID, &r.CreatedAt, &r.VMID, &r.HostID); err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

type JobEventRow struct {
	ID             int64     `json:"id"`
	DeliveryID     string    `json:"delivery_id"`
	Action         string    `json:"action"`
	JobID          int64     `json:"job_id"`
	RunID          int64     `json:"run_id"`
	Name           string    `json:"name"`
	Status         string    `json:"status"`
	Conclusion     string    `json:"conclusion,omitempty"`
	Labels         []string  `json:"labels"`
	RunnerName     string    `json:"runner_name,omitempty"`
	RepoFullName   string    `json:"repo_full_name"`
	InstallationID int64     `json:"installation_id"`
	ReceivedAt     time.Time `json:"received_at"`
}

func (s *Store) ListJobEvents(ctx context.Context, limit int) ([]JobEventRow, error) {
	if limit <= 0 {
		limit = 100
	}
	rows, err := s.pool.Query(ctx, `
		SELECT id, delivery_id, action, job_id, run_id, name, status, conclusion, labels,
		       runner_name, repo_full_name, installation_id, received_at
		FROM job_events ORDER BY id DESC LIMIT $1
	`, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var events []JobEventRow
	for rows.Next() {
		var e JobEventRow
		var conclusion, runnerName *string
		if err := rows.Scan(&e.ID, &e.DeliveryID, &e.Action, &e.JobID, &e.RunID, &e.Name, &e.Status,
			&conclusion, &e.Labels, &runnerName, &e.RepoFullName, &e.InstallationID, &e.ReceivedAt); err != nil {
			return nil, err
		}
		if conclusion != nil {
			e.Conclusion = *conclusion
		}
		if runnerName != nil {
			e.RunnerName = *runnerName
		}
		events = append(events, e)
	}
	return events, rows.Err()
}
