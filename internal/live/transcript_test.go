package live

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestTranscriptMergesFragmentsAndSplitsOnSpeakerChange(t *testing.T) {
	tr := NewTranscript()
	if c := tr.Add(RoleMember, "Hi "); c != nil {
		t.Fatal("first fragment should not close anything")
	}
	tr.Add(RoleMember, "there")
	closed := tr.Add(RoleCompanion, "Hello! ")
	if closed == nil || closed.Role != RoleMember || closed.Text != "Hi there" {
		t.Fatalf("closed = %+v", closed)
	}
	tr.Add(RoleCompanion, "How was school?")
	end := tr.EndTurn()
	if end == nil || end.Text != "Hello! How was school?" {
		t.Fatalf("end = %+v", end)
	}
	if tr.EndTurn() != nil {
		t.Fatal("second EndTurn must be a no-op")
	}
	if got := tr.Snapshot(); len(got) != 2 {
		t.Fatalf("snapshot = %+v", got)
	}
}

func TestSnapshotIncludesInProgressTurnWithoutClosingIt(t *testing.T) {
	tr := NewTranscript()
	tr.Add(RoleMember, "partial")
	if got := tr.Snapshot(); len(got) != 1 || got[0].Text != "partial" {
		t.Fatalf("snapshot = %+v", got)
	}
	tr.Add(RoleMember, " sentence")
	if end := tr.EndTurn(); end == nil || end.Text != "partial sentence" {
		t.Fatalf("turn should still be open: %+v", end)
	}
}

func TestEmptyAndWhitespaceAreIgnored(t *testing.T) {
	tr := NewTranscript()
	tr.Add(RoleMember, "")
	tr.Add(RoleMember, "   ")
	if tr.EndTurn() != nil || tr.Len() != 0 {
		t.Fatal("whitespace-only turns must be dropped")
	}
	if string(tr.JSON()) != "[]" {
		t.Fatalf("empty transcript JSON = %s", tr.JSON())
	}
}

func TestLoadRoundTrip(t *testing.T) {
	a := NewTranscript()
	a.Add(RoleMember, "one")
	a.EndTurn()
	b := NewTranscript()
	if err := b.Load(a.JSON()); err != nil {
		t.Fatal(err)
	}
	b.Add(RoleCompanion, "two")
	b.EndTurn()
	var turns []Turn
	if err := json.Unmarshal(b.JSON(), &turns); err != nil || len(turns) != 2 || turns[0].Text != "one" {
		t.Fatalf("turns = %+v err=%v", turns, err)
	}
	if err := b.Load(json.RawMessage(`{"not":"array"}`)); err == nil {
		t.Fatal("expected error for malformed transcript")
	}
}

func TestTailKeepsMostRecentWithinBudget(t *testing.T) {
	turns := []Turn{
		{Role: RoleMember, Text: strings.Repeat("a", 50)},
		{Role: RoleCompanion, Text: "b"},
		{Role: RoleMember, Text: "c"},
	}
	got := Tail(turns, 30)
	if !strings.Contains(got, "Speaker: c") || strings.Contains(got, "aaaa") {
		t.Fatalf("tail = %q", got)
	}
	if !strings.HasPrefix(got, "Companion: b") {
		t.Fatalf("order should be chronological: %q", got)
	}
}
