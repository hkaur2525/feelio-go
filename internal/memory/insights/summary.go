package insights

import (
	"context"
	"slices"
	"sort"
	"time"

	"github.com/google/uuid"

	"github.com/hkaur2525/feelio/internal/memory/kg"
)

// Summary windows offered by the chart-based dashboard.
const (
	SummaryShortDays   = 30
	SummaryDefaultDays = 90
)

// ValidSummaryDays reports whether days is accepted by the API: 0 (default), 30 or 90.
func ValidSummaryDays(days int) bool {
	return days == 0 || days == SummaryShortDays || days == SummaryDefaultDays
}

func normalizeSummaryDays(days int) int {
	if days == SummaryShortDays {
		return SummaryShortDays
	}
	return SummaryDefaultDays
}

// surgeRecentDays is the fixed "recent" window for surges in the summary: the
// last 7 days against the 30 days before, whatever window the dashboard shows.
const surgeRecentDays = 7

// Headline is the row of numbers at the top of the summary.
type Headline struct {
	Conversations      int `json:"conversations"`
	PriorConversations int `json:"prior_conversations"`
	Analyzed           int `json:"analyzed"`
	// TopGroup is the emotion group that came up in the most conversations
	// (empty when no feelings came up). TopGroupShare is its share of all
	// emotion-group sessions, 0..1.
	TopGroup         string  `json:"top_group"`
	TopGroupLabel    string  `json:"top_group_label"`
	TopGroupSessions int     `json:"top_group_sessions"`
	TopGroupShare    float64 `json:"top_group_share"`
	// NewThemes counts themes, situations and triggers first seen inside the window.
	NewThemes  int `json:"new_themes"`
	SurgeCount int `json:"surge_count"`
}

// EmotionCount is one emotion inside a group.
type EmotionCount struct {
	Key      string `json:"key"`
	Name     string `json:"name"`
	Sessions int    `json:"sessions"`
}

// GroupShare is one emotion group in a window.
type GroupShare struct {
	Group string `json:"group"`
	Label string `json:"label"`
	// Sessions is the number of conversations in which a feeling of the group came up.
	Sessions int `json:"sessions"`
	Mentions int `json:"mentions"`
	// Share is Sessions divided by the sum of all groups' sessions (0..1). A
	// conversation can touch several groups, so the sessions add up to more than
	// the number of conversations.
	Share    float64        `json:"share"`
	Emotions []EmotionCount `json:"emotions"`
}

// EmotionMix is the emotion groups for the window and for the window before it.
type EmotionMix struct {
	Current []GroupShare `json:"current"`
	Prior   []GroupShare `json:"prior"`
}

// EmotionWeek is the conversations per emotion group in one week.
type EmotionWeek struct {
	WeekStart time.Time      `json:"week_start"`
	Groups    map[string]int `json:"groups"`
}

// ThemeItem is a theme, situation or trigger with its window counts.
type ThemeItem struct {
	ID    uuid.UUID `json:"id"`
	Label string    `json:"label"`
	Key   string    `json:"key"`
	Name  string    `json:"name"`
	// Sessions is the number of conversations in the window.
	Sessions  int       `json:"sessions"`
	FirstSeen time.Time `json:"first_seen"`
	LastSeen  time.Time `json:"last_seen"`
	Weight    float64   `json:"weight"`
	// Status is "new" (first seen inside the window), "recurring" (earlier, and
	// in two or more conversations of the window) or "earlier".
	Status string `json:"status"`
}

// WindowLink is a link with the conversations it came up in during the window.
type WindowLink struct {
	Link
	WindowSessions int `json:"window_sessions"`
}

// PersonFeelings shows, for one person, in how many conversations each emotion
// group was felt about them.
type PersonFeelings struct {
	ID       uuid.UUID      `json:"id"`
	Name     string         `json:"name"`
	Groups   map[string]int `json:"groups"`
	Total    int            `json:"total"`
	LastSeen time.Time      `json:"last_seen"`
}

// Summary is the data behind the chart-based dashboard for one window.
type Summary struct {
	MemberID            uuid.UUID        `json:"member_id"`
	WindowDays          int              `json:"window_days"`
	From                time.Time        `json:"from"`
	To                  time.Time        `json:"to"`
	Headline            Headline         `json:"headline"`
	EmotionMix          EmotionMix       `json:"emotion_mix"`
	EmotionWeekly       []EmotionWeek    `json:"emotion_weekly"`
	ConversationsWeekly []kg.WeekCount   `json:"conversations_weekly"`
	Surges              []SurgeItem      `json:"surges"`
	Themes              []ThemeItem      `json:"themes"`
	Helps               []WindowLink     `json:"helps"`
	Triggers            []WindowLink     `json:"triggers"`
	PeopleFeelings      []PersonFeelings `json:"people_feelings"`
}

