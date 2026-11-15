// Package kg is Feelio's per-child temporal knowledge graph: nodes, edges and an
// append-only mention log in PostgreSQL (pgvector for entity resolution). It is
// the multi-tenant, session-counting adaptation of the chronograph design.
//
// Every operation is scoped by family_member_id. Counts are per session: a child
// saying "Sam" twenty times in one call is one session of Sam, with the in-call
// count kept separately.
package kg

import (
	"slices"
	"strings"
	"unicode"
)

// Node labels. Keep in sync with the CHECK constraint in migration 0005.
const (
	LabelSelf     = "SELF"
	LabelPerson   = "PERSON"
	LabelPlace    = "PLACE"
	LabelActivity = "ACTIVITY"
	LabelEmotion  = "EMOTION"
	// LabelSituation is something that happened or keeps happening ("being picked last").
	LabelSituation = "SITUATION"
	// LabelTrigger is a specific thing that sets a feeling off ("loud noises").
	LabelTrigger = "TRIGGER"
	LabelCoping  = "COPING_STRATEGY"
	LabelNeed    = "NEED"
	// LabelTheme is a recurring subject ("school pressure", "friendship").
	LabelTheme = "THEME"
)

// Labels lists every node label.
var Labels = []string{
	LabelSelf, LabelPerson, LabelPlace, LabelActivity, LabelEmotion,
	LabelSituation, LabelTrigger, LabelCoping, LabelNeed, LabelTheme,
}

// Edge relations. Keep in sync with the CHECK constraint in migration 0005.
const (
	RelFeelsAbout   = "FEELS_ABOUT"
	RelExperiences  = "EXPERIENCES"
	RelTriggeredBy  = "TRIGGERED_BY"
	RelConflictWith = "CONFLICT_WITH"
	RelEnjoys       = "ENJOYS"
	RelDislikes     = "DISLIKES"
	RelCopesWith    = "COPES_WITH"
	RelWorriesAbout = "WORRIES_ABOUT"
	RelSupportedBy  = "SUPPORTED_BY"
	RelHasNeed      = "HAS_NEED"
	RelInvolves     = "INVOLVES"
	RelHappenedAt   = "HAPPENED_AT"
	RelHelpsWith    = "HELPS_WITH"
)

// relationRule lists the labels a relation may connect.
type relationRule struct {
	Sources []string
	Targets []string
}

var relationRules = map[string]relationRule{
	RelExperiences:  {[]string{LabelSelf}, []string{LabelEmotion}},
	RelFeelsAbout:   {[]string{LabelEmotion}, []string{LabelPerson, LabelPlace, LabelActivity, LabelSituation, LabelTheme}},
	RelTriggeredBy:  {[]string{LabelEmotion}, []string{LabelTrigger, LabelSituation, LabelPerson, LabelPlace, LabelActivity}},
	RelConflictWith: {[]string{LabelSelf}, []string{LabelPerson}},
	RelEnjoys:       {[]string{LabelSelf}, []string{LabelActivity, LabelPerson, LabelPlace, LabelTheme}},
	RelDislikes:     {[]string{LabelSelf}, []string{LabelActivity, LabelPerson, LabelPlace, LabelTheme, LabelSituation}},
	RelCopesWith:    {[]string{LabelSelf}, []string{LabelCoping}},
	RelHelpsWith:    {[]string{LabelCoping}, []string{LabelEmotion, LabelSituation}},
	RelWorriesAbout: {[]string{LabelSelf}, []string{LabelTheme, LabelSituation, LabelPerson, LabelActivity}},
	RelSupportedBy:  {[]string{LabelSelf}, []string{LabelPerson}},
	RelHasNeed:      {[]string{LabelSelf}, []string{LabelNeed}},
	RelInvolves:     {[]string{LabelSituation}, []string{LabelPerson, LabelPlace, LabelActivity}},
	RelHappenedAt:   {[]string{LabelSituation}, []string{LabelPlace}},
}

