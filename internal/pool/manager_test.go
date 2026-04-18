package pool

import (
	"context"
	"errors"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/blaze-ci/blaze/internal/launcher"
	"github.com/blaze-ci/blaze/internal/storage"
)

type fakeStore struct {
	mu       sync.Mutex
	idle     map[string]int
	inserted int32
	insertErr error
}

func (f *fakeStore) CountIdleRunners(_ context.Context, class string) (int, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.idle[class], nil
}

func (f *fakeStore) InsertPoolRunner(_ context.Context, p storage.InsertPoolRunnerParams) (*storage.Runner, error) {
	if f.insertErr != nil {
		return nil, f.insertErr
	}
	n := atomic.AddInt32(&f.inserted, 1)
	f.mu.Lock()
	f.idle[p.RunnerClass]++
	f.mu.Unlock()
	return &storage.Runner{ID: int64(n), Name: p.Name, RunnerClass: p.RunnerClass}, nil
}

func (f *fakeStore) ListIdleRunnersByClass(_ context.Context, _ string) ([]storage.Runner, error) {
	return nil, nil
}

type fakeLauncher struct {
	mu        sync.Mutex
	launched  int
	err       error
	seenSpecs []launcher.PoolSpec
}

func (f *fakeLauncher) LaunchPoolMember(_ context.Context, spec launcher.PoolSpec) (*launcher.Result, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.seenSpecs = append(f.seenSpecs, spec)
	if f.err != nil {
		return nil, f.err
	}
	f.launched++
	return &launcher.Result{VMID: "vm-fake", HostID: "host-fake"}, nil
}

func TestReconcileClass(t *testing.T) {
	tests := []struct {
		name     string
		target   int
		existing int
		want     int
	}{
		{"backfill from 1 to 3", 3, 1, 2},
		{"target 0 launches nothing", 0, 0, 0},
		{"already at target", 3, 3, 0},
		{"already above target (no scaling down)", 3, 5, 0},
		{"backfill from zero", 4, 0, 4},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			store := &fakeStore{idle: map[string]int{"blaze-ubuntu-x64-2x": tc.existing}}
			ln := &fakeLauncher{}
			m := New(store, ln, "owner/repo", 100, map[string]ClassConfig{
				"blaze-ubuntu-x64-2x": {Label: "blaze-ubuntu-x64-2x", VCPU: 2, RAMMiB: 8192, Target: tc.target},
			})
			if err := m.reconcileClass(context.Background(), m.classes["blaze-ubuntu-x64-2x"]); err != nil {
				t.Fatalf("reconcileClass: %v", err)
			}
			if ln.launched != tc.want {
				t.Errorf("launched=%d want=%d", ln.launched, tc.want)
			}
			// Every spec should carry the repo & installation ID from the manager.
			for _, s := range ln.seenSpecs {
				if s.Repo != "owner/repo" {
					t.Errorf("spec.Repo=%q want owner/repo", s.Repo)
				}
				if s.InstallationID != 100 {
					t.Errorf("spec.InstallationID=%d want 100", s.InstallationID)
				}
				if s.VCPU != 2 || s.RAMMiB != 8192 {
					t.Errorf("spec size mismatch: vcpu=%d ram=%d", s.VCPU, s.RAMMiB)
				}
			}
		})
	}
}

func TestReconcileClassLabelsInclude(t *testing.T) {
	store := &fakeStore{idle: map[string]int{"blaze-ubuntu-x64-4x": 0}}
	ln := &fakeLauncher{}
	m := New(store, ln, "owner/repo", 7, map[string]ClassConfig{
		"blaze-ubuntu-x64-4x": {Label: "blaze-ubuntu-x64-4x", VCPU: 4, RAMMiB: 16384, Target: 1},
	})
	if err := m.reconcileClass(context.Background(), m.classes["blaze-ubuntu-x64-4x"]); err != nil {
		t.Fatalf("reconcileClass: %v", err)
	}
	if len(ln.seenSpecs) != 1 {
		t.Fatalf("want 1 spec got %d", len(ln.seenSpecs))
	}
	got := ln.seenSpecs[0].Labels
	if len(got) != 2 || got[0] != "self-hosted" || got[1] != "blaze-ubuntu-x64-4x" {
		t.Errorf("labels=%v want [self-hosted blaze-ubuntu-x64-4x]", got)
	}
}

func TestRunSurvivesLaunchErrors(t *testing.T) {
	// A launcher that always errors must not kill the ticker loop. We assert
	// that Run exits cleanly on ctx cancel after at least one tick happened.
	store := &fakeStore{idle: map[string]int{"blaze-ubuntu-x64-2x": 0}}
	ln := &fakeLauncher{err: errors.New("simulated launch failure")}
	m := New(store, ln, "owner/repo", 1, map[string]ClassConfig{
		"blaze-ubuntu-x64-2x": {Label: "blaze-ubuntu-x64-2x", VCPU: 2, RAMMiB: 8192, Target: 2},
	})
	m.SetTick(10 * time.Millisecond)

	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Millisecond)
	defer cancel()

	done := make(chan struct{})
	go func() {
		m.Run(ctx)
		close(done)
	}()

	select {
	case <-done:
	case <-time.After(500 * time.Millisecond):
		t.Fatal("Run did not stop when ctx was cancelled — error likely killed the loop")
	}

	ln.mu.Lock()
	defer ln.mu.Unlock()
	if len(ln.seenSpecs) == 0 {
		t.Error("expected at least one launch attempt during the run")
	}
	// Every call errored, so launched should still be zero.
	if ln.launched != 0 {
		t.Errorf("launched=%d want 0", ln.launched)
	}
}
