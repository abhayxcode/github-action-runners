package launcher

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"time"

	"github.com/blaze-ci/blaze/internal/githubapp"
	"github.com/blaze-ci/blaze/internal/hostagent"
	"github.com/blaze-ci/blaze/internal/storage"
)

type HTTPLauncherConfig struct {
	BaseURL string        // e.g. "http://host.example:9000"
	Token   string        // bearer token
	HostID  string        // identifier stored on the runner row
	Timeout time.Duration // per-request timeout; default 120s (DHCP wait)
	GH      *githubapp.Client
	Store   *storage.Store
	Client  *http.Client // optional override for tests
}

type HTTPLauncher struct {
	cfg    HTTPLauncherConfig
	client *http.Client
}

func NewHTTP(cfg HTTPLauncherConfig) *HTTPLauncher {
	if cfg.Timeout == 0 {
		cfg.Timeout = 120 * time.Second
	}
	c := cfg.Client
	if c == nil {
		c = &http.Client{Timeout: cfg.Timeout}
	}
	return &HTTPLauncher{cfg: cfg, client: c}
}

// markFailed writes status='failed' using a fresh context. The caller's ctx
// may already be cancelled (client timeout, subprocess SIGKILL via r.Context,
// etc), which would cause the cleanup UPDATE to silently no-op — leaving the
// row stuck in 'launching' and blocking pool backfill forever.
func (h *HTTPLauncher) markFailed(runnerID int64) {
	cctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	_ = h.cfg.Store.UpdateRunnerStatus(cctx, runnerID, "failed")
}

