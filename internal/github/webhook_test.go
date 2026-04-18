package github

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"testing"
)

func sign(secret, body []byte) string {
	mac := hmac.New(sha256.New, secret)
	mac.Write(body)
	return hex.EncodeToString(mac.Sum(nil))
}

func TestVerifySignature(t *testing.T) {
	secret := []byte("topsecret")
	body := []byte(`{"action":"queued"}`)
	good := sign(secret, body)

	tests := []struct {
		name   string
		secret []byte
		body   []byte
		sig    string
		want   bool
	}{
		{
			name:   "empty sig",
			secret: secret,
			body:   body,
			sig:    "",
			want:   false,
		},
		{
			name:   "correct sha256 prefix and hex",
			secret: secret,
			body:   body,
			sig:    "sha256=" + good,
			want:   true,
		},
		{
			name:   "wrong hex with correct prefix",
			secret: secret,
			body:   body,
			sig:    "sha256=" + hex.EncodeToString(make([]byte, 32)),
			want:   false,
		},
		{
			name:   "right hex but no sha256 prefix",
			secret: secret,
			body:   body,
			sig:    good,
			want:   false,
		},
		{
			name:   "different body produces mismatch",
			secret: secret,
			body:   []byte(`{"action":"completed"}`),
			sig:    "sha256=" + good,
			want:   false,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := verifySignature(tc.secret, tc.body, tc.sig)
			if got != tc.want {
				t.Errorf("verifySignature = %v, want %v", got, tc.want)
			}
		})
	}
}
