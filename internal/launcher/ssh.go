package launcher

import (
	"bytes"
	"context"
	"fmt"
	"log/slog"
	"net"
	"os"
	"regexp"
	"strings"
	"time"

	"golang.org/x/crypto/ssh"

	"github.com/blaze-ci/blaze/internal/githubapp"
	"github.com/blaze-ci/blaze/internal/storage"
)

type SSHLauncherConfig struct {
	Host    string // "ip-or-dns"
	Port    int    // defaults to 22
	User    string // defaults to ubuntu
	KeyPath string
	GH      *githubapp.Client
	Store   *storage.Store
}

type SSHLauncher struct {
	cfg SSHLauncherConfig
}

func NewSSH(cfg SSHLauncherConfig) *SSHLauncher {
	if cfg.Port == 0 {
		cfg.Port = 22
	}
	if cfg.User == "" {
		cfg.User = "ubuntu"
	}
	return &SSHLauncher{cfg: cfg}
}

// markFailed writes status='failed' using a fresh context. See HTTPLauncher.markFailed.
func (s *SSHLauncher) markFailed(runnerID int64) {
	cctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	_ = s.cfg.Store.UpdateRunnerStatus(cctx, runnerID, "failed")
}

func (s *SSHLauncher) Launch(ctx context.Context, spec Spec) (*Result, error) {
	if spec.Repo == "" {
		return nil, fmt.Errorf("ssh-launcher: spec.Repo required for JIT minting")
	}

	slog.Info("minting JIT config", "runner_id", spec.RunnerID, "repo", spec.Repo)
	jit, err := s.cfg.GH.RepoJITConfig(ctx, spec.InstallationID, spec.Repo, githubapp.JITConfigRequest{
		Name:          spec.Name,
		RunnerGroupID: 1,
		Labels:        spec.Labels,
		WorkFolder:    "_work",
	})
	if err != nil {
		return nil, fmt.Errorf("mint jit: %w", err)
	}
	slog.Info("JIT config minted", "runner_id", spec.RunnerID, "gh_runner_id", jit.Runner.ID, "name", jit.Runner.Name)

	if err := s.cfg.Store.UpdateRunnerStatus(ctx, spec.RunnerID, "launching"); err != nil {
		return nil, fmt.Errorf("update status launching: %w", err)
	}

	out, err := s.exec(ctx, fmt.Sprintf(
		"/opt/blaze/bin/launch-vm.sh %d %d %d %s",
		spec.RunnerID, spec.VCPU, spec.RAMMiB, shellEscape(jit.EncodedJITConfig),
	))
	if err != nil {
		s.markFailed(spec.RunnerID)
		return nil, fmt.Errorf("launch-vm.sh: %w\n%s", err, out)
	}

	vmID := extractKV(out, "VM_ID")
	guestIP := extractKV(out, "GUEST_IP")

	if vmID == "" || guestIP == "" || guestIP == "unknown" {
		s.markFailed(spec.RunnerID)
		return nil, fmt.Errorf("launch-vm.sh returned bad output (vm_id=%q guest_ip=%q)\n%s",
			vmID, guestIP, out)
	}

	slog.Info("vm launched", "runner_id", spec.RunnerID, "vm_id", vmID, "guest_ip", guestIP)

	if err := s.cfg.Store.MarkRunnerRegistered(ctx, spec.RunnerID, "vm-"+vmID, s.cfg.Host); err != nil {
		return nil, fmt.Errorf("mark registered: %w", err)
	}

	return &Result{VMID: "vm-" + vmID, HostID: s.cfg.Host}, nil
}

// LaunchPoolMember boots a VM that registers itself via a fresh GitHub
// registration token + `config.sh --ephemeral`. The runner waits in
// "Listening for Jobs" until GitHub schedules any matching job onto it.
func (s *SSHLauncher) LaunchPoolMember(ctx context.Context, spec PoolSpec) (*Result, error) {
	if spec.Repo == "" {
		return nil, fmt.Errorf("ssh-launcher: spec.Repo required for registration-token minting")
	}

	slog.Info("minting registration token", "runner_id", spec.RunnerID, "repo", spec.Repo)
	tok, err := s.cfg.GH.RepoRegistrationToken(ctx, spec.InstallationID, spec.Repo)
	if err != nil {
		return nil, fmt.Errorf("mint regtoken: %w", err)
	}

	if err := s.cfg.Store.UpdateRunnerStatus(ctx, spec.RunnerID, "launching"); err != nil {
		return nil, fmt.Errorf("update status launching: %w", err)
	}

	payload := buildRegTokenPayload(tok.Token, spec.Name, spec.Repo, spec.Labels)
	out, err := s.exec(ctx, fmt.Sprintf(
		"/opt/blaze/bin/launch-vm.sh %d %d %d --regtoken %s",
		spec.RunnerID, spec.VCPU, spec.RAMMiB, shellEscape(payload),
	))
	if err != nil {
		s.markFailed(spec.RunnerID)
		return nil, fmt.Errorf("launch-vm.sh: %w\n%s", err, out)
	}

	vmID := extractKV(out, "VM_ID")
	guestIP := extractKV(out, "GUEST_IP")

	if vmID == "" || guestIP == "" || guestIP == "unknown" {
		s.markFailed(spec.RunnerID)
		return nil, fmt.Errorf("launch-vm.sh returned bad output (vm_id=%q guest_ip=%q)\n%s",
			vmID, guestIP, out)
	}

	slog.Info("pool vm launched", "runner_id", spec.RunnerID, "vm_id", vmID, "guest_ip", guestIP)

	if err := s.cfg.Store.MarkRunnerRegistered(ctx, spec.RunnerID, "vm-"+vmID, s.cfg.Host); err != nil {
		return nil, fmt.Errorf("mark registered: %w", err)
	}

	return &Result{VMID: "vm-" + vmID, HostID: s.cfg.Host}, nil
}