// Relations lists every edge relation in a stable order.
var Relations = func() []string {
	out := make([]string, 0, len(relationRules))
	for r := range relationRules {
		out = append(out, r)
	}
	slices.Sort(out)
	return out
}()

// ValidLabel reports whether s is a known node label.
func ValidLabel(s string) bool { return slices.Contains(Labels, s) }

// ValidRelation reports whether s is a known edge relation.
func ValidRelation(s string) bool { _, ok := relationRules[s]; return ok }

// RelationAllows reports whether relation may connect a source label to a target label.
func RelationAllows(relation, sourceLabel, targetLabel string) bool {
	r, ok := relationRules[relation]
	return ok && slices.Contains(r.Sources, sourceLabel) && slices.Contains(r.Targets, targetLabel)
}

// RelationRule returns the allowed source and target labels for a relation.
func RelationRule(relation string) (sources, targets []string) {
	r := relationRules[relation]
	return r.Sources, r.Targets
}

// Inference levels. Only Stated and Observed facts ever reach the agent's memory.
const (
	InferStated   = "stated"
	InferObserved = "observed"
	InferInferred = "inferred"
)

// ValidInference reports whether s is a known inference level.
func ValidInference(s string) bool {
	return s == InferStated || s == InferObserved || s == InferInferred
}

// AgentSafe reports whether a fact with this inference level may be given to the
// agent. Interpretations stay in the parent-facing analytics.
func AgentSafe(level string) bool { return level == InferStated || level == InferObserved }

// inferenceRank orders levels from strongest to weakest evidence.
func inferenceRank(level string) int {
	switch level {
	case InferStated:
		return 0
	case InferObserved:
		return 1
	default:
		return 2
	}
}

// StrongerInference returns the level with the stronger evidence.
func StrongerInference(a, b string) string {
	if inferenceRank(a) <= inferenceRank(b) {
		return a
	}
	return b
}

// Closed taxonomies. Nodes with these labels are identified by taxonomy key and
// are never matched by embedding, which keeps analytics counts clean.
var (
	// Emotions is the fixed feeling vocabulary.
	Emotions = []string{
		"happy", "excited", "proud", "calm", "hopeful", "grateful", "loved",
		"sad", "lonely", "left_out", "hurt", "disappointed", "tired", "bored",
		"angry", "frustrated", "jealous", "annoyed",
		"anxious", "worried", "scared", "nervous", "overwhelmed", "embarrassed", "guilty", "confused",
	}
	// CopingStrategies is the fixed set of ways of handling a feeling.
	CopingStrategies = []string{
		"deep_breathing", "talking_to_adult", "talking_to_friend", "taking_a_break", "quiet_time",
		"physical_activity", "drawing_or_art", "music", "playing", "writing_or_journaling",
		"comfort_object_or_hug", "distraction", "positive_self_talk", "asking_for_help", "counting",
	}
	// Needs is the fixed set of social and emotional needs.
	Needs = []string{
		"belonging", "friendship", "attention", "reassurance", "routine", "independence",
		"fairness", "safety", "quiet_space", "being_understood", "achievement", "fun_and_play",
	}
)

