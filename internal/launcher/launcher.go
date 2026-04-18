package launcher

import "context"

type Spec struct {
	RunnerID       int64
	Name           string
	Class          string
	VCPU           int
	RAMMiB         int
	InstallationID int64
	Repo           string // "owner/repo" — needed for per-repo JIT config minting
	Labels         []string
}

// PoolSpec is the warm-pool variant of Spec. The runner here is registered
// ahead of any specific job via a registration token + `--ephemeral` mode,
// so the job_id isn't known at launch time.
type PoolSpec struct {
	RunnerID       int64
	Name           string
	Class          string
	VCPU           int
	RAMMiB         int
	InstallationID int64
	Repo           string // "owner/repo"
	Labels         []string
}

type Result struct {
	VMID   string
	HostID string
}

type Launcher interface {
	Launch(ctx context.Context, spec Spec) (*Result, error)
	LaunchPoolMember(ctx context.Context, spec PoolSpec) (*Result, error)
	// ResumePoolMember resumes a pre-captured Firecracker snapshot for the
	// class in spec.Class. Pool manager picks this over LaunchPoolMember when
	// the class is in BLAZE_SNAPSHOT_CLASSES. Takes the same PoolSpec shape;
	// no separate ResumeSpec type.
	ResumePoolMember(ctx context.Context, spec PoolSpec) (*Result, error)
	Terminate(ctx context.Context, runnerID int64) error
}
