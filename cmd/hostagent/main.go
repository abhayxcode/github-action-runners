// blaze hostagent — HTTP wrapper over launch-vm.sh / stop-vm.sh.
// Runs on each bare-metal host. Replaces SSH-exec-per-job.
package main

import (
	"context"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/go-chi/chi/v5/middleware"

	"github.com/blaze-ci/blaze/internal/hostagent"
)

func main() {
	var (
		addr        = flag.String("addr", "0.0.0.0:9000", "listen address")
		statePath   = flag.String("state", "/var/lib/blaze/hostagent-state.json", "VM registry persistence path")
		scriptDir   = flag.String("scripts", "/opt/blaze/bin", "directory with launch-vm.sh / stop-vm.sh / resume-snapshot.sh")
		snapshotDir = flag.String("snapshots", "/opt/blaze/snapshots", "directory where per-class snapshot subdirs live")
	)
	flag.Parse()

	slog.SetDefault(slog.New(slog.NewJSONHandler(os.Stdout, &slog.HandlerOptions{Level: slog.LevelInfo})))

	token := os.Getenv("BLAZE_HOSTAGENT_TOKEN")
	if token == "" {
		slog.Error("BLAZE_HOSTAGENT_TOKEN required")
		os.Exit(1)
	}

	reg, err := loadRegistry(*statePath)
	if err != nil {
		slog.Error("load state", "err", err, "path", *statePath)
		os.Exit(1)
	}
	if purged := reg.reconcile(); purged > 0 {
		slog.Info("purged dead VMs on startup", "count", purged)
		if err := reg.save(); err != nil {
			slog.Warn("persist reconcile", "err", err)
		}
	}
	sweepOrphanFC(reg)

	srv := &server{reg: reg, scripts: *scriptDir, snapshots: *snapshotDir, token: token}

	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer cancel()

	httpSrv := &http.Server{
		Addr:         *addr,
		Handler:      srv.routes(),
		ReadTimeout:  10 * time.Second,
		WriteTimeout: 120 * time.Second, // launch-vm.sh can wait ~45s for DHCP
	}

	go func() {
		slog.Info("hostagent listening", "addr", *addr, "active_vms", reg.count())
		if err := httpSrv.ListenAndServe(); err != nil && err != http.ErrServerClosed {
			slog.Error("http server", "err", err)
			cancel()
		}
	}()

	<-ctx.Done()
	slog.Info("shutting down")
	shutdownCtx, shutdownCancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer shutdownCancel()
	_ = httpSrv.Shutdown(shutdownCtx)
}

type server struct {
	reg       *registry
	scripts   string
	snapshots string
	token     string
}

func (s *server) routes() http.Handler {
	r := chi.NewRouter()
	r.Use(middleware.RequestID)
	r.Use(middleware.Recoverer)

	r.Get("/healthz", s.healthz)
	r.Get("/metrics", s.metrics)

	r.Group(func(r chi.Router) {
		r.Use(s.authMiddleware)
		r.Post("/vm/launch", s.launchVM)
		r.Post("/vm/launch-pool", s.launchPoolVM)
		r.Post("/vm/resume-pool", s.resumePoolVM)
		r.Post("/vm/{id}/terminate", s.terminateVM)
		r.Get("/vm/{id}", s.getVM)
		r.Post("/snapshot/create", s.createSnapshot)
		r.Get("/snapshots", s.listSnapshots)
	})
	return r
}

func (s *server) authMiddleware(next http.Handler) http.Handler {
	expected := []byte("Bearer " + s.token)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got := []byte(r.Header.Get("Authorization"))
		if subtle.ConstantTimeCompare(got, expected) != 1 {
			writeErr(w, http.StatusUnauthorized, "unauthorized")
			return
		}
		next.ServeHTTP(w, r)
	})
}

func (s *server) healthz(w http.ResponseWriter, _ *http.Request) {
	_, _ = w.Write([]byte("ok"))
}

func (s *server) metrics(w http.ResponseWriter, _ *http.Request) {
	w.Header().Set("Content-Type", "text/plain; version=0.0.4")
	fmt.Fprintf(w, "# HELP blaze_hostagent_active_vms VMs currently tracked by hostagent\n")
	fmt.Fprintf(w, "# TYPE blaze_hostagent_active_vms gauge\n")
	fmt.Fprintf(w, "blaze_hostagent_active_vms %d\n", s.reg.count())
}