// synonyms maps common alternative words onto taxonomy keys.
var synonyms = map[string]map[string]string{
	LabelEmotion: {
		"mad": "angry", "furious": "angry", "upset": "sad", "unhappy": "sad", "down": "sad", "glad": "happy",
		"joyful": "happy", "cheerful": "happy", "stressed": "anxious", "stress": "anxious", "afraid": "scared",
		"frightened": "scared", "terrified": "scared", "lonesome": "lonely", "excluded": "left_out",
		"leftout": "left_out", "ignored": "left_out", "sadness": "sad", "anger": "angry", "fear": "scared",
		"anxiety": "anxious", "worry": "worried", "shy": "nervous", "ashamed": "embarrassed", "shame": "embarrassed",
		"irritated": "annoyed", "exhausted": "tired", "sleepy": "tired", "envious": "jealous", "thankful": "grateful",
		"happiness": "happy", "joy": "happy", "pride": "proud",
	},
	LabelCoping: {
		"breathing": "deep_breathing", "slow_breathing": "deep_breathing", "deep_breaths": "deep_breathing",
		"deep_breath": "deep_breathing", "taking_deep_breaths": "deep_breathing",
		"talking_to_a_parent": "talking_to_adult", "talking_to_mom": "talking_to_adult", "talking_to_dad": "talking_to_adult",
		"talking_to_a_teacher": "talking_to_adult", "telling_an_adult": "talking_to_adult",
		"break": "taking_a_break", "time_out": "taking_a_break", "walk": "physical_activity", "exercise": "physical_activity",
		"sports": "physical_activity", "drawing": "drawing_or_art", "art": "drawing_or_art", "listening_to_music": "music",
		"play": "playing", "journaling": "writing_or_journaling", "writing": "writing_or_journaling",
		"hug": "comfort_object_or_hug", "cuddling": "comfort_object_or_hug", "stuffed_animal": "comfort_object_or_hug",
		"self_talk": "positive_self_talk", "asking_for_a_hand": "asking_for_help",
	},
	LabelNeed: {
		"belong": "belonging", "friends": "friendship", "being_heard": "being_understood", "understanding": "being_understood",
		"comfort": "reassurance", "independence_and_choice": "independence", "autonomy": "independence",
		"play": "fun_and_play", "fun": "fun_and_play", "quiet": "quiet_space", "success": "achievement",
	},
}

// TaxonomyFor returns the closed taxonomy for a label, or nil for open labels.
func TaxonomyFor(label string) []string {
	switch label {
	case LabelEmotion:
		return Emotions
	case LabelCoping:
		return CopingStrategies
	case LabelNeed:
		return Needs
	}
	return nil
}

// IsClosed reports whether nodes of this label are resolved by taxonomy key only.
func IsClosed(label string) bool { return label == LabelSelf || TaxonomyFor(label) != nil }

// UsesAliasOnly reports whether a label must never be matched by embedding. This
// is PERSON: names like "Sam" and "Sara" embed very close together, so a vector
// match would merge two different children.
func UsesAliasOnly(label string) bool { return label == LabelPerson }

// Slug lowercases s and collapses runs of non-letters/digits into one underscore.
func Slug(s string) string {
	var b strings.Builder
	pendingSep := false
	for _, r := range strings.ToLower(strings.TrimSpace(s)) {
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			if pendingSep && b.Len() > 0 {
				b.WriteByte('_')
			}
			pendingSep = false
			b.WriteRune(r)
		} else {
			pendingSep = true
		}
	}
	return b.String()
}

// TaxonomyKey maps a free-text name onto the closed taxonomy for label. It
// returns false when the name matches nothing, in which case the caller should
// drop the entity.
func TaxonomyKey(label, name string) (string, bool) {
	tax := TaxonomyFor(label)
	if tax == nil {
		return "", false
	}
	key := Slug(name)
	if slices.Contains(tax, key) {
		return key, true
	}
	if k, ok := synonyms[label][key]; ok {
		return k, true
	}
	// "feeling sad", "really angry", "feeling left out": accept a taxonomy key or
	// synonym that appears as whole words inside a short phrase, as long as the
	// phrase points to exactly one taxonomy key ("calm down" matches two and is refused).
	padded := "_" + key + "_"
	hits := map[string]bool{}
	for _, k := range tax {
		if strings.Contains(padded, "_"+k+"_") {
			hits[k] = true
		}
	}
	for syn, k := range synonyms[label] {
		if strings.Contains(padded, "_"+syn+"_") {
			hits[k] = true
		}
	}
	if len(hits) != 1 {
		return "", false
	}
	for k := range hits {
		return k, true
	}
	return "", false
}

// DisplayName turns a taxonomy key such as "left_out" into "left out".
func DisplayName(key string) string { return strings.ReplaceAll(key, "_", " ") }

// SelfKey is the canonical key of a child's own node.
const SelfKey = "self"
