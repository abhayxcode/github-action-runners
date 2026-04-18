package main

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/blaze-ci/blaze/internal/hostagent"
)

func newTestServer(t *testing.T) (*server, string) {
	t.Helper()
	dir := t.TempDir()
	reg, err := loadRegistry(filepath.Join(dir, "state.json"))
	if err != nil {
		t.Fatalf("loadRegistry: %v", err)
	}
	snapshots := filepath.Join(dir, "snapshots")
	if err := os.MkdirAll(snapshots, 0o755); err != nil {
		t.Fatalf("mkdir snapshots: %v", err)
	}
	return &server{reg: reg, scripts: dir, snapshots: snapshots, token: "secret"}, dir
}

func TestAuthMiddleware(t *testing.T) {
	s, _ := newTestServer(t)
	tests := []struct {
		name   string
		header string
		want   int
	}{
		{"no header", "", http.StatusUnauthorized},
		{"wrong scheme", "Basic abc", http.StatusUnauthorized},
		{"wrong token", "Bearer nope", http.StatusUnauthorized},
		{"right token", "Bearer secret", http.StatusNotFound}, // passes auth, no such VM
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			req := httptest.NewRequest(http.MethodGet, "/vm/1", nil)
			if tc.header != "" {
				req.Header.Set("Authorization", tc.header)
			}
			rr := httptest.NewRecorder()
			s.routes().ServeHTTP(rr, req)
			if rr.Code != tc.want {
				t.Errorf("status=%d want=%d body=%s", rr.Code, tc.want, rr.Body)
			}
		})
	}
}

func TestHealthzNoAuth(t *testing.T) {
	s, _ := newTestServer(t)
	req := httptest.NewRequest(http.MethodGet, "/healthz", nil)
	rr := httptest.NewRecorder()
	s.routes().ServeHTTP(rr, req)
	if rr.Code != http.StatusOK || !strings.Contains(rr.Body.String(), "ok") {
		t.Errorf("healthz failed: %d %s", rr.Code, rr.Body)
	}
}

func TestMetricsExposesActiveCount(t *testing.T) {
	s, _ := newTestServer(t)
	_ = s.reg.set(hostagent.VMState{RunnerID: 1, VMID: "vm-1", PID: os.Getpid()})
	_ = s.reg.set(hostagent.VMState{RunnerID: 2, VMID: "vm-2", PID: os.Getpid()})

	req := httptest.NewRequest(http.MethodGet, "/metrics", nil)
	rr := httptest.NewRecorder()
	s.routes().ServeHTTP(rr, req)
	if !strings.Contains(rr.Body.String(), "blaze_hostagent_active_vms 2") {
		t.Errorf("metrics missing count: %s", rr.Body)
	}
}

func TestLaunchRejectsBadJSON(t *testing.T) {
	s, _ := newTestServer(t)
	req := httptest.NewRequest(http.MethodPost, "/vm/launch", strings.NewReader("not-json"))
	req.Header.Set("Authorization", "Bearer secret")
	rr := httptest.NewRecorder()
	s.routes().ServeHTTP(rr, req)
	if rr.Code != http.StatusBadRequest {
		t.Errorf("want 400, got %d", rr.Code)
	}
}

func TestLaunchRejectsMissingFields(t *testing.T) {
	s, _ := newTestServer(t)
	body, _ := json.Marshal(hostagent.LaunchRequest{RunnerID: 1})
	req := httptest.NewRequest(http.MethodPost, "/vm/launch", strings.NewReader(string(body)))
	req.Header.Set("Authorization", "Bearer secret")
	rr := httptest.NewRecorder()
	s.routes().ServeHTTP(rr, req)
	if rr.Code != http.StatusBadRequest {
		t.Errorf("want 400, got %d body=%s", rr.Code, rr.Body)
	}
}

func TestRegistryPersistsAcrossLoad(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "state.json")

	r1, err := loadRegistry(path)
	if err != nil {
		t.Fatalf("load1: %v", err)
	}
	if err := r1.set(hostagent.VMState{RunnerID: 42, VMID: "vm-42", PID: os.Getpid()}); err != nil {
		t.Fatalf("set: %v", err)
	}

	r2, err := loadRegistry(path)
	if err != nil {
		t.Fatalf("load2: %v", err)
	}
	v, ok := r2.get(42)
	if !ok || v.VMID != "vm-42" {
		t.Errorf("persisted entry missing: ok=%v v=%+v", ok, v)
	}
}

func TestRegistryReconcileDropsDeadPID(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "state.json")
	r, _ := loadRegistry(path)
	// PID 999999 almost certainly not running on the test host.
	_ = r.set(hostagent.VMState{RunnerID: 1, VMID: "vm-1", PID: 999999})
	_ = r.set(hostagent.VMState{RunnerID: 2, VMID: "vm-2", PID: os.Getpid()})

	purged := r.reconcile()
	if purged != 1 {
		t.Errorf("want 1 purged, got %d", purged)
	}
	if _, ok := r.get(1); ok {
		t.Errorf("runner 1 should have been purged")
	}
	if _, ok := r.get(2); !ok {
		t.Errorf("runner 2 (live pid) should remain")
	}
}