func (s *server) launchVM(w http.ResponseWriter, r *http.Request) {
	var req hostagent.LaunchRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeErr(w, http.StatusBadRequest, "bad json: %v", err)
		return
	}
	if req.RunnerID == 0 || req.VCPU == 0 || req.MemMiB == 0 || req.JITConfig == "" {
		writeErr(w, http.StatusBadRequest, "runner_id, vcpu, mem_mib, jitconfig all required")
		return
	}
	if _, ok := s.reg.get(req.RunnerID); ok {
		writeErr(w, http.StatusConflict, "runner %d already running", req.RunnerID)
		return
	}

	script := filepath.Join(s.scripts, "launch-vm.sh")
	cmd := exec.CommandContext(r.Context(), "bash", script,
		strconv.FormatInt(req.RunnerID, 10),
		strconv.Itoa(req.VCPU),
		strconv.Itoa(req.MemMiB),
		req.JITConfig,
	)
	out, err := cmd.CombinedOutput()
	if err != nil {
		slog.Error("launch-vm.sh failed", "runner_id", req.RunnerID, "err", err, "out", string(out))
		writeErr(w, http.StatusInternalServerError, "launch failed: %v\n%s", err, string(out))
		return
	}

	outStr := string(out)
	vmID := extractKV(outStr, "VM_ID")
	guestIP := extractKV(outStr, "GUEST_IP")
	mac := extractKV(outStr, "MAC")
	tap := extractKV(outStr, "TAP")
	pid, _ := strconv.Atoi(extractKV(outStr, "PID"))

	if vmID == "" || guestIP == "" || guestIP == "unknown" {
		writeErr(w, http.StatusInternalServerError, "bad script output: vm_id=%q guest_ip=%q\n%s", vmID, guestIP, outStr)
		return
	}

	st := hostagent.VMState{
		RunnerID:  req.RunnerID,
		VMID:      "vm-" + vmID,
		GuestIP:   guestIP,
		MAC:       mac,
		Tap:       tap,
		PID:       pid,
		StartedAt: time.Now().UTC(),
	}
	if err := s.reg.set(st); err != nil {
		slog.Error("persist registry", "err", err)
	}
	slog.Info("vm launched", "runner_id", req.RunnerID, "vm_id", st.VMID, "guest_ip", guestIP, "pid", pid)

	writeJSON(w, http.StatusOK, hostagent.LaunchResponse{
		RunnerID: req.RunnerID,
		VMID:     st.VMID,
		GuestIP:  guestIP,
		MAC:      mac,
		Tap:      tap,
		PID:      pid,
	})
}

func (s *server) launchPoolVM(w http.ResponseWriter, r *http.Request) {
	var req hostagent.LaunchPoolRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeErr(w, http.StatusBadRequest, "bad json: %v", err)
		return
	}
	if req.RunnerID == 0 || req.VCPU == 0 || req.MemMiB == 0 || req.RegTokenPayload == "" {
		writeErr(w, http.StatusBadRequest, "runner_id, vcpu, mem_mib, regtoken_payload all required")
		return
	}
	if _, ok := s.reg.get(req.RunnerID); ok {
		writeErr(w, http.StatusConflict, "runner %d already running", req.RunnerID)
		return
	}

	script := filepath.Join(s.scripts, "launch-vm.sh")
	cmd := exec.CommandContext(r.Context(), "bash", script,
		strconv.FormatInt(req.RunnerID, 10),
		strconv.Itoa(req.VCPU),
		strconv.Itoa(req.MemMiB),
		"--regtoken",
		req.RegTokenPayload,
	)
	out, err := cmd.CombinedOutput()
	if err != nil {
		slog.Error("launch-vm.sh (pool) failed", "runner_id", req.RunnerID, "err", err, "out", string(out))
		writeErr(w, http.StatusInternalServerError, "launch failed: %v\n%s", err, string(out))
		return
	}

	outStr := string(out)
	vmID := extractKV(outStr, "VM_ID")
	guestIP := extractKV(outStr, "GUEST_IP")
	mac := extractKV(outStr, "MAC")
	tap := extractKV(outStr, "TAP")
	pid, _ := strconv.Atoi(extractKV(outStr, "PID"))

	if vmID == "" || guestIP == "" || guestIP == "unknown" {
		writeErr(w, http.StatusInternalServerError, "bad script output: vm_id=%q guest_ip=%q\n%s", vmID, guestIP, outStr)
		return
	}

	st := hostagent.VMState{
		RunnerID:  req.RunnerID,
		VMID:      "vm-" + vmID,
		GuestIP:   guestIP,
		MAC:       mac,
		Tap:       tap,
		PID:       pid,
		StartedAt: time.Now().UTC(),
	}
	if err := s.reg.set(st); err != nil {
		slog.Error("persist registry", "err", err)
	}
	slog.Info("pool vm launched", "runner_id", req.RunnerID, "vm_id", st.VMID, "guest_ip", guestIP, "pid", pid)

	writeJSON(w, http.StatusOK, hostagent.LaunchResponse{
		RunnerID: req.RunnerID,
		VMID:     st.VMID,
		GuestIP:  guestIP,
		MAC:      mac,
		Tap:      tap,
		PID:      pid,
	})
}

