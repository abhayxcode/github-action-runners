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
