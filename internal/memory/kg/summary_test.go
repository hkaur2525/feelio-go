package kg

import (
	"context"
	"testing"
	"time"

	"github.com/hkaur2525/feelio/internal/memory/kg/kgtest"
	"github.com/hkaur2525/feelio/internal/testdb"
)

var (
	worriedKey = sessionNode{LabelEmotion, "worried", "worried", 1}
	scaredKey  = sessionNode{LabelEmotion, "scared", "scared", 2}
	happyKey   = sessionNode{LabelEmotion, "happy", "happy", 1}
)

func groupSessions(cs []GroupCount, g string) int {
	for _, c := range cs {
		if c.Group == g {
			return c.Sessions
		}
	}
	return 0
}

func TestEmotionGroupCountsCountCallsOncePerGroupAndRespectWindow(t *testing.T) {
	pool := testdb.NewKG(t)
	ctx := context.Background()
	m := kgtest.NewMember(t, pool, "Alex")
	other := kgtest.NewMember(t, pool, "Other")

	now := day0.AddDate(0, 0, 100)
	inWindow := now.AddDate(0, 0, -5)
	old := now.AddDate(0, 0, -60)

	// One call with two feelings of the same group (worried + scared) and a happy one.
	c1 := kgtest.NewCall(t, pool, m, inWindow, "[]")
	writeSession(t, pool, m, c1, inWindow, []sessionNode{self, worriedKey, scaredKey, happyKey}, nil)
	// A second call in the window with only a worried feeling.
	c2 := kgtest.NewCall(t, pool, m, inWindow.AddDate(0, 0, -1), "[]")
	writeSession(t, pool, m, c2, inWindow.AddDate(0, 0, -1), []sessionNode{self, worriedKey}, nil)
	// An old call, outside a 30-day window but inside a 90-day one.
	c3 := kgtest.NewCall(t, pool, m, old, "[]")
	writeSession(t, pool, m, c3, old, []sessionNode{self, worriedKey}, nil)
	// Another child must never leak in.
	co := kgtest.NewCall(t, pool, other, inWindow, "[]")
	writeSession(t, pool, other, co, inWindow, []sessionNode{self, worriedKey}, nil)

	w30 := Window{From: now.AddDate(0, 0, -30), To: now.Add(time.Second)}
	got, err := EmotionGroupCounts(ctx, pool, m.ID, w30)
	if err != nil {
		t.Fatal(err)
	}
	if s := groupSessions(got, GroupWorried); s != 2 {
		t.Errorf("worried sessions (30d) = %d, want 2 (two feelings in one call count once)", s)
	}
	for _, c := range got {
		if c.Group == GroupWorried && c.Mentions != 4 { // c1: 1+2, c2: 1
			t.Errorf("worried mentions (30d) = %d, want 4", c.Mentions)
		}
	}
	if s := groupSessions(got, GroupPositive); s != 1 {
		t.Errorf("positive sessions (30d) = %d, want 1", s)
	}

	w90 := Window{From: now.AddDate(0, 0, -90), To: now.Add(time.Second)}
	got, err = EmotionGroupCounts(ctx, pool, m.ID, w90)
	if err != nil {
		t.Fatal(err)
	}
	if s := groupSessions(got, GroupWorried); s != 3 {
		t.Errorf("worried sessions (90d) = %d, want 3", s)
	}

	// The all-time counter on the node differs from the windowed count.
	n := nodeByKey(t, pool, m, LabelEmotion, "worried")
	if n.DistinctSessions != 3 {
		t.Errorf("all-time worried sessions = %d, want 3", n.DistinctSessions)
	}

	weekly, err := EmotionGroupWeekly(ctx, pool, m.ID, w30)
	if err != nil {
		t.Fatal(err)
	}
	total := 0
	for _, wk := range weekly {
		if wk.Group == GroupWorried {
			total += wk.Sessions
		}
	}
	if total < 2 { // the two calls may fall in one or two weeks
		t.Errorf("weekly worried total = %d, want at least 2", total)
	}
}

func TestCallCountsAndWeekly(t *testing.T) {
	pool := testdb.NewKG(t)
	ctx := context.Background()
	m := kgtest.NewMember(t, pool, "Alex")
	now := day0.AddDate(0, 0, 50)

	a := kgtest.NewCall(t, pool, m, now.AddDate(0, 0, -3), "[]")
	kgtest.NewRun(t, pool, m, a)
	kgtest.NewCall(t, pool, m, now.AddDate(0, 0, -2), "[]")  // not analysed
	kgtest.NewCall(t, pool, m, now.AddDate(0, 0, -45), "[]") // outside a 30-day window

	w := Window{From: now.AddDate(0, 0, -30), To: now.Add(time.Second)}
	c, err := CountCalls(ctx, pool, m.ID, w)
	if err != nil {
		t.Fatal(err)
	}
	if c.Completed != 2 || c.Analyzed != 1 {
		t.Errorf("counts = %+v, want 2 completed and 1 analysed", c)
	}
	weeks, err := CompletedCallsWeekly(ctx, pool, m.ID, w)
	if err != nil {
		t.Fatal(err)
	}
	sum := 0
	for _, wk := range weeks {
		sum += wk.Count
	}
	if sum != 2 {
		t.Errorf("weekly total = %d, want 2", sum)
	}
}