func (s *server) resumePoolVM(w http.ResponseWriter, r *http.Request) {
	var req hostagent.ResumePoolRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeErr(w, http.StatusBadRequest, "bad json: %v", err)
		return
	}
	if req.RunnerID == 0 || req.Class == "" || req.RegTokenPayload == "" {
		writeErr(w, http.StatusBadRequest, "runner_id, class, regtoken_payload all required")
		return
	}
	if _, ok := s.reg.get(req.RunnerID); ok {
		writeErr(w, http.StatusConflict, "runner %d already running", req.RunnerID)
		return
	}

	script := filepath.Join(s.scripts, "resume-snapshot.sh")
	cmd := exec.CommandContext(r.Context(), "bash", script,
		strconv.FormatInt(req.RunnerID, 10),
		req.Class,
		req.RegTokenPayload,
	)
	out, err := cmd.CombinedOutput()
	if err != nil {
		slog.Error("resume-snapshot.sh failed", "runner_id", req.RunnerID, "class", req.Class, "err", err, "out", string(out))
		writeErr(w, http.StatusInternalServerError, "resume failed: %v\n%s", err, string(out))
		return
	}

	outStr := string(out)
	vmID := extractKV(outStr, "VM_ID")
	guestIP := extractKV(outStr, "GUEST_IP")
	mac := extractKV(outStr, "MAC")
	tap := extractKV(outStr, "TAP")
	pid, _ := strconv.Atoi(extractKV(outStr, "PID"))

	if vmID == "" || guestIP == "" || guestIP == "unknown" {
		writeErr(w, http.StatusInternalServerError, "bad script output: vm_id=%q guest_ip=%q\n%s", vmID, guestIP, outStr)
		return
	}

	st := hostagent.VMState{
		RunnerID:  req.RunnerID,
		VMID:      "vm-" + vmID,
		GuestIP:   guestIP,
		MAC:       mac,
		Tap:       tap,
		PID:       pid,
		StartedAt: time.Now().UTC(),
	}
	if err := s.reg.set(st); err != nil {
		slog.Error("persist registry", "err", err)
	}
	slog.Info("pool vm resumed from snapshot", "runner_id", req.RunnerID, "class", req.Class, "vm_id", st.VMID, "guest_ip", guestIP, "pid", pid)

	writeJSON(w, http.StatusOK, hostagent.LaunchResponse{
		RunnerID: req.RunnerID,
		VMID:     st.VMID,
		GuestIP:  guestIP,
		MAC:      mac,
		Tap:      tap,
		PID:      pid,
	})
}

