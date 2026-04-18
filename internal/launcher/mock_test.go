package launcher

import (
	"context"
	"sync"
	"testing"
	"time"
)

// inMemStore implements the minimal mockStore surface used by MockLauncher
// without dragging in pgx or a real Postgres.
type inMemStore struct {
	mu           sync.Mutex
	statuses     map[int64]string
	registered   map[int64]struct{ VMID, HostID string }
}

func newInMemStore() *inMemStore {
	return &inMemStore{
		statuses:   map[int64]string{},
		registered: map[int64]struct{ VMID, HostID string }{},
	}
}

func (s *inMemStore) UpdateRunnerStatus(_ context.Context, id int64, status string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.statuses[id] = status
	return nil
}

func (s *inMemStore) MarkRunnerRegistered(_ context.Context, id int64, vmID, hostID string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.registered[id] = struct{ VMID, HostID string }{vmID, hostID}
	s.statuses[id] = "registered"
	return nil
}

func TestMockLauncherLaunchPoolMember(t *testing.T) {
	store := newInMemStore()
	l := NewMock(store)
	l.sleep = 0 // skip the simulated boot delay

	res, err := l.LaunchPoolMember(context.Background(), PoolSpec{
		RunnerID: 42,
		Name:     "blaze-pool-x",
		Class:    "blaze-ubuntu-x64-2x",
		VCPU:     2,
		RAMMiB:   8192,
		Repo:     "owner/repo",
		Labels:   []string{"self-hosted", "blaze-ubuntu-x64-2x"},
	})
	if err != nil {
		t.Fatalf("LaunchPoolMember: %v", err)
	}
	if res == nil || res.VMID == "" {
		t.Fatalf("result missing vm id: %+v", res)
	}

	store.mu.Lock()
	defer store.mu.Unlock()
	if got := store.statuses[42]; got != "registered" {
		t.Errorf("runner status=%q want registered", got)
	}
	if _, ok := store.registered[42]; !ok {
		t.Errorf("runner 42 was never marked registered")
	}
}

func TestMockLauncherResumePoolMember(t *testing.T) {
	store := newInMemStore()
	l := NewMock(store)
	l.sleep = 0 // skip the simulated resume delay

	res, err := l.ResumePoolMember(context.Background(), PoolSpec{
		RunnerID: 99,
		Name:     "blaze-pool-resume",
		Class:    "blaze-ubuntu-x64-2x",
		VCPU:     2,
		RAMMiB:   8192,
		Repo:     "owner/repo",
		Labels:   []string{"self-hosted", "blaze-ubuntu-x64-2x"},
	})
	if err != nil {
		t.Fatalf("ResumePoolMember: %v", err)
	}
	if res == nil || res.VMID == "" {
		t.Fatalf("result missing vm id: %+v", res)
	}

	store.mu.Lock()
	defer store.mu.Unlock()
	if got := store.statuses[99]; got != "registered" {
		t.Errorf("runner status=%q want registered", got)
	}
	if _, ok := store.registered[99]; !ok {
		t.Errorf("runner 99 was never marked registered")
	}
}

func TestMockLauncherLaunchPoolMemberContextCancel(t *testing.T) {
	store := newInMemStore()
	l := NewMock(store)
	l.sleep = 500 * time.Millisecond

	ctx, cancel := context.WithCancel(context.Background())
	// Cancel before the sleep completes.
	go func() {
		time.Sleep(10 * time.Millisecond)
		cancel()
	}()

	_, err := l.LaunchPoolMember(ctx, PoolSpec{
		RunnerID: 7,
		Name:     "blaze-pool-y",
		Class:    "blaze-ubuntu-x64-2x",
		VCPU:     2,
		RAMMiB:   8192,
	})
	if err == nil {
		t.Fatal("expected context cancel error, got nil")
	}

	store.mu.Lock()
	defer store.mu.Unlock()
	// Runner was transitioned to 'launching' before the cancel landed.
	if got := store.statuses[7]; got != "launching" {
		t.Errorf("runner status=%q want launching (cancel hit before registered)", got)
	}
	if _, ok := store.registered[7]; ok {
		t.Errorf("runner 7 should not be marked registered after cancel")
	}
}