func TestWindowNodesAndEdgesCountSessionsInWindow(t *testing.T) {
	pool := testdb.NewKG(t)
	ctx := context.Background()
	m := kgtest.NewMember(t, pool, "Alex")
	now := day0.AddDate(0, 0, 100)

	old := now.AddDate(0, 0, -80)
	recent := now.AddDate(0, 0, -4)
	nodes := []sessionNode{self, sad, lunch}
	edges := []sessionEdge{{0, 1, RelExperiences, InferStated, 1}, {1, 2, RelTriggeredBy, InferObserved, 1}}
	writeSession(t, pool, m, kgtest.NewCall(t, pool, m, old, "[]"), old, nodes, edges)
	writeSession(t, pool, m, kgtest.NewCall(t, pool, m, recent, "[]"), recent, nodes, edges)

	w30 := Window{From: now.AddDate(0, 0, -30), To: now.Add(time.Second)}
	got, err := WindowNodes(ctx, pool, m.ID, []string{LabelSituation}, w30, 10)
	if err != nil || len(got) != 1 {
		t.Fatalf("WindowNodes: %v %v", got, err)
	}
	if got[0].WindowSessions != 1 || got[0].DistinctSessions != 2 {
		t.Errorf("window=%d all-time=%d, want 1 and 2", got[0].WindowSessions, got[0].DistinctSessions)
	}
	if got[0].DecayedWeight <= 0 || got[0].DecayedWeight > 1 {
		t.Errorf("decayed weight = %v, want in (0, 1]", got[0].DecayedWeight)
	}

	es, err := WindowEdges(ctx, pool, m.ID, []string{RelTriggeredBy}, w30, 10)
	if err != nil || len(es) != 1 {
		t.Fatalf("WindowEdges: %v %v", es, err)
	}
	if es[0].WindowSessions != 1 || es[0].DistinctSessions != 2 || es[0].SourceKey != "sad" {
		t.Errorf("edge: window=%d all-time=%d source=%s", es[0].WindowSessions, es[0].DistinctSessions, es[0].SourceKey)
	}

	// A window that holds nothing returns empty, non-nil slices.
	empty := Window{From: now.AddDate(0, 0, -300), To: now.AddDate(0, 0, -200)}
	if ns, err := WindowNodes(ctx, pool, m.ID, nil, empty, 10); err != nil || ns == nil || len(ns) != 0 {
		t.Errorf("empty nodes = %v %v", ns, err)
	}
	if es, err := WindowEdges(ctx, pool, m.ID, nil, empty, 10); err != nil || es == nil || len(es) != 0 {
		t.Errorf("empty edges = %v %v", es, err)
	}
}

func TestPersonEmotionGroups(t *testing.T) {
	pool := testdb.NewKG(t)
	ctx := context.Background()
	m := kgtest.NewMember(t, pool, "Alex")
	other := kgtest.NewMember(t, pool, "Other")
	now := day0.AddDate(0, 0, 100)
	at := now.AddDate(0, 0, -3)

	// sad and lonely are both in the "low" group; worried is in "worried".
	lonely := sessionNode{LabelEmotion, "lonely", "lonely", 1}
	nodes := []sessionNode{sam, sad, lonely, worriedKey}
	edges := []sessionEdge{
		{1, 0, RelFeelsAbout, InferStated, 1},
		{2, 0, RelFeelsAbout, InferStated, 1},
		{3, 0, RelFeelsAbout, InferObserved, 1},
	}
	writeSession(t, pool, m, kgtest.NewCall(t, pool, m, at, "[]"), at, nodes, edges)
	writeSession(t, pool, other, kgtest.NewCall(t, pool, other, at, "[]"), at, nodes, edges)

	w := Window{From: now.AddDate(0, 0, -30), To: now.Add(time.Second)}
	got, err := PersonEmotionGroups(ctx, pool, m.ID, w)
	if err != nil {
		t.Fatal(err)
	}
	by := map[string]int{}
	for _, g := range got {
		if g.Key != "sam" {
			t.Errorf("unexpected person %q", g.Key)
		}
		by[g.Group] = g.Sessions
	}
	if by[GroupLow] != 1 || by[GroupWorried] != 1 || len(by) != 2 {
		t.Errorf("by group = %v, want low=1 (two feelings, one call) and worried=1", by)
	}
}
