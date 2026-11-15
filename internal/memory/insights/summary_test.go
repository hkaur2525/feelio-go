package insights

import (
	"context"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/hkaur2525/feelio/internal/memory/kg"
	"github.com/hkaur2525/feelio/internal/memory/kg/kgtest"
)

func TestValidSummaryDays(t *testing.T) {
	for _, d := range []int{0, 30, 90} {
		if !ValidSummaryDays(d) {
			t.Errorf("%d should be valid", d)
		}
	}
	for _, d := range []int{-1, 7, 31, 365} {
		if ValidSummaryDays(d) {
			t.Errorf("%d should be invalid", d)
		}
	}
	if normalizeSummaryDays(0) != 90 || normalizeSummaryDays(30) != 30 || normalizeSummaryDays(90) != 90 {
		t.Error("normalizeSummaryDays")
	}
}

func TestGroupSharesIncludesAllGroupsAndShares(t *testing.T) {
	counts := []kg.GroupCount{{Group: kg.GroupWorried, Sessions: 3, Mentions: 5}, {Group: kg.GroupLow, Sessions: 1, Mentions: 1}}
	emotions := []kg.WindowNodeStat{
		{Node: kg.Node{Key: "left_out", Name: "left out"}, WindowSessions: 1},
		{Node: kg.Node{Key: "worried", Name: "worried"}, WindowSessions: 2},
		{Node: kg.Node{Key: "scared", Name: "scared"}, WindowSessions: 3},
	}
	got := groupShares(counts, emotions)
	if len(got) != 4 {
		t.Fatalf("groups = %d, want 4", len(got))
	}
	for i, g := range kg.EmotionGroups {
		if got[i].Group != g {
			t.Errorf("group %d = %s, want %s (display order)", i, got[i].Group, g)
		}
		if got[i].Emotions == nil {
			t.Errorf("%s emotions must be an empty slice, not nil", g)
		}
	}
	if got[0].Sessions != 0 || got[0].Share != 0 {
		t.Errorf("positive = %+v", got[0])
	}
	if w := got[3]; w.Share != 0.75 || len(w.Emotions) != 2 || w.Emotions[0].Key != "scared" {
		t.Errorf("worried = %+v (want share .75 and emotions sorted by sessions)", w)
	}
	if g, label, n, share := topGroup(got); g != kg.GroupWorried || label == "" || n != 3 || share != 0.75 {
		t.Errorf("topGroup = %s %q %d %v", g, label, n, share)
	}
	if g, _, _, _ := topGroup(groupShares(nil, nil)); g != "" {
		t.Errorf("no feelings should give no top group, got %q", g)
	}
}

func TestWeeklyGroupsPivotsAndSorts(t *testing.T) {
	w1 := time.Date(2026, 4, 6, 0, 0, 0, 0, time.UTC)
	w2 := w1.AddDate(0, 0, 7)
	got := weeklyGroups([]kg.GroupWeekCount{
		{WeekStart: w2, Group: kg.GroupLow, Sessions: 2},
		{WeekStart: w1, Group: kg.GroupWorried, Sessions: 1},
		{WeekStart: w1, Group: kg.GroupPositive, Sessions: 3},
	})
	if len(got) != 2 || !got[0].WeekStart.Equal(w1) || !got[1].WeekStart.Equal(w2) {
		t.Fatalf("weeks = %+v", got)
	}
	if got[0].Groups[kg.GroupPositive] != 3 || got[0].Groups[kg.GroupWorried] != 1 || got[0].Groups[kg.GroupLow] != 0 || len(got[0].Groups) != 4 {
		t.Errorf("week 1 = %v", got[0].Groups)
	}
	if empty := weeklyGroups(nil); empty == nil || len(empty) != 0 {
		t.Errorf("empty = %v", empty)
	}
}

func TestThemeStatus(t *testing.T) {
	from := time.Date(2026, 2, 1, 0, 0, 0, 0, time.UTC)
	mk := func(first time.Time, sessions int) kg.WindowNodeStat {
		return kg.WindowNodeStat{Node: kg.Node{Label: kg.LabelTheme, Key: "x", Name: "x", FirstSeen: first}, WindowSessions: sessions}
	}
	if s := themeOf(mk(from.AddDate(0, 0, 3), 1), from).Status; s != "new" {
		t.Errorf("first seen in window = %s", s)
	}
	if s := themeOf(mk(from.AddDate(0, 0, -10), 2), from).Status; s != "recurring" {
		t.Errorf("earlier, 2 sessions = %s", s)
	}
	if s := themeOf(mk(from.AddDate(0, 0, -10), 1), from).Status; s != "earlier" {
		t.Errorf("earlier, 1 session = %s", s)
	}
}

