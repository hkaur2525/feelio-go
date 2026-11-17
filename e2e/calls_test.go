//go:build e2e

package e2e

import (
	"strings"
	"testing"
	"time"
)

type callStart struct {
	CallID      string `json:"call_id"`
	Token       string `json:"token"`
	WebRTCURL   string `json:"webrtc_url"`
	Resumed     bool   `json:"resumed"`
	OpeningCue  string `json:"opening_cue"`
	MaxCallSecs int    `json:"max_call_seconds"`
}

func turns(pairs ...string) map[string]any {
	var out []map[string]any
	for i := 0; i+1 < len(pairs); i += 2 {
		out = append(out, map[string]any{"role": pairs[i], "text": pairs[i+1], "ts": time.Now().UTC().Format(time.RFC3339)})
	}
	return map[string]any{"turns": out}
}

func TestCallRequiresConsentAndOwnership(t *testing.T) {
	s := newStack(t)
	parent := s.signUp("Parent", "consent@example.com")
	stranger := s.signUp("Stranger", "stranger@example.com")
	child := s.addChild(parent.Token, "Mina")
	start := map[string]string{"member_id": child}

	t.Run("needs sign-in", func(t *testing.T) {
		if r := s.api("POST", "/calls/realtime", "", start); r.Status != 401 {
			t.Fatalf("status %d", r.Status)
		}
	})

	t.Run("blocked until the AI notice is accepted", func(t *testing.T) {
		r := s.api("POST", "/calls/realtime", parent.Token, start)
		if r.Status != 403 || r.errCode() != "consent_required" {
			t.Fatalf("got %d %s", r.Status, r.Body)
		}
		if n := len(s.Provider.requests()); n != 0 {
			t.Fatalf("provider was contacted %d times before consent", n)
		}
	})

	s.want(s.api("POST", "/me/consent", parent.Token, nil), 200)
	s.want(s.api("POST", "/me/consent", stranger.Token, nil), 200)

	t.Run("a member id must be valid", func(t *testing.T) {
		if r := s.api("POST", "/calls/realtime", parent.Token, map[string]string{"member_id": "not-a-uuid"}); r.Status != 422 {
			t.Fatalf("status %d %s", r.Status, r.Body)
		}
	})

	t.Run("another parent's child cannot be called", func(t *testing.T) {
		r := s.api("POST", "/calls/realtime", stranger.Token, start)
		if r.Status != 404 {
			t.Fatalf("got %d %s", r.Status, r.Body)
		}
		if n := len(s.Provider.requests()); n != 0 {
			t.Fatalf("provider was contacted for someone else's child")
		}
	})
}

