package orchestrator

import (
	"strings"
	"testing"
)

func TestParseLabels(t *testing.T) {
	tests := []struct {
		name      string
		labels    []string
		wantErr   string
		wantLabel string
		wantArch  string
		wantVCPU  int
		wantRAM   int
	}{
		{
			name:    "no blaze label",
			labels:  []string{"ubuntu-latest"},
			wantErr: "no blaze label present",
		},
		{
			name:      "blaze ubuntu x64 4x",
			labels:    []string{"blaze-ubuntu-x64-4x"},
			wantLabel: "blaze-ubuntu-x64-4x",
			wantArch:  "x64",
			wantVCPU:  4,
			wantRAM:   16384,
		},
		{
			name:      "blaze arm after self-hosted",
			labels:    []string{"self-hosted", "blaze-ubuntu-arm-8x"},
			wantLabel: "blaze-ubuntu-arm-8x",
			wantArch:  "arm64",
			wantVCPU:  8,
			wantRAM:   32768,
		},
		{
			name:    "unknown blaze class",
			labels:  []string{"blaze-ubuntu-x64-999x"},
			wantErr: "unknown blaze label",
		},
		{
			name:    "empty labels",
			labels:  []string{},
			wantErr: "no blaze label present",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got, err := ParseLabels(tc.labels)
			if tc.wantErr != "" {
				if err == nil {
					t.Fatalf("expected error %q, got nil (spec=%+v)", tc.wantErr, got)
				}
				if !strings.Contains(err.Error(), tc.wantErr) {
					t.Fatalf("expected error containing %q, got %q", tc.wantErr, err.Error())
				}
				return
			}
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if got.Label != tc.wantLabel {
				t.Errorf("Label: got %q, want %q", got.Label, tc.wantLabel)
			}
			if got.Arch != tc.wantArch {
				t.Errorf("Arch: got %q, want %q", got.Arch, tc.wantArch)
			}
			if got.VCPU != tc.wantVCPU {
				t.Errorf("VCPU: got %d, want %d", got.VCPU, tc.wantVCPU)
			}
			if got.RAMMiB != tc.wantRAM {
				t.Errorf("RAMMiB: got %d, want %d", got.RAMMiB, tc.wantRAM)
			}
		})
	}
}
