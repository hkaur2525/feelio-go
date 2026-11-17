//go:build e2e

package e2e

import (
	"bytes"
	"context"
	"encoding/json"
	"encoding/pem"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/hkaur2525/feelio/internal/testdb"
)

const (
	testJWTSecret = "e2e-secret-e2e-secret-e2e-secret-0123456789"
	testAPIKey    = "sk-e2e-not-a-real-key"
	testPassword  = "correct horse battery"
)

// serverBin is the cmd/server binary, built once for the whole test run.
var serverBin string

func TestMain(m *testing.M) { os.Exit(run(m)) }

func run(m *testing.M) int {
	dir, err := os.MkdirTemp("", "feelio-e2e-bin-")
	if err != nil {
		fmt.Fprintln(os.Stderr, "e2e:", err)
		return 1
	}
	defer os.RemoveAll(dir)
	serverBin = filepath.Join(dir, "feelio")
	build := exec.Command("go", "build", "-o", serverBin, "../cmd/server")
	build.Stdout, build.Stderr = os.Stderr, os.Stderr
	if err := build.Run(); err != nil {
		fmt.Fprintln(os.Stderr, "e2e: build server:", err)
		return 1
	}
	return testdb.Run(m)
}

// stack is one running Feelio server with its own freshly migrated database.
type stack struct {
	t        *testing.T
	BaseURL  string
	Pool     *pgxpool.Pool
	Provider *fakeProvider
	client   *http.Client
}

type stackOpts struct {
	env map[string]string
}

// withEnv overrides or adds server environment variables.
func withEnv(k, v string) func(*stackOpts) {
	return func(o *stackOpts) { o.env[k] = v }
}

// newStack starts the server in realtime mode (LIVE_PROVIDER=openai) pointed at a
// fake provider. Gemini is never configured, so summaries always fail; tests check
// that path. The server runs with a minimal environment, so a developer's real
// keys and .env are never used.
func newStack(t *testing.T, opts ...func(*stackOpts)) *stack {
	t.Helper()
	pool := testdb.New(t)
	prov := newFakeProvider(t)

	port := freePort(t)
	o := &stackOpts{env: map[string]string{
		"APP_ENV":         "development",
		"PORT":            fmt.Sprint(port),
		"LOG_LEVEL":       "warn",
		"DATABASE_URL":    testdb.URL(),
		"JWT_SECRET":      testJWTSecret,
		"LIVE_PROVIDER":   "openai",
		"OPENAI_API_KEY":  testAPIKey,
		"OPENAI_BASE_URL": prov.srv.URL,
		"SSL_CERT_FILE":   prov.certFile,
		"PATH":            os.Getenv("PATH"),
	}}
	for _, f := range opts {
		f(o)
	}
	var env []string
	for k, v := range o.env {
		env = append(env, k+"="+v)
	}

	var out lockedBuffer
	cmd := exec.Command(serverBin, "serve")
	cmd.Dir = t.TempDir() // so no stray .env in the repo is read
	cmd.Env = env
	cmd.Stdout, cmd.Stderr = &out, &out
	if err := cmd.Start(); err != nil {
		t.Fatalf("start server: %v", err)
	}
	exited := make(chan struct{})
	go func() { _ = cmd.Wait(); close(exited) }()
	t.Cleanup(func() {
		_ = cmd.Process.Signal(syscall.SIGTERM)
		select {
		case <-exited:
		case <-time.After(12 * time.Second):
			_ = cmd.Process.Kill()
			<-exited
		}
		if t.Failed() {
			t.Logf("server output:\n%s", out.String())
		}
	})

	s := &stack{t: t, BaseURL: fmt.Sprintf("http://127.0.0.1:%d", port), Pool: pool, Provider: prov,
		client: &http.Client{Timeout: 20 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}}

	deadline := time.Now().Add(30 * time.Second)
	for time.Now().Before(deadline) {
		select {
		case <-exited:
			t.Fatalf("server exited during startup:\n%s", out.String())
		default:
		}
		if r, err := s.client.Get(s.BaseURL + "/readyz"); err == nil {
			_ = r.Body.Close()
			if r.StatusCode == http.StatusOK {
				return s
			}
		}
		time.Sleep(100 * time.Millisecond)
	}
	t.Fatalf("server not ready after 30s:\n%s", out.String())
	return nil
}

func freePort(t *testing.T) int {
	t.Helper()
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	return l.Addr().(*net.TCPAddr).Port
}

type lockedBuffer struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (l *lockedBuffer) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.b.Write(p)
}

func (l *lockedBuffer) String() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.b.String()
}

// resp is an HTTP response with its body read.
type resp struct {
	Status int
	Header http.Header
	Body   []byte
}

func (r resp) decode(t *testing.T, v any) {
	t.Helper()
	if err := json.Unmarshal(r.Body, v); err != nil {
		t.Fatalf("decode %q: %v", r.Body, err)
	}
}