func TestCallLifecycle(t *testing.T) {
	s := newStack(t)
	parent := s.signUp("Parent", "calls@example.com")
	other := s.signUp("Other", "othercalls@example.com")
	child := s.addChild(parent.Token, "Mina")
	s.want(s.api("PATCH", "/me", parent.Token, map[string]string{"country": "United States"}), 200)
	s.want(s.api("POST", "/me/consent", parent.Token, nil), 200)

	var call callStart
	t.Run("start mints an ephemeral token and builds the prompt on the server", func(t *testing.T) {
		r := s.want(s.api("POST", "/calls/realtime", parent.Token, map[string]string{"member_id": child}), 201)
		r.decode(t, &call)
		if call.CallID == "" || call.Token != fakeToken || call.WebRTCURL == "" || call.OpeningCue == "" {
			t.Fatalf("unexpected start response: %s", r.Body)
		}
		if got := r.Header.Get("Cache-Control"); !strings.Contains(got, "no-store") {
			t.Errorf("Cache-Control = %q, want no-store on a token response", got)
		}

		reqs := s.Provider.requests()
		if len(reqs) != 1 {
			t.Fatalf("provider requests = %d, want 1", len(reqs))
		}
		if reqs[0].Auth != "Bearer "+testAPIKey {
			t.Errorf("provider was not called with the server's API key")
		}
		prompt := reqs[0].Instructions

		// Safety-sensitive content that must reach the model.
		for _, want := range []string{"Mina", "not a person, doctor or therapist", "988"} {
			if !strings.Contains(prompt, want) {
				t.Errorf("system prompt is missing %q", want)
			}
		}
		// Secrets and the prompt itself must never reach the browser.
		body := string(r.Body)
		if strings.Contains(body, testAPIKey) {
			t.Error("start response leaks the provider API key")
		}
		if prompt != "" && strings.Contains(body, prompt[:min(60, len(prompt))]) {
			t.Error("start response leaks the system prompt")
		}
	})

	t.Run("calls are private to their owner", func(t *testing.T) {
		if r := s.api("GET", "/calls/"+call.CallID, other.Token, nil); r.Status != 404 {
			t.Errorf("other parent reads the call: %d", r.Status)
		}
		if r := s.api("PUT", "/calls/"+call.CallID+"/transcript", other.Token, turns("member", "hi")); r.Status != 404 {
			t.Errorf("other parent checkpoints the call: %d", r.Status)
		}
		if r := s.api("POST", "/calls/"+call.CallID+"/finish", other.Token, turns("member", "hi")); r.Status != 404 {
			t.Errorf("other parent finishes the call: %d", r.Status)
		}
	})

	t.Run("resuming an in-progress call keeps its id", func(t *testing.T) {
		var again callStart
		s.want(s.api("POST", "/calls/realtime", parent.Token, map[string]string{"member_id": child, "call_id": call.CallID}), 201).decode(t, &again)
		if again.CallID != call.CallID || !again.Resumed {
			t.Fatalf("resume: %+v", again)
		}
	})

	t.Run("transcript is sanitised", func(t *testing.T) {
		bad := s.api("PUT", "/calls/"+call.CallID+"/transcript", parent.Token, turns("robot", "hi"))
		if bad.Status != 422 {
			t.Errorf("bad role: %d %s", bad.Status, bad.Body)
		}
		s.want(s.api("PUT", "/calls/"+call.CallID+"/transcript", parent.Token, turns("companion", "Hi Mina!", "member", "Hello")), 204)
	})

	t.Run("finish saves the transcript, and the summary fails cleanly without a model", func(t *testing.T) {
		var res struct {
			Status        string `json:"status"`
			SummaryStatus string `json:"summary_status"`
		}
		s.want(s.api("POST", "/calls/"+call.CallID+"/finish", parent.Token,
			turns("companion", "Hi Mina! How was school?", "member", "It was fun, we painted.", "member", "   ")), 200).decode(t, &res)
		if res.Status != "completed" {
			t.Fatalf("status = %q", res.Status)
		}

		// The summary runs in the background; with no Gemini key it ends as failed.
		var detail struct {
			Status        string `json:"status"`
			SummaryStatus string `json:"summary_status"`
			MemberName    string `json:"member_name"`
			Transcript    []struct {
				Role string `json:"role"`
				Text string `json:"text"`
			} `json:"transcript"`
		}
		deadline := time.Now().Add(15 * time.Second)
		for {
			s.want(s.api("GET", "/calls/"+call.CallID, parent.Token, nil), 200).decode(t, &detail)
			if detail.SummaryStatus == "failed" || time.Now().After(deadline) {
				break
			}
			time.Sleep(200 * time.Millisecond)
		}
		if detail.Status != "completed" || detail.SummaryStatus != "failed" || detail.MemberName != "Mina" {
			t.Fatalf("detail: %+v", detail)
		}
		if len(detail.Transcript) != 2 || detail.Transcript[1].Text != "It was fun, we painted." {
			t.Fatalf("transcript (empty turns should be dropped): %+v", detail.Transcript)
		}
	})

	t.Run("finish is idempotent and a finished call cannot be reused", func(t *testing.T) {
		s.want(s.api("POST", "/calls/"+call.CallID+"/finish", parent.Token, turns("member", "again")), 200)
		if r := s.api("PUT", "/calls/"+call.CallID+"/transcript", parent.Token, turns("member", "late")); r.Status != 409 {
			t.Errorf("checkpoint after finish: %d", r.Status)
		}
		r := s.api("POST", "/calls/realtime", parent.Token, map[string]string{"member_id": child, "call_id": call.CallID})
		if r.Status != 409 || r.errCode() != "call_ended" {
			t.Errorf("resume after finish: %d %s", r.Status, r.Body)
		}
	})

	t.Run("a failed summary can be retried and fails visibly", func(t *testing.T) {
		r := s.api("POST", "/calls/"+call.CallID+"/summary", parent.Token, nil)
		if r.Status != 502 || r.errCode() != "summary_failed" {
			t.Fatalf("got %d %s", r.Status, r.Body)
		}
	})

	t.Run("the call shows up in the parent's list only", func(t *testing.T) {
		var list struct {
			Total int `json:"total"`
			Items []struct {
				ID string `json:"id"`
			} `json:"items"`
		}
		s.want(s.api("GET", "/calls/", parent.Token, nil), 200).decode(t, &list)
		if list.Total != 1 || len(list.Items) != 1 || list.Items[0].ID != call.CallID {
			t.Errorf("owner list: %+v", list)
		}
		s.want(s.api("GET", "/calls/", other.Token, nil), 200).decode(t, &list)
		if list.Total != 0 {
			t.Errorf("other parent sees %d calls", list.Total)
		}
	})

	t.Run("deleting the child removes their calls", func(t *testing.T) {
		s.want(s.api("DELETE", "/family-members/"+child, parent.Token, nil), 204)
		if r := s.api("GET", "/calls/"+call.CallID, parent.Token, nil); r.Status != 404 {
			t.Errorf("call survived its child: %d", r.Status)
		}
	})
}

func TestCallProviderOutage(t *testing.T) {
	s := newStack(t)
	parent := s.signUp("Parent", "outage@example.com")
	child := s.addChild(parent.Token, "Mina")
	s.want(s.api("POST", "/me/consent", parent.Token, nil), 200)

	s.Provider.setFail(true)
	r := s.api("POST", "/calls/realtime", parent.Token, map[string]string{"member_id": child})
	if r.Status != 502 || r.errCode() != "provider_unavailable" {
		t.Fatalf("got %d %s", r.Status, r.Body)
	}
	for _, leak := range []string{testAPIKey, "provider exploded", fakeToken} {
		if strings.Contains(string(r.Body), leak) {
			t.Errorf("error response leaks %q", leak)
		}
	}

	// Recovery: the same request works once the provider is back.
	s.Provider.setFail(false)
	s.want(s.api("POST", "/calls/realtime", parent.Token, map[string]string{"member_id": child}), 201)
}