func TestPeopleFeelingsGroupsSortsAndLimits(t *testing.T) {
	a, b := uuid.New(), uuid.New()
	t1 := time.Date(2026, 4, 1, 0, 0, 0, 0, time.UTC)
	t2 := t1.AddDate(0, 0, 5)
	got := peopleFeelings([]kg.PersonGroupCount{
		{PersonID: a, Name: "Ann", Group: kg.GroupLow, Sessions: 1, LastAt: t1},
		{PersonID: b, Name: "Ben", Group: kg.GroupPositive, Sessions: 2, LastAt: t1},
		{PersonID: b, Name: "Ben", Group: kg.GroupWorried, Sessions: 1, LastAt: t2},
	}, 8)
	if len(got) != 2 || got[0].Name != "Ben" || got[0].Total != 3 || !got[0].LastSeen.Equal(t2) || got[0].Groups[kg.GroupPositive] != 2 {
		t.Errorf("people = %+v", got)
	}
	if limited := peopleFeelings([]kg.PersonGroupCount{
		{PersonID: a, Name: "Ann", Group: kg.GroupLow, Sessions: 1, LastAt: t1},
		{PersonID: b, Name: "Ben", Group: kg.GroupLow, Sessions: 2, LastAt: t1},
	}, 1); len(limited) != 1 || limited[0].Name != "Ben" {
		t.Errorf("limited = %+v", limited)
	}
}

func TestSummaryEndToEnd(t *testing.T) {
	svc, in, pool := setup(t)
	ctx := context.Background()
	m := kgtest.NewMember(t, pool, "Alex")
	other := kgtest.NewMember(t, pool, "Other")
	ingestAt(t, in, pool, m, now.AddDate(0, 0, -10))
	ingestAt(t, in, pool, m, now.AddDate(0, 0, -2))
	ingestAt(t, in, pool, m, now.AddDate(0, 0, -50)) // outside 30 days, inside 90
	ingestAt(t, in, pool, other, now.AddDate(0, 0, -3))

	s, err := svc.Summary(ctx, m.ID, 0)
	if err != nil {
		t.Fatal(err)
	}
	if s.WindowDays != 90 || s.Headline.Conversations != 3 || s.Headline.Analyzed != 3 {
		t.Errorf("90-day headline = %+v", s.Headline)
	}
	if s.Headline.TopGroup != kg.GroupLow || s.Headline.TopGroupSessions != 3 {
		t.Errorf("top group = %q (%d), want %q in 3 conversations", s.Headline.TopGroup, s.Headline.TopGroupSessions, kg.GroupLow)
	}
	if len(s.EmotionMix.Current) != 4 || len(s.EmotionMix.Prior) != 4 {
		t.Errorf("mix must always list four groups: %+v", s.EmotionMix)
	}
	if len(s.EmotionWeekly) == 0 || len(s.ConversationsWeekly) == 0 {
		t.Errorf("weekly series missing: %d %d", len(s.EmotionWeekly), len(s.ConversationsWeekly))
	}

	s30, err := svc.Summary(ctx, m.ID, 30)
	if err != nil {
		t.Fatal(err)
	}
	if s30.WindowDays != 30 || s30.Headline.Conversations != 2 || s30.Headline.PriorConversations != 1 {
		t.Errorf("30-day headline = %+v", s30.Headline)
	}

	// A child with no data gets empty arrays, never nil, and never sees other children.
	empty, err := svc.Summary(ctx, kgtest.NewMember(t, pool, "Empty").ID, 90)
	if err != nil {
		t.Fatal(err)
	}
	if empty.Headline.Conversations != 0 || empty.Headline.TopGroup != "" {
		t.Errorf("empty headline = %+v", empty.Headline)
	}
	if empty.Themes == nil || empty.Helps == nil || empty.Triggers == nil || empty.Surges == nil ||
		empty.PeopleFeelings == nil || empty.EmotionWeekly == nil || empty.ConversationsWeekly == nil {
		t.Errorf("slices must be non-nil: %+v", empty)
	}
}
