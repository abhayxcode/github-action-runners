package orchestrator

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"log/slog"
	"sync"

	"github.com/jackc/pgx/v5"

	"github.com/blaze-ci/blaze/internal/launcher"
	"github.com/blaze-ci/blaze/internal/storage"
)

type Event struct {
	Action         string
	JobID          int64
	RunID          int64
	Labels         []string
	RunnerName     string
	Conclusion     string
	Repo           string
	InstallationID int64
}

type Orchestrator struct {
	store          *storage.Store
	launcher       launcher.Launcher
	events         chan Event
	activeLaunches sync.Map // runnerID int64 -> context.CancelFunc
}

func New(store *storage.Store, l launcher.Launcher) *Orchestrator {
	return &Orchestrator{
		store:    store,
		launcher: l,
		events:   make(chan Event, 256),
	}
}

func (o *Orchestrator) cancelLaunch(runnerID int64) {
	if v, ok := o.activeLaunches.LoadAndDelete(runnerID); ok {
		v.(context.CancelFunc)()
	}
}

func (o *Orchestrator) Submit(e Event) {
	select {
	case o.events <- e:
	default:
		slog.Warn("orchestrator queue full, dropping event", "job_id", e.JobID, "action", e.Action)
	}
}

func (o *Orchestrator) Run(ctx context.Context) {
	slog.Info("orchestrator started")
	for {
		select {
		case <-ctx.Done():
			slog.Info("orchestrator stopped")
			return
		case e := <-o.events:
			o.handle(ctx, e)
		}
	}
}

func (o *Orchestrator) handle(ctx context.Context, e Event) {
	switch e.Action {
	case "queued":
		o.handleQueued(ctx, e)
	case "in_progress":
		o.handleInProgress(ctx, e)
	case "completed":
		o.handleCompleted(ctx, e)
	}
}

func (o *Orchestrator) handleQueued(ctx context.Context, e Event) {
	spec, err := ParseLabels(e.Labels)
	if err != nil {
		slog.Debug("skip non-blaze job", "job_id", e.JobID, "labels", e.Labels, "reason", err)
		return
	}

	// Warm-pool fast path: if a registered idle member exists for this class,
	// bind it to the job atomically and skip on-demand launch entirely.
	// GitHub will route the job to that runner on its own (it's already in
	// "Listening for Jobs"). Any error other than no-rows falls through to
	// on-demand so a DB hiccup doesn't block the job.
	claimed, err := o.store.ClaimIdlePoolMember(ctx, spec.Label, e.JobID, e.RunID)
	if err == nil {
		slog.Info("assigned pool member",
			"runner_id", claimed.ID,
			"name", claimed.Name,
			"class", spec.Label,
			"job_id", e.JobID,
			"run_id", e.RunID,
		)
		return
	}
	if !errors.Is(err, pgx.ErrNoRows) {
		slog.Warn("pool claim failed, falling back to on-demand",
			"class", spec.Label, "job_id", e.JobID, "err", err)
	}

	name := "blaze-" + randID()
	runner, err := o.store.CreateRunner(ctx, storage.CreateRunnerParams{
		InstallationID: e.InstallationID,
		Name:           name,
		Labels:         e.Labels,
		RunnerClass:    spec.Label,
		Status:         "pending",
		JobID:          &e.JobID,
		RunID:          &e.RunID,
	})
	if err != nil {
		slog.Error("create runner", "err", err)
		return
	}
	slog.Info("runner requested",
		"runner_id", runner.ID,
		"name", name,
		"class", spec.Label,
		"vcpu", spec.VCPU,
		"ram_mib", spec.RAMMiB,
		"job_id", e.JobID,
		"repo", e.Repo,
	)

	launchCtx, cancelLaunch := context.WithCancel(context.Background())
	o.activeLaunches.Store(runner.ID, cancelLaunch)

	go func() {
		defer o.activeLaunches.Delete(runner.ID)
		defer cancelLaunch()
		res, err := o.launcher.Launch(launchCtx, launcher.Spec{
			RunnerID:       runner.ID,
			Name:           name,
			Class:          spec.Label,
			VCPU:           spec.VCPU,
			RAMMiB:         spec.RAMMiB,
			InstallationID: e.InstallationID,
			Repo:           e.Repo,
			Labels:         e.Labels,
		})
		if err != nil {
			if launchCtx.Err() != nil {
				slog.Info("launch aborted (cancelled)", "runner_id", runner.ID)
				return
			}
			_ = o.store.UpdateRunnerStatus(context.Background(), runner.ID, "failed")
			slog.Error("launch failed", "runner_id", runner.ID, "err", err)
			return
		}
		slog.Info("runner registered", "runner_id", runner.ID, "vm_id", res.VMID, "host_id", res.HostID)
	}()
}

func (o *Orchestrator) handleInProgress(ctx context.Context, e Event) {
	n, err := o.store.MarkRunnerRunning(ctx, e.JobID)
	if err != nil {
		slog.Error("mark runner running", "job_id", e.JobID, "err", err)
		return
	}
	if n == 0 {
		slog.Debug("in_progress for unmanaged job", "job_id", e.JobID)
		return
	}
	slog.Info("runner running", "job_id", e.JobID, "runner_name", e.RunnerName)
}

func (o *Orchestrator) handleCompleted(ctx context.Context, e Event) {
	runner, err := o.store.FindRunnerByJobID(ctx, e.JobID)
	if err != nil {
		slog.Debug("completed for unmanaged job", "job_id", e.JobID)
		return
	}
	status := "terminated"
	if e.Conclusion == "cancelled" {
		status = "cancelled"
	}
	o.cancelLaunch(runner.ID)
	if err := o.launcher.Terminate(ctx, runner.ID); err != nil {
		slog.Error("terminate failed", "runner_id", runner.ID, "err", err)
	}
	if err := o.store.UpdateRunnerStatus(ctx, runner.ID, status); err != nil {
		slog.Error("update runner status", "runner_id", runner.ID, "err", err)
	}
	slog.Info("runner terminated",
		"runner_id", runner.ID,
		"job_id", e.JobID,
		"conclusion", e.Conclusion,
		"status", status,
	)
}

func randID() string {
	b := make([]byte, 6)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}
