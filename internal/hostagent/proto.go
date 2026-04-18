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

type ErrorResponse struct {
	Error string `json:"error"`
}
