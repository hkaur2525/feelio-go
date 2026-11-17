//go:build e2e

package e2e

import (
	"bytes"
	"os"
	"os/exec"
	"strings"
	"testing"
	"time"
)

func TestHealthAndHeaders(t *testing.T) {
	s := newStack(t)

	if r := s.want(s.raw("GET", "/healthz", "", nil), 200); !strings.Contains(string(r.Body), "ok") {
		t.Fatalf("healthz body: %s", r.Body)
	}
	s.want(s.raw("GET", "/readyz", "", nil), 200)

	t.Run("unknown API path is JSON 404", func(t *testing.T) {
		r := s.raw("GET", "/api/v1/nope", "", nil)
		if r.Status != 404 || r.errCode() != "not_found" {
			t.Fatalf("got %d %s", r.Status, r.Body)
		}
		if ct := r.Header.Get("Content-Type"); !strings.HasPrefix(ct, "application/json") {
			t.Fatalf("content-type %q", ct)
		}
	})

	t.Run("security headers", func(t *testing.T) {
		r := s.raw("GET", "/healthz", "", nil)
		for k, want := range map[string]string{"X-Content-Type-Options": "nosniff", "X-Frame-Options": "DENY"} {
			if got := r.Header.Get(k); got != want {
				t.Errorf("%s = %q, want %q", k, got, want)
			}
		}
		if r.Header.Get("Referrer-Policy") == "" {
			t.Error("Referrer-Policy missing")
		}
	})

	t.Run("frontend is served when built", func(t *testing.T) {
		if _, err := os.Stat("../frontend/out/index.html"); err != nil {
			t.Skip("frontend/out is not built (run `make frontend-build`, then rerun)")
		}
		r := s.raw("GET", "/", "", nil)
		if r.Status != 200 || !bytes.Contains(r.Body, []byte("<html")) {
			t.Fatalf("index: %d", r.Status)
		}
		if r.Header.Get("Content-Security-Policy") == "" && r.Header.Get("Content-Security-Policy-Report-Only") == "" {
			t.Error("page has no Content-Security-Policy")
		}
		if r := s.raw("GET", "/definitely-not-a-page/", "", nil); r.Status != 404 {
			t.Errorf("unknown page status = %d, want 404", r.Status)
		}
	})
}

func TestFeaturesReportProvider(t *testing.T) {
	s := newStack(t)
	p := s.signUp("Parent", "features@example.com")
	var f struct {
		Memory       bool   `json:"memory"`
		LiveProvider string `json:"live_provider"`
	}
	s.want(s.api("GET", "/features", p.Token, nil), 200).decode(t, &f)
	if f.LiveProvider != "openai" {
		t.Errorf("live_provider = %q, want openai", f.LiveProvider)
	}
	if f.Memory {
		t.Error("memory should be off unless KG_ENABLED=true")
	}
	if r := s.api("GET", "/features", "", nil); r.Status != 401 {
		t.Errorf("features without a token = %d, want 401", r.Status)
	}
}

// The server must refuse to start with a bad config, not run half-configured.
func TestStartupRejectsBadConfig(t *testing.T) {
	cases := map[string]map[string]string{
		"short JWT secret":    {"JWT_SECRET": "too-short"},
		"unknown provider":    {"LIVE_PROVIDER": "carrier-pigeon"},
		"openai without key":  {"LIVE_PROVIDER": "openai", "OPENAI_API_KEY": ""},
		"http provider URL":   {"LIVE_PROVIDER": "openai", "OPENAI_API_KEY": "k", "OPENAI_BASE_URL": "http://insecure.example"},
		"unknown environment": {"APP_ENV": "staging"},
	}
	for name, over := range cases {
		t.Run(name, func(t *testing.T) {
			env := []string{"PATH=" + os.Getenv("PATH"), "PORT=" + "0", "DATABASE_URL=postgres://x:y@127.0.0.1:1/z", "JWT_SECRET=" + testJWTSecret}
			for k, v := range over {
				env = append(env, k+"="+v)
			}
			cmd := exec.Command(serverBin, "serve")
			cmd.Dir = t.TempDir()
			cmd.Env = env
			var out bytes.Buffer
			cmd.Stdout, cmd.Stderr = &out, &out
			if err := cmd.Start(); err != nil {
				t.Fatal(err)
			}
			done := make(chan error, 1)
			go func() { done <- cmd.Wait() }()
			select {
			case err := <-done:
				if err == nil {
					t.Fatalf("server exited 0 with a bad config:\n%s", out.String())
				}
			case <-time.After(15 * time.Second):
				_ = cmd.Process.Kill()
				t.Fatalf("server kept running with a bad config:\n%s", out.String())
			}
			if !strings.Contains(out.String(), "config") {
				t.Errorf("error does not mention config:\n%s", out.String())
			}
		})
	}
}