// ResumePoolMember runs resume-snapshot.sh on the host. Same token lifecycle
// as LaunchPoolMember; the payload is pushed to the guest via MMDS inside
// resume-snapshot.sh rather than loop-mounted into the rootfs.
func (s *SSHLauncher) ResumePoolMember(ctx context.Context, spec PoolSpec) (*Result, error) {
	if spec.Repo == "" {
		return nil, fmt.Errorf("ssh-launcher: spec.Repo required for registration-token minting")
	}
	if spec.Class == "" {
		return nil, fmt.Errorf("ssh-launcher: spec.Class required for snapshot resume")
	}

	slog.Info("minting registration token (resume)", "runner_id", spec.RunnerID, "class", spec.Class, "repo", spec.Repo)
	tok, err := s.cfg.GH.RepoRegistrationToken(ctx, spec.InstallationID, spec.Repo)
	if err != nil {
		return nil, fmt.Errorf("mint regtoken: %w", err)
	}

	if err := s.cfg.Store.UpdateRunnerStatus(ctx, spec.RunnerID, "launching"); err != nil {
		return nil, fmt.Errorf("update status launching: %w", err)
	}

	payload := buildRegTokenPayload(tok.Token, spec.Name, spec.Repo, spec.Labels)
	out, err := s.exec(ctx, fmt.Sprintf(
		"/opt/blaze/bin/resume-snapshot.sh %d %s %s",
		spec.RunnerID, shellEscape(spec.Class), shellEscape(payload),
	))
	if err != nil {
		s.markFailed(spec.RunnerID)
		return nil, fmt.Errorf("resume-snapshot.sh: %w\n%s", err, out)
	}

	vmID := extractKV(out, "VM_ID")
	guestIP := extractKV(out, "GUEST_IP")

	if vmID == "" || guestIP == "" || guestIP == "unknown" {
		s.markFailed(spec.RunnerID)
		return nil, fmt.Errorf("resume-snapshot.sh returned bad output (vm_id=%q guest_ip=%q)\n%s",
			vmID, guestIP, out)
	}

	slog.Info("pool vm resumed from snapshot", "runner_id", spec.RunnerID, "class", spec.Class, "vm_id", vmID, "guest_ip", guestIP)

	if err := s.cfg.Store.MarkRunnerRegistered(ctx, spec.RunnerID, "vm-"+vmID, s.cfg.Host); err != nil {
		return nil, fmt.Errorf("mark registered: %w", err)
	}

	return &Result{VMID: "vm-" + vmID, HostID: s.cfg.Host}, nil
}

func (s *SSHLauncher) Terminate(ctx context.Context, runnerID int64) error {
	out, err := s.exec(ctx, fmt.Sprintf("/opt/blaze/bin/stop-vm.sh %d", runnerID))
	if err != nil {
		slog.Warn("stop-vm.sh failed", "runner_id", runnerID, "err", err, "out", out)
		return err
	}
	return nil
}

func (s *SSHLauncher) exec(ctx context.Context, cmd string) (string, error) {
	key, err := os.ReadFile(s.cfg.KeyPath)
	if err != nil {
		return "", fmt.Errorf("read ssh key: %w", err)
	}
	signer, err := ssh.ParsePrivateKey(key)
	if err != nil {
		return "", fmt.Errorf("parse ssh key: %w", err)
	}
	clientCfg := &ssh.ClientConfig{
		User:            s.cfg.User,
		Auth:            []ssh.AuthMethod{ssh.PublicKeys(signer)},
		HostKeyCallback: ssh.InsecureIgnoreHostKey(),
		Timeout:         15 * time.Second,
	}
	addr := net.JoinHostPort(s.cfg.Host, fmt.Sprintf("%d", s.cfg.Port))

	dialCh := make(chan *ssh.Client, 1)
	errCh := make(chan error, 1)
	go func() {
		c, e := ssh.Dial("tcp", addr, clientCfg)
		if e != nil {
			errCh <- e
			return
		}
		dialCh <- c
	}()

	var client *ssh.Client
	select {
	case <-ctx.Done():
		return "", ctx.Err()
	case e := <-errCh:
		return "", fmt.Errorf("ssh dial: %w", e)
	case client = <-dialCh:
	}
	defer client.Close()

	session, err := client.NewSession()
	if err != nil {
		return "", fmt.Errorf("new session: %w", err)
	}
	defer session.Close()

	var stdout, stderr bytes.Buffer
	session.Stdout = &stdout
	session.Stderr = &stderr
	if err := session.Run(cmd); err != nil {
		return stdout.String() + "\nSTDERR:\n" + stderr.String(),
			fmt.Errorf("remote exec: %w", err)
	}
	return stdout.String(), nil
}

func shellEscape(s string) string {
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}

var kvPattern = regexp.MustCompile(`(?m)^([A-Z_]+)=(.*)$`)

func extractKV(s, key string) string {
	for _, m := range kvPattern.FindAllStringSubmatch(s, -1) {
		if m[1] == key {
			return strings.TrimSpace(m[2])
		}
	}
	return ""
}
