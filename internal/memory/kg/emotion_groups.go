package kg

// Emotion groups bucket the closed emotion taxonomy into four broad families
// for charts. They describe what kind of feeling came up, not whether a feeling
// is good or bad. Every key in Emotions belongs to exactly one group (a test
// keeps the two in sync).
const (
	GroupPositive   = "positive"
	GroupLow        = "low"
	GroupFrustrated = "frustrated"
	GroupWorried    = "worried"
)

// EmotionGroups lists the groups in display order.
var EmotionGroups = []string{GroupPositive, GroupLow, GroupFrustrated, GroupWorried}

// emotionGroupLabels are the plain-language names shown to parents.
var emotionGroupLabels = map[string]string{
	GroupPositive:   "Positive",
	GroupLow:        "Low or sad",
	GroupFrustrated: "Frustrated or angry",
	GroupWorried:    "Worried or anxious",
}

// emotionGroupMembers lists the taxonomy keys of each group, in display order.
var emotionGroupMembers = map[string][]string{
	GroupPositive:   {"happy", "excited", "proud", "calm", "hopeful", "grateful", "loved"},
	GroupLow:        {"sad", "lonely", "left_out", "hurt", "disappointed", "tired", "bored"},
	GroupFrustrated: {"angry", "frustrated", "jealous", "annoyed"},
	GroupWorried:    {"anxious", "worried", "scared", "nervous", "overwhelmed", "embarrassed", "guilty", "confused"},
}

var emotionToGroup = func() map[string]string {
	m := map[string]string{}
	for g, keys := range emotionGroupMembers {
		for _, k := range keys {
			m[k] = g
		}
	}
	return m
}()

// EmotionGroup returns the group of an emotion taxonomy key.
func EmotionGroup(key string) (group string, ok bool) {
	group, ok = emotionToGroup[key]
	return group, ok
}

// EmotionGroupLabel returns the display name of a group, or "" if unknown.
func EmotionGroupLabel(group string) string { return emotionGroupLabels[group] }

// EmotionGroupKeys returns parallel slices of every emotion key and its group,
// for use with SQL unnest($1::text[], $2::text[]).
func EmotionGroupKeys() (keys, groups []string) {
	for _, g := range EmotionGroups {
		for _, k := range emotionGroupMembers[g] {
			keys = append(keys, k)
			groups = append(groups, g)
		}
	}
	return keys, groups
}