func (h *HTTPLauncher) Launch(ctx context.Context, spec Spec) (*Result, error) {
	if spec.Repo == "" {
		return nil, fmt.Errorf("http-launcher: spec.Repo required for JIT minting")
	}

	slog.Info("minting JIT config", "runner_id", spec.RunnerID, "repo", spec.Repo)
	jit, err := h.cfg.GH.RepoJITConfig(ctx, spec.InstallationID, spec.Repo, githubapp.JITConfigRequest{
		Name:          spec.Name,
		RunnerGroupID: 1,
		Labels:        spec.Labels,
		WorkFolder:    "_work",
	})
	if err != nil {
		return nil, fmt.Errorf("mint jit: %w", err)
	}
	slog.Info("JIT config minted", "runner_id", spec.RunnerID, "gh_runner_id", jit.Runner.ID, "name", jit.Runner.Name)

	if err := h.cfg.Store.UpdateRunnerStatus(ctx, spec.RunnerID, "launching"); err != nil {
		return nil, fmt.Errorf("update status launching: %w", err)
	}

	body := hostagent.LaunchRequest{
		RunnerID:  spec.RunnerID,
		VCPU:      spec.VCPU,
		MemMiB:    spec.RAMMiB,
		JITConfig: jit.EncodedJITConfig,
	}
	resp, err := h.post(ctx, "/vm/launch", body)
	if err != nil {
		h.markFailed(spec.RunnerID)
		return nil, fmt.Errorf("post launch: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		b, _ := io.ReadAll(resp.Body)
		h.markFailed(spec.RunnerID)
		return nil, fmt.Errorf("hostagent launch status %d: %s", resp.StatusCode, string(b))
	}

	var out hostagent.LaunchResponse
	if err := json.NewDecoder(resp.Body).Decode(&out); err != nil {
		h.markFailed(spec.RunnerID)
		return nil, fmt.Errorf("decode launch resp: %w", err)
	}

	slog.Info("vm launched", "runner_id", spec.RunnerID, "vm_id", out.VMID, "guest_ip", out.GuestIP)

	if err := h.cfg.Store.MarkRunnerRegistered(ctx, spec.RunnerID, out.VMID, h.cfg.HostID); err != nil {
		return nil, fmt.Errorf("mark registered: %w", err)
	}
	return &Result{VMID: out.VMID, HostID: h.cfg.HostID}, nil
}

// LaunchPoolMember mints a regtoken and POSTs to /vm/launch-pool on the host
// agent. The guest runs `config.sh --ephemeral` and waits for any matching job.
func (h *HTTPLauncher) LaunchPoolMember(ctx context.Context, spec PoolSpec) (*Result, error) {
	if spec.Repo == "" {
		return nil, fmt.Errorf("http-launcher: spec.Repo required for registration-token minting")
	}

	slog.Info("minting registration token", "runner_id", spec.RunnerID, "repo", spec.Repo)
	tok, err := h.cfg.GH.RepoRegistrationToken(ctx, spec.InstallationID, spec.Repo)
	if err != nil {
		return nil, fmt.Errorf("mint regtoken: %w", err)
	}

	if err := h.cfg.Store.UpdateRunnerStatus(ctx, spec.RunnerID, "launching"); err != nil {
		return nil, fmt.Errorf("update status launching: %w", err)
	}

	payload := buildRegTokenPayload(tok.Token, spec.Name, spec.Repo, spec.Labels)
	body := hostagent.LaunchPoolRequest{
		RunnerID:        spec.RunnerID,
		VCPU:            spec.VCPU,
		MemMiB:          spec.RAMMiB,
		RegTokenPayload: payload,
	}
	resp, err := h.post(ctx, "/vm/launch-pool", body)
	if err != nil {
		h.markFailed(spec.RunnerID)
		return nil, fmt.Errorf("post launch-pool: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		b, _ := io.ReadAll(resp.Body)
		h.markFailed(spec.RunnerID)
		return nil, fmt.Errorf("hostagent launch-pool status %d: %s", resp.StatusCode, string(b))
	}

	var out hostagent.LaunchResponse
	if err := json.NewDecoder(resp.Body).Decode(&out); err != nil {
		h.markFailed(spec.RunnerID)
		return nil, fmt.Errorf("decode launch-pool resp: %w", err)
	}

	slog.Info("pool vm launched", "runner_id", spec.RunnerID, "vm_id", out.VMID, "guest_ip", out.GuestIP)

	if err := h.cfg.Store.MarkRunnerRegistered(ctx, spec.RunnerID, out.VMID, h.cfg.HostID); err != nil {
		return nil, fmt.Errorf("mark registered: %w", err)
	}
	return &Result{VMID: out.VMID, HostID: h.cfg.HostID}, nil
}

// ResumePoolMember mints a fresh regtoken and POSTs to /vm/resume-pool on the
// host agent, which resumes a pre-captured Firecracker snapshot for the
// class. Identical lifecycle to LaunchPoolMember otherwise.
func (h *HTTPLauncher) ResumePoolMember(ctx context.Context, spec PoolSpec) (*Result, error) {
	if spec.Repo == "" {
		return nil, fmt.Errorf("http-launcher: spec.Repo required for registration-token minting")
	}
	if spec.Class == "" {
		return nil, fmt.Errorf("http-launcher: spec.Class required for snapshot resume")
	}

	slog.Info("minting registration token (resume)", "runner_id", spec.RunnerID, "class", spec.Class, "repo", spec.Repo)
	tok, err := h.cfg.GH.RepoRegistrationToken(ctx, spec.InstallationID, spec.Repo)
	if err != nil {
		return nil, fmt.Errorf("mint regtoken: %w", err)
	}

	if err := h.cfg.Store.UpdateRunnerStatus(ctx, spec.RunnerID, "launching"); err != nil {
		return nil, fmt.Errorf("update status launching: %w", err)
	}

	payload := buildRegTokenPayload(tok.Token, spec.Name, spec.Repo, spec.Labels)
	body := hostagent.ResumePoolRequest{
		RunnerID:        spec.RunnerID,
		Class:           spec.Class,
		RegTokenPayload: payload,
	}
	resp, err := h.post(ctx, "/vm/resume-pool", body)
	if err != nil {
		h.markFailed(spec.RunnerID)
		return nil, fmt.Errorf("post resume-pool: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		b, _ := io.ReadAll(resp.Body)
		h.markFailed(spec.RunnerID)
		return nil, fmt.Errorf("hostagent resume-pool status %d: %s", resp.StatusCode, string(b))
	}

	var out hostagent.LaunchResponse
	if err := json.NewDecoder(resp.Body).Decode(&out); err != nil {
		h.markFailed(spec.RunnerID)
		return nil, fmt.Errorf("decode resume-pool resp: %w", err)
	}

	slog.Info("pool vm resumed from snapshot", "runner_id", spec.RunnerID, "class", spec.Class, "vm_id", out.VMID, "guest_ip", out.GuestIP)

	if err := h.cfg.Store.MarkRunnerRegistered(ctx, spec.RunnerID, out.VMID, h.cfg.HostID); err != nil {
		return nil, fmt.Errorf("mark registered: %w", err)
	}
	return &Result{VMID: out.VMID, HostID: h.cfg.HostID}, nil
}

func (h *HTTPLauncher) Terminate(ctx context.Context, runnerID int64) error {
	resp, err := h.post(ctx, fmt.Sprintf("/vm/%d/terminate", runnerID), nil)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusNoContent && resp.StatusCode != http.StatusOK {
		b, _ := io.ReadAll(resp.Body)
		return fmt.Errorf("hostagent terminate status %d: %s", resp.StatusCode, string(b))
	}
	return nil
}

func (h *HTTPLauncher) post(ctx context.Context, path string, body any) (*http.Response, error) {
	var rdr io.Reader
	if body != nil {
		data, err := json.Marshal(body)
		if err != nil {
			return nil, fmt.Errorf("marshal: %w", err)
		}
		rdr = bytes.NewReader(data)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, h.cfg.BaseURL+path, rdr)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Authorization", "Bearer "+h.cfg.Token)
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	return h.client.Do(req)
}