// errCode returns error.code from the API's error body, or "".
func (r resp) errCode() string {
	var e struct {
		Error struct {
			Code string `json:"code"`
		} `json:"error"`
	}
	_ = json.Unmarshal(r.Body, &e)
	return e.Error.Code
}

// errFields returns error.fields from the API's validation error body.
func (r resp) errFields() map[string]string {
	var e struct {
		Error struct {
			Fields map[string]string `json:"fields"`
		} `json:"error"`
	}
	_ = json.Unmarshal(r.Body, &e)
	return e.Error.Fields
}

// raw sends one request to an absolute path on the server, with no retries.
func (s *stack) raw(method, path, token string, body any) resp {
	s.t.Helper()
	var rd io.Reader
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			s.t.Fatal(err)
		}
		rd = bytes.NewReader(b)
	}
	req, err := http.NewRequestWithContext(context.Background(), method, s.BaseURL+path, rd)
	if err != nil {
		s.t.Fatal(err)
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	res, err := s.client.Do(req)
	if err != nil {
		s.t.Fatalf("%s %s: %v", method, path, err)
	}
	defer res.Body.Close()
	b, _ := io.ReadAll(res.Body)
	return resp{Status: res.StatusCode, Header: res.Header, Body: b}
}

// api calls /api/v1<path>. Auth endpoints are rate limited per IP, and every test
// shares one IP, so a 429 is retried a few times after a short wait.
func (s *stack) api(method, path, token string, body any) resp {
	s.t.Helper()
	var r resp
	for range 6 {
		r = s.raw(method, "/api/v1"+path, token, body)
		if r.Status != http.StatusTooManyRequests {
			return r
		}
		time.Sleep(400 * time.Millisecond)
	}
	return r
}

func (s *stack) want(r resp, status int) resp {
	s.t.Helper()
	if r.Status != status {
		s.t.Fatalf("status = %d, want %d; body: %s", r.Status, status, r.Body)
	}
	return r
}

// session is a signed-in parent.
type session struct {
	Token string
	ID    string
	Email string
}

func (s *stack) signUp(name, email string) session {
	s.t.Helper()
	r := s.want(s.api("POST", "/auth/signup", "", map[string]string{"name": name, "email": email, "password": testPassword}), http.StatusCreated)
	var out struct {
		Token string `json:"token"`
		User  struct {
			ID    string `json:"id"`
			Email string `json:"email"`
		} `json:"user"`
	}
	r.decode(s.t, &out)
	if out.Token == "" || out.User.ID == "" {
		s.t.Fatalf("signup returned no token or user: %s", r.Body)
	}
	return session{Token: out.Token, ID: out.User.ID, Email: out.User.Email}
}

// addChild creates a family member and returns its id.
func (s *stack) addChild(tok, name string) string {
	s.t.Helper()
	r := s.want(s.api("POST", "/family-members/", tok, childBody(name)), http.StatusCreated)
	var m struct {
		ID string `json:"id"`
	}
	r.decode(s.t, &m)
	return m.ID
}

func childBody(name string) map[string]any {
	return map[string]any{
		"name":          name,
		"date_of_birth": "2016-04-12",
		"profile":       map[string]any{"relationship": "Child", "is_student": true, "grade": "4th", "language": "English"},
	}
}

// fakeProvider stands in for the OpenAI Realtime API (client_secrets endpoint).
type fakeProvider struct {
	srv      *httptest.Server
	certFile string

	mu   sync.Mutex
	fail bool
	reqs []providerReq
}

type providerReq struct {
	Path         string
	Auth         string
	Instructions string
}

const fakeToken = "ek_e2e_ephemeral_token"

func newFakeProvider(t *testing.T) *fakeProvider {
	t.Helper()
	p := &fakeProvider{}
	p.srv = httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			Session struct {
				Instructions string `json:"instructions"`
			} `json:"session"`
		}
		_ = json.NewDecoder(r.Body).Decode(&body)
		p.mu.Lock()
		p.reqs = append(p.reqs, providerReq{Path: r.URL.Path, Auth: r.Header.Get("Authorization"), Instructions: body.Session.Instructions})
		fail := p.fail
		p.mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		if fail {
			w.WriteHeader(http.StatusInternalServerError)
			_, _ = io.WriteString(w, `{"error":{"message":"provider exploded"}}`)
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"value": fakeToken, "expires_at": time.Now().Add(2 * time.Minute).Unix()})
	}))
	t.Cleanup(p.srv.Close)

	pemBytes := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: p.srv.Certificate().Raw})
	p.certFile = filepath.Join(t.TempDir(), "provider-ca.pem")
	if err := os.WriteFile(p.certFile, pemBytes, 0o600); err != nil {
		t.Fatal(err)
	}
	return p
}

func (p *fakeProvider) setFail(v bool) {
	p.mu.Lock()
	p.fail = v
	p.mu.Unlock()
}

func (p *fakeProvider) requests() []providerReq {
	p.mu.Lock()
	defer p.mu.Unlock()
	return append([]providerReq(nil), p.reqs...)
}
