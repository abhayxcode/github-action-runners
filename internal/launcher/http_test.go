package launcher

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestHTTPLauncherTerminate(t *testing.T) {
	tests := []struct {
		name       string
		serverCode int
		wantErr    bool
	}{
		{"204 no content", http.StatusNoContent, false},
		{"200 ok", http.StatusOK, false},
		{"500 surfaces error", http.StatusInternalServerError, true},
		{"401 surfaces error", http.StatusUnauthorized, true},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			var gotAuth, gotPath, gotMethod string
			ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				gotAuth = r.Header.Get("Authorization")
				gotPath = r.URL.Path
				gotMethod = r.Method
				w.WriteHeader(tc.serverCode)
			}))
			defer ts.Close()

			l := NewHTTP(HTTPLauncherConfig{
				BaseURL: ts.URL,
				Token:   "secret",
				HostID:  "host-1",
			})

			err := l.Terminate(context.Background(), 42)
			if (err != nil) != tc.wantErr {
				t.Errorf("err=%v wantErr=%v", err, tc.wantErr)
			}
			if gotAuth != "Bearer secret" {
				t.Errorf("auth=%q", gotAuth)
			}
			if gotPath != "/vm/42/terminate" {
				t.Errorf("path=%q", gotPath)
			}
			if gotMethod != http.MethodPost {
				t.Errorf("method=%q", gotMethod)
			}
		})
	}
}

func TestHTTPLauncherTerminateContextCancel(t *testing.T) {
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusNoContent)
	}))
	defer ts.Close()

	l := NewHTTP(HTTPLauncherConfig{BaseURL: ts.URL, Token: "t"})
	ctx, cancel := context.WithCancel(context.Background())
	cancel() // already cancelled — http.Client must fail immediately

	err := l.Terminate(ctx, 1)
	if err == nil || !strings.Contains(err.Error(), "context canceled") {
		t.Errorf("want context canceled err, got %v", err)
	}
}