const (
	themeStatusNew       = "new"
	themeStatusRecurring = "recurring"
	themeStatusEarlier   = "earlier"
)

// Summary builds the chart-based dashboard data for the last `days` days (30 or
// 90; anything else means 90) and, for comparison, the same number of days before.
func (s *Service) Summary(ctx context.Context, memberID uuid.UUID, days int) (Summary, error) {
	days = normalizeSummaryDays(days)
	now := s.now().UTC()
	// Windows are half-open; the current one ends just after now so a call that
	// started this very second is included.
	cur := kg.Window{From: now.AddDate(0, 0, -days), To: now.Add(time.Second)}
	prior := kg.Window{From: now.AddDate(0, 0, -2*days), To: cur.From}

	out := Summary{
		MemberID: memberID, WindowDays: days, From: cur.From, To: now,
		EmotionWeekly: []EmotionWeek{}, ConversationsWeekly: []kg.WeekCount{}, Surges: []SurgeItem{},
		Themes: []ThemeItem{}, Helps: []WindowLink{}, Triggers: []WindowLink{}, PeopleFeelings: []PersonFeelings{},
	}

	calls, err := kg.CountCalls(ctx, s.pool, memberID, cur)
	if err != nil {
		return out, err
	}
	priorCalls, err := kg.CountCalls(ctx, s.pool, memberID, prior)
	if err != nil {
		return out, err
	}
	out.Headline.Conversations, out.Headline.Analyzed, out.Headline.PriorConversations = calls.Completed, calls.Analyzed, priorCalls.Completed

	if out.ConversationsWeekly, err = kg.CompletedCallsWeekly(ctx, s.pool, memberID, cur); err != nil {
		return out, err
	}

	// Feelings.
	curCounts, err := kg.EmotionGroupCounts(ctx, s.pool, memberID, cur)
	if err != nil {
		return out, err
	}
	priorCounts, err := kg.EmotionGroupCounts(ctx, s.pool, memberID, prior)
	if err != nil {
		return out, err
	}
	emotions, err := kg.WindowNodes(ctx, s.pool, memberID, []string{kg.LabelEmotion}, cur, 50)
	if err != nil {
		return out, err
	}
	out.EmotionMix = EmotionMix{Current: groupShares(curCounts, emotions), Prior: groupShares(priorCounts, nil)}
	out.Headline.TopGroup, out.Headline.TopGroupLabel, out.Headline.TopGroupSessions, out.Headline.TopGroupShare = topGroup(out.EmotionMix.Current)

	weekly, err := kg.EmotionGroupWeekly(ctx, s.pool, memberID, cur)
	if err != nil {
		return out, err
	}
	out.EmotionWeekly = weeklyGroups(weekly)

	// Themes.
	themes, err := kg.WindowNodes(ctx, s.pool, memberID, []string{kg.LabelTheme, kg.LabelSituation, kg.LabelTrigger}, cur, 200)
	if err != nil {
		return out, err
	}
	for _, n := range themes {
		it := themeOf(n, cur.From)
		if it.Status == themeStatusNew {
			out.Headline.NewThemes++
		}
		if len(out.Themes) < 12 {
			out.Themes = append(out.Themes, it)
		}
	}

	// Surges (fixed 7-day window; see surgeRecentDays).
	surges, err := kg.Surges(ctx, s.pool, memberID, kg.SurgeParams{Now: now, RecentDays: surgeRecentDays, Limit: 8})
	if err != nil {
		return out, err
	}
	for _, sg := range surges {
		out.Surges = append(out.Surges, SurgeItem{Link: linkOf(sg.EdgeStat), RecentSessions: sg.RecentSessions, WeeklyBaseline: sg.WeeklyBaseline, Factor: sg.Factor})
	}
	out.Headline.SurgeCount = len(out.Surges)

	// What helps and what triggers feelings.
	if out.Helps, err = s.windowLinks(ctx, memberID, kg.RelHelpsWith, cur); err != nil {
		return out, err
	}
	if out.Triggers, err = s.windowLinks(ctx, memberID, kg.RelTriggeredBy, cur); err != nil {
		return out, err
	}

	// How each person comes up.
	pg, err := kg.PersonEmotionGroups(ctx, s.pool, memberID, cur)
	if err != nil {
		return out, err
	}
	out.PeopleFeelings = peopleFeelings(pg, 8)
	return out, nil
}