func TestGetVMFoundAndNotFound(t *testing.T) {
	s, _ := newTestServer(t)
	_ = s.reg.set(hostagent.VMState{RunnerID: 7, VMID: "vm-7", GuestIP: "172.16.0.7", PID: os.Getpid()})

	req := httptest.NewRequest(http.MethodGet, "/vm/7", nil)
	req.Header.Set("Authorization", "Bearer secret")
	rr := httptest.NewRecorder()
	s.routes().ServeHTTP(rr, req)
	if rr.Code != http.StatusOK {
		t.Fatalf("want 200, got %d", rr.Code)
	}
	var v hostagent.VMState
	if err := json.Unmarshal(rr.Body.Bytes(), &v); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if v.GuestIP != "172.16.0.7" {
		t.Errorf("unexpected: %+v", v)
	}

	req2 := httptest.NewRequest(http.MethodGet, "/vm/99", nil)
	req2.Header.Set("Authorization", "Bearer secret")
	rr2 := httptest.NewRecorder()
	s.routes().ServeHTTP(rr2, req2)
	if rr2.Code != http.StatusNotFound {
		t.Errorf("want 404, got %d", rr2.Code)
	}
}

func TestSnapshotCreateRequiresAuth(t *testing.T) {
	s, _ := newTestServer(t)
	body, _ := json.Marshal(hostagent.CreateSnapshotRequest{Class: "blaze-ubuntu-x64-2x", VCPU: 2, MemMiB: 8192})
	req := httptest.NewRequest(http.MethodPost, "/snapshot/create", strings.NewReader(string(body)))
	// deliberately no Authorization header
	rr := httptest.NewRecorder()
	s.routes().ServeHTTP(rr, req)
	if rr.Code != http.StatusUnauthorized {
		t.Errorf("want 401, got %d", rr.Code)
	}
}

func TestResumePoolRequiresAuth(t *testing.T) {
	s, _ := newTestServer(t)
	body, _ := json.Marshal(hostagent.ResumePoolRequest{
		RunnerID: 1, Class: "blaze-ubuntu-x64-2x", RegTokenPayload: "abc",
	})
	req := httptest.NewRequest(http.MethodPost, "/vm/resume-pool", strings.NewReader(string(body)))
	// deliberately no Authorization header
	rr := httptest.NewRecorder()
	s.routes().ServeHTTP(rr, req)
	if rr.Code != http.StatusUnauthorized {
		t.Errorf("want 401, got %d", rr.Code)
	}
}

func TestResumePoolRejectsBadJSON(t *testing.T) {
	s, _ := newTestServer(t)
	req := httptest.NewRequest(http.MethodPost, "/vm/resume-pool", strings.NewReader("not-json"))
	req.Header.Set("Authorization", "Bearer secret")
	rr := httptest.NewRecorder()
	s.routes().ServeHTTP(rr, req)
	if rr.Code != http.StatusBadRequest {
		t.Errorf("want 400, got %d body=%s", rr.Code, rr.Body)
	}
}

func TestListSnapshotsEmptyDir(t *testing.T) {
	s, _ := newTestServer(t)
	req := httptest.NewRequest(http.MethodGet, "/snapshots", nil)
	req.Header.Set("Authorization", "Bearer secret")
	rr := httptest.NewRecorder()
	s.routes().ServeHTTP(rr, req)
	if rr.Code != http.StatusOK {
		t.Fatalf("want 200, got %d body=%s", rr.Code, rr.Body)
	}
	var out []hostagent.SnapshotInfo
	if err := json.Unmarshal(rr.Body.Bytes(), &out); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if len(out) != 0 {
		t.Errorf("want empty list, got %v", out)
	}
}

func TestListSnapshotsSkipsUnreadyDirs(t *testing.T) {
	s, _ := newTestServer(t)
	// Create a class dir without a ready marker — must be ignored.
	unready := filepath.Join(s.snapshots, "blaze-ubuntu-x64-2x")
	if err := os.MkdirAll(unready, 0o755); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	// Create another class dir *with* a ready marker.
	readyCls := filepath.Join(s.snapshots, "blaze-ubuntu-x64-4x")
	if err := os.MkdirAll(readyCls, 0o755); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	f, err := os.Create(filepath.Join(readyCls, "ready"))
	if err != nil {
		t.Fatalf("create ready: %v", err)
	}
	f.Close()

	req := httptest.NewRequest(http.MethodGet, "/snapshots", nil)
	req.Header.Set("Authorization", "Bearer secret")
	rr := httptest.NewRecorder()
	s.routes().ServeHTTP(rr, req)
	if rr.Code != http.StatusOK {
		t.Fatalf("want 200, got %d", rr.Code)
	}
	var out []hostagent.SnapshotInfo
	if err := json.Unmarshal(rr.Body.Bytes(), &out); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if len(out) != 1 || out[0].Class != "blaze-ubuntu-x64-4x" {
		t.Errorf("want single ready entry for -4x, got %+v", out)
	}
}

func TestSnapshotCreateRejectsBadJSON(t *testing.T) {
	s, _ := newTestServer(t)
	req := httptest.NewRequest(http.MethodPost, "/snapshot/create", strings.NewReader("not-json"))
	req.Header.Set("Authorization", "Bearer secret")
	rr := httptest.NewRecorder()
	s.routes().ServeHTTP(rr, req)
	if rr.Code != http.StatusBadRequest {
		t.Errorf("want 400, got %d body=%s", rr.Code, rr.Body)
	}
}

func TestExtractKV(t *testing.T) {
	in := "VM_ID=10\nGUEST_IP=172.16.0.5\nPID=12345\n"
	if extractKV(in, "GUEST_IP") != "172.16.0.5" {
		t.Errorf("GUEST_IP miss")
	}
	if extractKV(in, "PID") != "12345" {
		t.Errorf("PID miss")
	}
	if extractKV(in, "MAC") != "" {
		t.Errorf("MAC should be empty")
	}
}
