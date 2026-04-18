package config

import (
	"reflect"
	"testing"
)

func TestParsePoolSizes(t *testing.T) {
	tests := []struct {
		name string
		in   string
		want map[string]int
	}{
		{
			name: "empty string",
			in:   "",
			want: map[string]int{},
		},
		{
			name: "single entry",
			in:   "blaze-ubuntu-x64-2x:3",
			want: map[string]int{"blaze-ubuntu-x64-2x": 3},
		},
		{
			name: "multiple entries",
			in:   "blaze-ubuntu-x64-2x:3,blaze-ubuntu-x64-4x:1",
			want: map[string]int{
				"blaze-ubuntu-x64-2x": 3,
				"blaze-ubuntu-x64-4x": 1,
			},
		},
		{
			name: "whitespace tolerated",
			in:   " blaze-ubuntu-x64-2x : 2 , blaze-ubuntu-x64-4x : 5 ",
			want: map[string]int{
				"blaze-ubuntu-x64-2x": 2,
				"blaze-ubuntu-x64-4x": 5,
			},
		},
		{
			name: "malformed entries skipped (no colon)",
			in:   "blaze-ubuntu-x64-2x,blaze-ubuntu-x64-4x:2",
			want: map[string]int{"blaze-ubuntu-x64-4x": 2},
		},
		{
			name: "malformed entries skipped (non-numeric count)",
			in:   "blaze-ubuntu-x64-2x:abc,blaze-ubuntu-x64-4x:2",
			want: map[string]int{"blaze-ubuntu-x64-4x": 2},
		},
		{
			name: "malformed entries skipped (empty label)",
			in:   ":3,blaze-ubuntu-x64-4x:2",
			want: map[string]int{"blaze-ubuntu-x64-4x": 2},
		},
		{
			name: "zero count retained",
			in:   "blaze-ubuntu-x64-2x:0",
			want: map[string]int{"blaze-ubuntu-x64-2x": 0},
		},
		{
			name: "negative count skipped",
			in:   "blaze-ubuntu-x64-2x:-1,blaze-ubuntu-x64-4x:2",
			want: map[string]int{"blaze-ubuntu-x64-4x": 2},
		},
		{
			name: "trailing comma ignored",
			in:   "blaze-ubuntu-x64-2x:3,",
			want: map[string]int{"blaze-ubuntu-x64-2x": 3},
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := parsePoolSizes(tc.in)
			if !reflect.DeepEqual(got, tc.want) {
				t.Errorf("parsePoolSizes(%q) = %v, want %v", tc.in, got, tc.want)
			}
		})
	}
}

func TestParseSnapshotClasses(t *testing.T) {
	tests := []struct {
		name string
		in   string
		want map[string]bool
	}{
		{
			name: "empty string",
			in:   "",
			want: map[string]bool{},
		},
		{
			name: "single class",
			in:   "blaze-ubuntu-x64-2x",
			want: map[string]bool{"blaze-ubuntu-x64-2x": true},
		},
		{
			name: "multiple classes",
			in:   "blaze-ubuntu-x64-2x,blaze-ubuntu-x64-4x",
			want: map[string]bool{
				"blaze-ubuntu-x64-2x": true,
				"blaze-ubuntu-x64-4x": true,
			},
		},
		{
			name: "whitespace tolerated",
			in:   " blaze-ubuntu-x64-2x , blaze-ubuntu-x64-4x ",
			want: map[string]bool{
				"blaze-ubuntu-x64-2x": true,
				"blaze-ubuntu-x64-4x": true,
			},
		},
		{
			name: "blank entries skipped",
			in:   "blaze-ubuntu-x64-2x,,blaze-ubuntu-x64-4x",
			want: map[string]bool{
				"blaze-ubuntu-x64-2x": true,
				"blaze-ubuntu-x64-4x": true,
			},
		},
		{
			name: "trailing comma ignored",
			in:   "blaze-ubuntu-x64-2x,",
			want: map[string]bool{"blaze-ubuntu-x64-2x": true},
		},
		{
			name: "whitespace-only entry skipped",
			in:   "blaze-ubuntu-x64-2x,   ,blaze-ubuntu-x64-4x",
			want: map[string]bool{
				"blaze-ubuntu-x64-2x": true,
				"blaze-ubuntu-x64-4x": true,
			},
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := parseSnapshotClasses(tc.in)
			if !reflect.DeepEqual(got, tc.want) {
				t.Errorf("parseSnapshotClasses(%q) = %v, want %v", tc.in, got, tc.want)
			}
		})
	}
}

func TestIsSnapshotEnabled(t *testing.T) {
	c := &Config{SnapshotClasses: map[string]bool{"blaze-ubuntu-x64-2x": true}}
	if !c.IsSnapshotEnabled("blaze-ubuntu-x64-2x") {
		t.Error("expected snapshot enabled for blaze-ubuntu-x64-2x")
	}
	if c.IsSnapshotEnabled("blaze-ubuntu-x64-4x") {
		t.Error("did not expect snapshot enabled for blaze-ubuntu-x64-4x")
	}
	// nil map must also be safe.
	empty := &Config{}
	if empty.IsSnapshotEnabled("anything") {
		t.Error("nil snapshot map should report disabled")
	}
}