func (s *Service) windowLinks(ctx context.Context, memberID uuid.UUID, relation string, w kg.Window) ([]WindowLink, error) {
	edges, err := kg.WindowEdges(ctx, s.pool, memberID, []string{relation}, w, 12)
	if err != nil {
		return nil, err
	}
	out := make([]WindowLink, 0, len(edges))
	for _, e := range edges {
		out = append(out, WindowLink{Link: linkOf(e.EdgeStat), WindowSessions: e.WindowSessions})
	}
	return out, nil
}

// groupShares returns every emotion group in display order (zeros included) with
// shares. emotions, if given, fills in the emotions inside each group.
func groupShares(counts []kg.GroupCount, emotions []kg.WindowNodeStat) []GroupShare {
	byGroup := map[string]kg.GroupCount{}
	total := 0
	for _, c := range counts {
		byGroup[c.Group] = c
		total += c.Sessions
	}
	inGroup := map[string][]EmotionCount{}
	for _, e := range emotions {
		if g, ok := kg.EmotionGroup(e.Key); ok {
			inGroup[g] = append(inGroup[g], EmotionCount{Key: e.Key, Name: displayName(e.Node), Sessions: e.WindowSessions})
		}
	}
	out := make([]GroupShare, 0, len(kg.EmotionGroups))
	for _, g := range kg.EmotionGroups {
		c := byGroup[g]
		gs := GroupShare{Group: g, Label: kg.EmotionGroupLabel(g), Sessions: c.Sessions, Mentions: c.Mentions, Emotions: []EmotionCount{}}
		if total > 0 {
			gs.Share = float64(c.Sessions) / float64(total)
		}
		if ems := inGroup[g]; ems != nil {
			sort.SliceStable(ems, func(i, j int) bool { return ems[i].Sessions > ems[j].Sessions })
			gs.Emotions = ems
		}
		out = append(out, gs)
	}
	return out
}

// topGroup picks the group with the most sessions; ties go to the earlier group
// in display order. It returns empty values when nothing came up.
func topGroup(gs []GroupShare) (group, label string, sessions int, share float64) {
	for _, g := range gs {
		if g.Sessions > sessions {
			group, label, sessions, share = g.Group, g.Label, g.Sessions, g.Share
		}
	}
	return group, label, sessions, share
}

// weeklyGroups pivots rows of (week, group, sessions) into one entry per week
// with all four groups present.
func weeklyGroups(rows []kg.GroupWeekCount) []EmotionWeek {
	idx := map[int64]int{}
	out := []EmotionWeek{}
	for _, r := range rows {
		k := r.WeekStart.Unix()
		i, ok := idx[k]
		if !ok {
			wk := EmotionWeek{WeekStart: r.WeekStart, Groups: map[string]int{}}
			for _, g := range kg.EmotionGroups {
				wk.Groups[g] = 0
			}
			out = append(out, wk)
			i = len(out) - 1
			idx[k] = i
		}
		out[i].Groups[r.Group] = r.Sessions
	}
	slices.SortFunc(out, func(a, b EmotionWeek) int { return a.WeekStart.Compare(b.WeekStart) })
	return out
}

func themeOf(n kg.WindowNodeStat, windowFrom time.Time) ThemeItem {
	status := themeStatusEarlier
	switch {
	case !n.FirstSeen.Before(windowFrom):
		status = themeStatusNew
	case n.WindowSessions >= 2:
		status = themeStatusRecurring
	}
	return ThemeItem{
		ID: n.ID, Label: n.Label, Key: n.Key, Name: displayName(n.Node), Sessions: n.WindowSessions,
		FirstSeen: n.FirstSeen, LastSeen: n.LastSeen, Weight: n.DecayedWeight, Status: status,
	}
}

// peopleFeelings groups per-(person, emotion group) rows into one entry per
// person, busiest first, keeping at most limit people.
func peopleFeelings(rows []kg.PersonGroupCount, limit int) []PersonFeelings {
	byID := map[uuid.UUID]*PersonFeelings{}
	order := []uuid.UUID{}
	for _, r := range rows {
		p, ok := byID[r.PersonID]
		if !ok {
			p = &PersonFeelings{ID: r.PersonID, Name: r.Name, Groups: map[string]int{}}
			for _, g := range kg.EmotionGroups {
				p.Groups[g] = 0
			}
			byID[r.PersonID] = p
			order = append(order, r.PersonID)
		}
		p.Groups[r.Group] = r.Sessions
		p.Total += r.Sessions
		if r.LastAt.After(p.LastSeen) {
			p.LastSeen = r.LastAt
		}
	}
	out := make([]PersonFeelings, 0, len(order))
	for _, id := range order {
		out = append(out, *byID[id])
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].Total > out[j].Total })
	if len(out) > limit {
		out = out[:limit]
	}
	return out
}
