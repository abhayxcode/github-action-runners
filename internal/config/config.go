package config

import (
	"fmt"
	"os"
	"strconv"
	"strings"
)

type Config struct {
	Port                 string
	DatabaseURL          string
	GitHubWebhookSecret  string
	GitHubAppID          string
	GitHubPrivateKeyPath string

	HostAddr    string // Firecracker bare-metal host SSH target (ip/dns)
	HostSSHKey  string // Path to SSH private key for host
	HostSSHUser string // Defaults to "ubuntu"

	HostAgentURL   string // e.g. http://host.example:9000 — enables HTTPLauncher
	HostAgentToken string // bearer token for hostagent
	HostID         string // identifier stored on runner rows; defaults to HostAddr

	// Warm pool (Phase 1 Track A). Pool members get a repo-scoped registration
	// token + --ephemeral and wait in "Listening for Jobs" until GitHub routes
	// a matching job. WarmPoolRepo empty disables the pool.
	WarmPoolRepo           string
	WarmPoolInstallationID int64
	WarmPoolSizes          map[string]int // label -> target count

	// Snapshot resume (Phase 1 Track B). Classes listed here use
	// ResumePoolMember (pre-captured Firecracker snapshot) instead of
	// LaunchPoolMember (cold boot) for pool backfill. Operator is responsible
	// for having run create-snapshot.sh on the host for each class first;
	// controlplane does not verify snapshot presence.
	SnapshotClasses map[string]bool
}

func Load() (*Config, error) {
	cfg := &Config{
		Port:                 getenv("PORT", "8080"),
		DatabaseURL:          os.Getenv("DATABASE_URL"),
		GitHubWebhookSecret:  os.Getenv("GITHUB_WEBHOOK_SECRET"),
		GitHubAppID:          os.Getenv("GITHUB_APP_ID"),
		GitHubPrivateKeyPath: os.Getenv("GITHUB_PRIVATE_KEY_PATH"),
		HostAddr:             os.Getenv("BLAZE_HOST_ADDR"),
		HostSSHKey:           os.Getenv("BLAZE_HOST_SSH_KEY"),
		HostSSHUser:          getenv("BLAZE_HOST_SSH_USER", "ubuntu"),
		HostAgentURL:         os.Getenv("BLAZE_HOST_AGENT_URL"),
		HostAgentToken:       os.Getenv("BLAZE_HOST_AGENT_TOKEN"),
		HostID:               os.Getenv("BLAZE_HOST_ID"),
		WarmPoolRepo:         os.Getenv("BLAZE_WARM_POOL_REPO"),
		WarmPoolSizes:        parsePoolSizes(os.Getenv("BLAZE_WARM_POOL_SIZES")),
		SnapshotClasses:      parseSnapshotClasses(os.Getenv("BLAZE_SNAPSHOT_CLASSES")),
	}
	if cfg.HostID == "" {
		cfg.HostID = cfg.HostAddr
	}
	if v := os.Getenv("BLAZE_WARM_POOL_INSTALLATION_ID"); v != "" {
		if n, err := strconv.ParseInt(v, 10, 64); err == nil {
			cfg.WarmPoolInstallationID = n
		}
	}

	if cfg.DatabaseURL == "" {
		return nil, fmt.Errorf("DATABASE_URL required")
	}
	if cfg.GitHubWebhookSecret == "" {
		return nil, fmt.Errorf("GITHUB_WEBHOOK_SECRET required")
	}

	return cfg, nil
}

// HTTPLauncherEnabled returns true when hostagent creds + GH App are all set.
// Preferred over SSHLauncherEnabled when both are configured.
func (c *Config) HTTPLauncherEnabled() bool {
	return c.GitHubAppID != "" &&
		c.GitHubPrivateKeyPath != "" &&
		c.HostAgentURL != "" &&
		c.HostAgentToken != ""
}

// SSHLauncherEnabled returns true when all SSH-launcher creds are present.
// If any are missing we fall back to the mock launcher.
func (c *Config) SSHLauncherEnabled() bool {
	return c.GitHubAppID != "" &&
		c.GitHubPrivateKeyPath != "" &&
		c.HostAddr != "" &&
		c.HostSSHKey != ""
}

// WarmPoolEnabled is true when the pool manager has enough config to mint
// tokens and launch pool members.
func (c *Config) WarmPoolEnabled() bool {
	return c.WarmPoolRepo != "" &&
		c.WarmPoolInstallationID != 0 &&
		len(c.WarmPoolSizes) > 0
}

// parsePoolSizes parses "label:N,label2:M" into a map. Blank entries and
// malformed entries are silently skipped (a pool config typo shouldn't block
// the controlplane from booting).
func parsePoolSizes(s string) map[string]int {
	out := map[string]int{}
	if s == "" {
		return out
	}
	for _, part := range strings.Split(s, ",") {
		part = strings.TrimSpace(part)
		if part == "" {
			continue
		}
		colon := strings.LastIndex(part, ":")
		if colon <= 0 || colon == len(part)-1 {
			continue
		}
		label := strings.TrimSpace(part[:colon])
		nStr := strings.TrimSpace(part[colon+1:])
		n, err := strconv.Atoi(nStr)
		if err != nil || n < 0 {
			continue
		}
		if label == "" {
			continue
		}
		out[label] = n
	}
	return out
}

// IsSnapshotEnabled returns true when the pool manager should prefer
// ResumePoolMember for the given class label.
func (c *Config) IsSnapshotEnabled(class string) bool {
	return c.SnapshotClasses[class]
}

// parseSnapshotClasses parses "label,label2" into a set. Follows the same
// leniency posture as parsePoolSizes — blank / empty-label entries are
// silently dropped; a typo shouldn't block the controlplane from booting.
func parseSnapshotClasses(s string) map[string]bool {
	out := map[string]bool{}
	if s == "" {
		return out
	}
	for _, part := range strings.Split(s, ",") {
		label := strings.TrimSpace(part)
		if label == "" {
			continue
		}
		out[label] = true
	}
	return out
}

func getenv(key, def string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return def
}
