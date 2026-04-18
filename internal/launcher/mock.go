package launcher

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"log/slog"
	"time"
)

// mockStore is the minimal store surface the mock launcher exercises. Defined
// as an interface so unit tests can swap in an in-memory fake without pulling
// in pgx or a live Postgres.
type mockStore interface {
	UpdateRunnerStatus(ctx context.Context, id int64, status string) error
	MarkRunnerRegistered(ctx context.Context, id int64, vmID, hostID string) error
}

type MockLauncher struct {
	store mockStore
	sleep time.Duration // overridable for tests (default 2s)
}

// NewMock accepts anything that satisfies the small store surface; production
// wiring passes *storage.Store which matches the interface structurally.
func NewMock(store mockStore) *MockLauncher {
	return &MockLauncher{store: store, sleep: 2 * time.Second}
}

func (m *MockLauncher) Launch(ctx context.Context, spec Spec) (*Result, error) {
	slog.Info("mock launch starting",
		"runner_id", spec.RunnerID,
		"class", spec.Class,
		"vcpu", spec.VCPU,
		"ram_mib", spec.RAMMiB,
	)
	if err := m.store.UpdateRunnerStatus(ctx, spec.RunnerID, "launching"); err != nil {
		return nil, err
	}
	select {
	case <-time.After(m.sleep):
	case <-ctx.Done():
		return nil, ctx.Err()
	}
	vmID := "mock-vm-" + randID()
	hostID := "mock-host-1"
	if err := m.store.MarkRunnerRegistered(ctx, spec.RunnerID, vmID, hostID); err != nil {
		return nil, err
	}
	slog.Info("mock launch complete (simulated registration)",
		"runner_id", spec.RunnerID,
		"vm_id", vmID,
	)
	return &Result{VMID: vmID, HostID: hostID}, nil
}

func (m *MockLauncher) LaunchPoolMember(ctx context.Context, spec PoolSpec) (*Result, error) {
	slog.Info("mock pool launch starting",
		"runner_id", spec.RunnerID,
		"class", spec.Class,
		"vcpu", spec.VCPU,
		"ram_mib", spec.RAMMiB,
	)
	if err := m.store.UpdateRunnerStatus(ctx, spec.RunnerID, "launching"); err != nil {
		return nil, err
	}
	select {
	case <-time.After(m.sleep):
	case <-ctx.Done():
		return nil, ctx.Err()
	}
	vmID := "mock-vm-" + randID()
	hostID := "mock-host-1"
	if err := m.store.MarkRunnerRegistered(ctx, spec.RunnerID, vmID, hostID); err != nil {
		return nil, err
	}
	slog.Info("mock pool launch complete (simulated registration)",
		"runner_id", spec.RunnerID,
		"vm_id", vmID,
	)
	return &Result{VMID: vmID, HostID: hostID}, nil
}

// ResumePoolMember simulates the snapshot-resume path. Mirrors LaunchPoolMember
// but logs a different message so tests can assert the taken branch.
func (m *MockLauncher) ResumePoolMember(ctx context.Context, spec PoolSpec) (*Result, error) {
	slog.Info("mock resume starting",
		"runner_id", spec.RunnerID,
		"class", spec.Class,
		"vcpu", spec.VCPU,
		"ram_mib", spec.RAMMiB,
	)
	if err := m.store.UpdateRunnerStatus(ctx, spec.RunnerID, "launching"); err != nil {
		return nil, err
	}
	select {
	case <-time.After(m.sleep):
	case <-ctx.Done():
		return nil, ctx.Err()
	}
	vmID := "mock-vm-" + randID()
	hostID := "mock-host-1"
	if err := m.store.MarkRunnerRegistered(ctx, spec.RunnerID, vmID, hostID); err != nil {
		return nil, err
	}
	slog.Info("mock resume complete (simulated snapshot restore)",
		"runner_id", spec.RunnerID,
		"vm_id", vmID,
	)
	return &Result{VMID: vmID, HostID: hostID}, nil
}

func (m *MockLauncher) Terminate(ctx context.Context, runnerID int64) error {
	slog.Info("mock terminate", "runner_id", runnerID)
	return nil
}

func randID() string {
	b := make([]byte, 6)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}
