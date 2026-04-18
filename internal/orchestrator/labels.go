package orchestrator

import (
	"fmt"
	"strings"
)

type RunnerSpec struct {
	Label  string
	OS     string
	Arch   string
	Size   string
	VCPU   int
	RAMMiB int
}

var runnerClasses = map[string]RunnerSpec{
	"blaze-ubuntu-x64-2x":  {OS: "ubuntu", Arch: "x64", Size: "2x", VCPU: 2, RAMMiB: 8192},
	"blaze-ubuntu-x64-4x":  {OS: "ubuntu", Arch: "x64", Size: "4x", VCPU: 4, RAMMiB: 16384},
	"blaze-ubuntu-x64-8x":  {OS: "ubuntu", Arch: "x64", Size: "8x", VCPU: 8, RAMMiB: 32768},
	"blaze-ubuntu-x64-16x": {OS: "ubuntu", Arch: "x64", Size: "16x", VCPU: 16, RAMMiB: 65536},
	"blaze-ubuntu-arm-2x":  {OS: "ubuntu", Arch: "arm64", Size: "2x", VCPU: 2, RAMMiB: 8192},
	"blaze-ubuntu-arm-4x":  {OS: "ubuntu", Arch: "arm64", Size: "4x", VCPU: 4, RAMMiB: 16384},
	"blaze-ubuntu-arm-8x":  {OS: "ubuntu", Arch: "arm64", Size: "8x", VCPU: 8, RAMMiB: 32768},
}

func ParseLabels(labels []string) (*RunnerSpec, error) {
	for _, l := range labels {
		if !strings.HasPrefix(l, "blaze-") {
			continue
		}
		if spec, ok := runnerClasses[l]; ok {
			spec.Label = l
			return &spec, nil
		}
		return nil, fmt.Errorf("unknown blaze label: %s", l)
	}
	return nil, fmt.Errorf("no blaze label present")
}

// ClassSpec returns the (vcpu, ram) for a blaze class label. Used by the pool
// manager during wiring so it can size pre-booted pool members per class.
func ClassSpec(label string) (vcpu, ramMiB int, ok bool) {
	spec, found := runnerClasses[label]
	if !found {
		return 0, 0, false
	}
	return spec.VCPU, spec.RAMMiB, true
}
