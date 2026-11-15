package kg

import (
	"slices"
	"testing"
)

func TestEveryEmotionHasExactlyOneGroup(t *testing.T) {
	count := map[string]int{}
	for _, g := range EmotionGroups {
		for _, k := range emotionGroupMembers[g] {
			count[k]++
			if !slices.Contains(Emotions, k) {
				t.Errorf("group %s lists %q, which is not in the emotion taxonomy", g, k)
			}
		}
		if EmotionGroupLabel(g) == "" {
			t.Errorf("group %s has no label", g)
		}
	}
	for _, e := range Emotions {
		if count[e] != 1 {
			t.Errorf("emotion %q is in %d groups, want exactly 1", e, count[e])
		}
		if _, ok := EmotionGroup(e); !ok {
			t.Errorf("EmotionGroup(%q) not found", e)
		}
	}
}

func TestEmotionGroupUnknownAndKeys(t *testing.T) {
	if _, ok := EmotionGroup("not_a_feeling"); ok {
		t.Error("unknown key should not have a group")
	}
	keys, groups := EmotionGroupKeys()
	if len(keys) != len(Emotions) || len(keys) != len(groups) {
		t.Fatalf("keys=%d groups=%d emotions=%d", len(keys), len(groups), len(Emotions))
	}
	for i, k := range keys {
		if g, _ := EmotionGroup(k); g != groups[i] {
			t.Errorf("%s: parallel group %q != %q", k, groups[i], g)
		}
	}
}