func (s *server) createSnapshot(w http.ResponseWriter, r *http.Request) {
	var req hostagent.CreateSnapshotRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeErr(w, http.StatusBadRequest, "bad json: %v", err)
		return
	}
	if req.Class == "" || req.VCPU == 0 || req.MemMiB == 0 {
		writeErr(w, http.StatusBadRequest, "class, vcpu, mem_mib all required")
		return
	}

	script := filepath.Join(s.scripts, "create-snapshot.sh")
	cmd := exec.CommandContext(r.Context(), "bash", script,
		req.Class,
		strconv.Itoa(req.VCPU),
		strconv.Itoa(req.MemMiB),
	)
	out, err := cmd.CombinedOutput()
	if err != nil {
		slog.Error("create-snapshot.sh failed", "class", req.Class, "err", err, "out", string(out))
		writeErr(w, http.StatusInternalServerError, "create snapshot failed: %v\n%s", err, string(out))
		return
	}

	info, err := s.snapshotInfo(req.Class)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, "snapshot marker missing post-create: %v\n%s", err, string(out))
		return
	}

	slog.Info("snapshot created", "class", req.Class, "ready_at", info.ReadyAt)
	writeJSON(w, http.StatusOK, info)
}

func (s *server) listSnapshots(w http.ResponseWriter, _ *http.Request) {
	out := []hostagent.SnapshotInfo{}
	entries, err := os.ReadDir(s.snapshots)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		writeErr(w, http.StatusInternalServerError, "read snapshots dir: %v", err)
		return
	}
	for _, e := range entries {
		if !e.IsDir() {
			continue
		}
		info, err := s.snapshotInfo(e.Name())
		if err != nil {
			// Not ready or marker missing — skip silently.
			continue
		}
		out = append(out, info)
	}
	writeJSON(w, http.StatusOK, out)
}

// snapshotInfo returns the SnapshotInfo for a class iff the `ready` marker
// file exists. Returns an error otherwise.
func (s *server) snapshotInfo(class string) (hostagent.SnapshotInfo, error) {
	marker := filepath.Join(s.snapshots, class, "ready")
	st, err := os.Stat(marker)
	if err != nil {
		return hostagent.SnapshotInfo{}, err
	}
	return hostagent.SnapshotInfo{Class: class, ReadyAt: st.ModTime().UTC()}, nil
}

func (s *server) terminateVM(w http.ResponseWriter, r *http.Request) {
	idStr := chi.URLParam(r, "id")
	id, err := strconv.ParseInt(idStr, 10, 64)
	if err != nil {
		writeErr(w, http.StatusBadRequest, "bad id: %v", err)
		return
	}
	script := filepath.Join(s.scripts, "stop-vm.sh")
	cmd := exec.CommandContext(r.Context(), "bash", script, idStr)
	out, err := cmd.CombinedOutput()
	if err != nil {
		slog.Warn("stop-vm.sh failed", "runner_id", id, "err", err, "out", string(out))
		writeErr(w, http.StatusInternalServerError, "terminate failed: %v\n%s", err, string(out))
		return
	}
	if err := s.reg.delete(id); err != nil {
		slog.Warn("persist registry", "err", err)
	}
	slog.Info("vm terminated", "runner_id", id)
	w.WriteHeader(http.StatusNoContent)
}

func (s *server) getVM(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.ParseInt(chi.URLParam(r, "id"), 10, 64)
	if err != nil {
		writeErr(w, http.StatusBadRequest, "bad id: %v", err)
		return
	}
	v, ok := s.reg.get(id)
	if !ok {
		writeErr(w, http.StatusNotFound, "not found")
		return
	}
	writeJSON(w, http.StatusOK, v)
}

// --- registry -----------------------------------------------------------

type registry struct {
	mu   sync.Mutex
	path string
	vms  map[int64]hostagent.VMState
}

func loadRegistry(path string) (*registry, error) {
	r := &registry{path: path, vms: map[int64]hostagent.VMState{}}
	data, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return r, nil
	}
	if err != nil {
		return nil, err
	}
	if len(data) == 0 {
		return r, nil
	}
	var entries []hostagent.VMState
	if err := json.Unmarshal(data, &entries); err != nil {
		return nil, fmt.Errorf("parse state: %w", err)
	}
	for _, e := range entries {
		r.vms[e.RunnerID] = e
	}
	return r, nil
}

func (r *registry) reconcile() int {
	r.mu.Lock()
	defer r.mu.Unlock()
	purged := 0
	for id, v := range r.vms {
		if !pidAlive(v.PID) {
			delete(r.vms, id)
			purged++
		}
	}
	return purged
}

