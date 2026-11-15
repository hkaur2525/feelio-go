package main

import (
	"os"
	"path/filepath"
	"testing"
)

func TestLoadDotEnv(t *testing.T) {
	dir := t.TempDir()
	// A Neon-style URL: unquoted '?' and '&' are fine for godotenv (they broke shell sourcing).
	content := "FEELIO_T_URL=postgres://u:p@h/db?sslmode=require&channel_binding=require\n" +
		"FEELIO_T_KEEP=from-file\n" +
		"FEELIO_T_QUOTED=\"two words\"\n"
	if err := os.WriteFile(filepath.Join(dir, ".env"), []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	sub := filepath.Join(dir, "cmd", "server")
	if err := os.MkdirAll(sub, 0o755); err != nil {
		t.Fatal(err)
	}
	t.Chdir(sub)                              // started from a subdirectory: the parent .env must still be found
	t.Setenv("FEELIO_T_KEEP", "from-process") // real env wins
	t.Setenv("APP_ENV", "development")
	for _, k := range []string{"FEELIO_T_URL", "FEELIO_T_QUOTED"} {
		os.Unsetenv(k)
		t.Cleanup(func() { os.Unsetenv(k) })
	}

	if err := loadDotEnv(); err != nil {
		t.Fatal(err)
	}
	if got := os.Getenv("FEELIO_T_URL"); got != "postgres://u:p@h/db?sslmode=require&channel_binding=require" {
		t.Errorf("URL = %q", got)
	}
	if got := os.Getenv("FEELIO_T_KEEP"); got != "from-process" {
		t.Errorf("process env must win, got %q", got)
	}
	if got := os.Getenv("FEELIO_T_QUOTED"); got != "two words" {
		t.Errorf("quoted = %q", got)
	}
}

func TestLoadDotEnvSkippedInProduction(t *testing.T) {
	dir := t.TempDir()
	_ = os.WriteFile(filepath.Join(dir, ".env"), []byte("FEELIO_T_PROD=leaked\n"), 0o600)
	t.Chdir(dir)
	t.Setenv("APP_ENV", "production")
	os.Unsetenv("FEELIO_T_PROD")
	if err := loadDotEnv(); err != nil {
		t.Fatal(err)
	}
	if os.Getenv("FEELIO_T_PROD") != "" {
		t.Fatal(".env must not be read in production")
	}
}

func TestLoadDotEnvExplicitFile(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "secrets.env")
	if err := os.WriteFile(path, []byte("FEELIO_T_EXPLICIT=from-file\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("APP_ENV", "production") // ENV_FILE must work even in production
	t.Setenv("ENV_FILE", path)
	os.Unsetenv("FEELIO_T_EXPLICIT")
	t.Cleanup(func() { os.Unsetenv("FEELIO_T_EXPLICIT") })
	if err := loadDotEnv(); err != nil {
		t.Fatal(err)
	}
	if got := os.Getenv("FEELIO_T_EXPLICIT"); got != "from-file" {
		t.Errorf("explicit = %q", got)
	}

	t.Setenv("ENV_FILE", filepath.Join(dir, "missing.env"))
	if err := loadDotEnv(); err == nil {
		t.Fatal("a missing ENV_FILE must be an error")
	}
}
