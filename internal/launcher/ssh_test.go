package launcher

import "testing"

func TestExtractKV(t *testing.T) {
	tests := []struct {
		name string
		in   string
		key  string
		want string
	}{
		{
			name: "basic lookup",
			in:   "VM_ID=10\nGUEST_IP=172.16.0.5\n",
			key:  "GUEST_IP",
			want: "172.16.0.5",
		},
		{
			name: "missing key",
			in:   "VM_ID=10\n",
			key:  "GUEST_IP",
			want: "",
		},
		{
			name: "key on last line of many",
			in:   "FOO=1\nBAR=2\nVM_ID=42\n",
			key:  "VM_ID",
			want: "42",
		},
		{
			name: "value whitespace trimmed",
			in:   "GUEST_IP=  172.16.0.5  \n",
			key:  "GUEST_IP",
			want: "172.16.0.5",
		},
		{
			name: "lowercase key in input does not match regex",
			in:   "guest_ip=172.16.0.5\n",
			key:  "guest_ip",
			want: "",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := extractKV(tc.in, tc.key)
			if got != tc.want {
				t.Errorf("extractKV = %q, want %q", got, tc.want)
			}
		})
	}
}