func pidAlive(pid int) bool {
	if pid <= 0 {
		return false
	}
	return syscall.Kill(pid, 0) == nil
}

func (r *registry) save() error {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.saveLocked()
}

func (r *registry) saveLocked() error {
	entries := make([]hostagent.VMState, 0, len(r.vms))
	for _, v := range r.vms {
		entries = append(entries, v)
	}
	data, err := json.MarshalIndent(entries, "", "  ")
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(r.path), 0o755); err != nil {
		return err
	}
	tmp := r.path + ".tmp"
	if err := os.WriteFile(tmp, data, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, r.path)
}

func (r *registry) set(v hostagent.VMState) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.vms[v.RunnerID] = v
	return r.saveLocked()
}

func (r *registry) delete(id int64) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	delete(r.vms, id)
	return r.saveLocked()
}

func (r *registry) get(id int64) (hostagent.VMState, bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	v, ok := r.vms[id]
	return v, ok
}

func (r *registry) count() int {
	r.mu.Lock()
	defer r.mu.Unlock()
	return len(r.vms)
}

// --- orphan sweep -------------------------------------------------------

var fcSockPathRE = regexp.MustCompile(`/opt/blaze/vms/vm-([A-Za-z0-9_-]+)/fc\.sock`)

// sweepOrphanFC kills Firecracker processes whose VM_ID isn't in the
// registry — i.e. ghosts left over when controlplane lost reach to /terminate
// mid-request. Best-effort; logs each action.
func sweepOrphanFC(reg *registry) {
	known := map[string]struct{}{}
	reg.mu.Lock()
	for _, v := range reg.vms {
		// VMID stored as "vm-<id>"; strip prefix to match script path.
		known[strings.TrimPrefix(v.VMID, "vm-")] = struct{}{}
	}
	reg.mu.Unlock()

	procs, err := os.ReadDir("/proc")
	if err != nil {
		slog.Warn("orphan sweep: read /proc", "err", err)
		return
	}
	for _, e := range procs {
		pid, err := strconv.Atoi(e.Name())
		if err != nil || pid <= 1 {
			continue
		}
		data, err := os.ReadFile("/proc/" + e.Name() + "/cmdline")
		if err != nil || len(data) == 0 {
			continue
		}
		cmdline := strings.ReplaceAll(string(data), "\x00", " ")
		m := fcSockPathRE.FindStringSubmatch(cmdline)
		if m == nil {
			continue
		}
		vmID := m[1]
		if _, ok := known[vmID]; ok {
			continue
		}
		slog.Info("orphan FC sweep: killing", "pid", pid, "vm_id", vmID)
		if err := syscall.Kill(pid, syscall.SIGKILL); err != nil {
			slog.Warn("orphan FC sweep: kill", "pid", pid, "err", err)
		}
		vmDir := "/opt/blaze/vms/vm-" + vmID
		if err := os.RemoveAll(vmDir); err != nil {
			slog.Warn("orphan FC sweep: rm vm dir", "dir", vmDir, "err", err)
		}
		// Tap convention from launch-vm.sh / stop-vm.sh: tap<VM_ID>. Snapshot-resumed
		// VMs use a shared canonical tap (per-class), so del may no-op or clobber —
		// best-effort only; next launch/resume recreates it.
		tap := "tap" + vmID
		if out, err := exec.Command("ip", "link", "del", tap).CombinedOutput(); err != nil {
			slog.Info("orphan FC sweep: tap cleanup", "tap", tap, "err", err, "out", strings.TrimSpace(string(out)))
		}
	}
}

// --- helpers ------------------------------------------------------------

var kvPattern = regexp.MustCompile(`(?m)^([A-Z_]+)=(.*)$`)

func extractKV(s, key string) string {
	for _, m := range kvPattern.FindAllStringSubmatch(s, -1) {
		if m[1] == key {
			return strings.TrimSpace(m[2])
		}
	}
	return ""
}

func writeJSON(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(v)
}

func writeErr(w http.ResponseWriter, code int, format string, args ...any) {
	writeJSON(w, code, hostagent.ErrorResponse{Error: fmt.Sprintf(format, args...)})
}
