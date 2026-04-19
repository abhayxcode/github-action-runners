// Package pool runs the warm-pool reconciliation loop: per class, keep N pre-
// booted pool members registered with GitHub & idle. When a job arrives, the
// orchestrator claims one (see storage.ClaimIdlePoolMember); this package
// backfills the shortfall asynchronously.
//
// Scope: single-host, reactive-only (no predictive scaling). Per-class target
// comes from config (BLAZE_WARM_POOL_SIZES). Target of 0 disables that class.
package pool

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"log/slog"
	"time"

	"github.com/blaze-ci/blaze/internal/launcher"
	"github.com/blaze-ci/blaze/internal/storage"
)

// Store is the narrow slice of *storage.Store the pool manager needs. Defined
// here (not in storage) to keep storage free of interface surface.
type Store interface {
	CountIdleRunners(ctx context.Context, class string) (int, error)
	CountActivePoolMembers(ctx context.Context, class string) (int, error)
	InsertPoolRunner(ctx context.Context, p storage.InsertPoolRunnerParams) (*storage.Runner, error)
	ListIdleRunnersByClass(ctx context.Context, class string) ([]storage.Runner, error)
	UpdateRunnerStatus(ctx context.Context, id int64, status string) error
}

// Launcher is the narrow slice of launcher.Launcher needed for pool backfill.
type Launcher interface {
	LaunchPoolMember(ctx context.Context, spec launcher.PoolSpec) (*launcher.Result, error)
	ResumePoolMember(ctx context.Context, spec launcher.PoolSpec) (*launcher.Result, error)
}

// ClassConfig captures per-class sizing. Target=0 disables the class.
type ClassConfig struct {
	Label  string
	VCPU   int
	RAMMiB int
	Target int
}

// Manager reconciles per-class idle counts to target on every tick.
type Manager struct {
	store           Store
	launcher        Launcher
	classes         map[string]ClassConfig
	repo            string
	installationID  int64
	tick            time.Duration
	snapshotClasses map[string]bool
}

// New constructs a Manager. tick defaults to 15s when zero.
func New(store Store, l Launcher, repo string, installationID int64, classes map[string]ClassConfig) *Manager {
	return &Manager{
		store:          store,
		launcher:       l,
		classes:        classes,
		repo:           repo,
		installationID: installationID,
		tick:           15 * time.Second,
	}
}

// SetTick overrides the reconcile interval (used by tests).
func (m *Manager) SetTick(d time.Duration) { m.tick = d }

// SetSnapshotClasses tells the manager which classes should be backfilled via
// ResumePoolMember (Firecracker snapshot resume) instead of the default cold-
// boot LaunchPoolMember. Safe to call with nil / empty map (disables).
func (m *Manager) SetSnapshotClasses(s map[string]bool) { m.snapshotClasses = s }

// Run blocks until ctx is cancelled. Reconcile errors are logged and the loop
// continues — we never want a bad class config to kill the whole manager.
func (m *Manager) Run(ctx context.Context) {
	slog.Info("pool manager started",
		"tick", m.tick,
		"repo", m.repo,
		"installation_id", m.installationID,
		"classes", len(m.classes),
	)
	// Run once immediately so we don't wait a full tick on boot.
	m.reconcileAll(ctx)

	t := time.NewTicker(m.tick)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			slog.Info("pool manager stopped")
			return
		case <-t.C:
			m.reconcileAll(ctx)
		}
	}
}

func (m *Manager) reconcileAll(ctx context.Context) {
	for _, cfg := range m.classes {
		if err := m.reconcileClass(ctx, cfg); err != nil {
			slog.Error("reconcile class", "class", cfg.Label, "err", err)
		}
	}
}

// reconcileClass counts current pool members for the class and launches any
// shortfall. Each backfill runs in a goroutine so one slow mint doesn't block
// the others.
func (m *Manager) reconcileClass(ctx context.Context, cfg ClassConfig) error {
	if cfg.Target <= 0 {
		return nil
	}
	var have int
	var err error
	if m.snapshotClasses[cfg.Label] {
		// Snapshot classes share TAP+MAC across resumes — only one live VM
		// per class at a time. Wait for the running member to exit before
		// resuming the next, or the new resume tears down the old one's net.
		have, err = m.store.CountActivePoolMembers(ctx, cfg.Label)
	} else {
		have, err = m.store.CountIdleRunners(ctx, cfg.Label)
	}
	if err != nil {
		return err
	}
	need := cfg.Target - have
	if need <= 0 {
		return nil
	}
	slog.Info("pool backfill", "class", cfg.Label, "have", have, "target", cfg.Target, "launching", need)
	for i := 0; i < need; i++ {
		if err := m.launchOne(ctx, cfg); err != nil {
			slog.Error("pool launch failed", "class", cfg.Label, "err", err)
			// Keep going — one failure shouldn't block subsequent backfills
			// in the same tick. reconcileClass itself never errors out on
			// launch failures (reported above; Run loop continues).
			continue
		}
	}
	return nil
}

// launchOne inserts the runner row, then (synchronously) calls either
// ResumePoolMember (if the class is configured for snapshot resume) or
// LaunchPoolMember (cold boot). Callers invoke this serially; it's cheap
// to run N times per class per tick because the gating factor is GH API +
// VM boot, not CPU.
func (m *Manager) launchOne(ctx context.Context, cfg ClassConfig) error {
	name := "blaze-pool-" + cfg.Label + "-" + randHex(4)
	labels := []string{"self-hosted", cfg.Label}
	r, err := m.store.InsertPoolRunner(ctx, storage.InsertPoolRunnerParams{
		InstallationID: m.installationID,
		Name:           name,
		Labels:         labels,
		RunnerClass:    cfg.Label,
	})
	if err != nil {
		return err
	}
	spec := launcher.PoolSpec{
		RunnerID:       r.ID,
		Name:           name,
		Class:          cfg.Label,
		VCPU:           cfg.VCPU,
		RAMMiB:         cfg.RAMMiB,
		InstallationID: m.installationID,
		Repo:           m.repo,
		Labels:         labels,
	}
	if m.snapshotClasses[cfg.Label] {
		slog.Info("pool resume", "class", cfg.Label, "runner_id", r.ID, "name", name)
		_, err = m.launcher.ResumePoolMember(ctx, spec)
	} else {
		slog.Info("pool cold-boot", "class", cfg.Label, "runner_id", r.ID, "name", name)
		_, err = m.launcher.LaunchPoolMember(ctx, spec)
	}
	if err != nil {
		// Fresh ctx: parent may be cancelled, which would silently no-op the
		// UPDATE and leave the row pending/idle — poisoning the pool gate.
		cctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		if uerr := m.store.UpdateRunnerStatus(cctx, r.ID, "failed"); uerr != nil {
			slog.Error("mark pool runner failed", "runner_id", r.ID, "err", uerr)
		}
	}
	return err
}

func randHex(n int) string {
	b := make([]byte, n)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}
