package logging

import (
	"bytes"
	"encoding/json"
	"log/slog"
	"testing"
)

func TestCloudLoggingFieldNames(t *testing.T) {
	var buf bytes.Buffer
	log := New(&buf, slog.LevelDebug)
	log.Warn("careful", "call_id", "abc", slog.Group("g", slog.String("level", "kept")))
	log.Error("boom")

	dec := json.NewDecoder(&buf)
	var first, second map[string]any
	if err := dec.Decode(&first); err != nil {
		t.Fatal(err)
	}
	if err := dec.Decode(&second); err != nil {
		t.Fatal(err)
	}
	if first["severity"] != "WARNING" || first["message"] != "careful" || first["call_id"] != "abc" {
		t.Fatalf("record = %v", first)
	}
	if _, ok := first["level"]; ok {
		t.Fatal("slog's 'level' key must be renamed to 'severity'")
	}
	if g := first["g"].(map[string]any); g["level"] != "kept" {
		t.Fatalf("keys inside groups must not be rewritten: %v", g)
	}
	if second["severity"] != "ERROR" {
		t.Fatalf("record = %v", second)
	}
}

func TestLevelFilter(t *testing.T) {
	var buf bytes.Buffer
	log := New(&buf, slog.LevelWarn)
	log.Info("hidden")
	if buf.Len() != 0 {
		t.Fatal("info should be filtered at warn level")
	}
}
