// Package hostagent defines the wire types shared by cmd/hostagent
// (runs on the bare-metal host) and internal/launcher.HTTPLauncher
// (runs in the controlplane).
package hostagent

import "time"

type LaunchRequest struct {
	RunnerID  int64  `json:"runner_id"`
	VCPU      int    `json:"vcpu"`
	MemMiB    int    `json:"mem_mib"`
	JITConfig string `json:"jitconfig"`
}

// LaunchPoolRequest is the warm-pool variant. The guest gets a registration
// token + ephemeral config (name/labels/repo/url) instead of a pre-baked JIT.
type LaunchPoolRequest struct {
	RunnerID        int64  `json:"runner_id"`
	VCPU            int    `json:"vcpu"`
	MemMiB          int    `json:"mem_mib"`
	RegTokenPayload string `json:"regtoken_payload"`
}

type LaunchResponse struct {
	RunnerID int64  `json:"runner_id"`
	VMID     string `json:"vm_id"`
	GuestIP  string `json:"guest_ip"`
	MAC      string `json:"mac"`
	Tap      string `json:"tap"`
	PID      int    `json:"pid"`
}

type VMState struct {
	RunnerID  int64     `json:"runner_id"`
	VMID      string    `json:"vm_id"`
	GuestIP   string    `json:"guest_ip"`
	MAC       string    `json:"mac"`
	Tap       string    `json:"tap"`
	PID       int       `json:"pid"`
	StartedAt time.Time `json:"started_at"`
}

// ResumePoolRequest asks the hostagent to resume a pre-captured Firecracker
// snapshot for the given pool class. RegTokenPayload is the same base64
// KEY=VALUE bundle format used by LaunchPoolRequest (produced by
// launcher.buildRegTokenPayload). The hostagent decodes it and pushes the
// fields into MMDS so the guest can complete registration post-resume.
type ResumePoolRequest struct {
	RunnerID        int64  `json:"runner_id"`
	Class           string `json:"class"`
	RegTokenPayload string `json:"regtoken_payload"`
}

// CreateSnapshotRequest asks the hostagent to bake a new snapshot for a class.
// Operator-triggered; expected to run once per class per host install and
// again after rootfs rebakes.
type CreateSnapshotRequest struct {
	Class  string `json:"class"`
	VCPU   int    `json:"vcpu"`
	MemMiB int    `json:"mem_mib"`
}

// SnapshotInfo is returned by GET /snapshots and POST /snapshot/create.
// ReadyAt is the mtime of the `ready` marker file under the snapshot dir.
type SnapshotInfo struct {
	Class   string    `json:"class"`
	ReadyAt time.Time `json:"ready_at"`
}

type ErrorResponse struct {
	Error string `json:"error"`
}
