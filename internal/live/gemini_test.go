package live

import (
	"testing"

	"google.golang.org/genai"
)

func TestConvertKeepsEveryFieldOfOneMessage(t *testing.T) {
	msg := &genai.LiveServerMessage{
		ServerContent: &genai.LiveServerContent{
			ModelTurn: &genai.Content{Parts: []*genai.Part{
				{Thought: true, Text: "thinking..."},                                            // dropped
				{InlineData: &genai.Blob{MIMEType: "audio/pcm;rate=24000", Data: []byte{1, 2}}}, // kept
				{InlineData: &genai.Blob{MIMEType: "image/png", Data: []byte{9}}},               // dropped
				{InlineData: &genai.Blob{MIMEType: "audio/pcm", Data: []byte{3, 4}}},            // kept, concatenated
			}},
			InputTranscription:  &genai.Transcription{Text: "hi"},
			OutputTranscription: &genai.Transcription{Text: "hello"},
			Interrupted:         true,
			TurnComplete:        true,
		},
		SessionResumptionUpdate: &genai.LiveServerSessionResumptionUpdate{NewHandle: "h", Resumable: true},
		GoAway:                  &genai.LiveServerGoAway{},
	}
	ev, ok := convert(msg)
	if !ok {
		t.Fatal("expected an event")
	}
	if string(ev.Audio) != "\x01\x02\x03\x04" || ev.InputText != "hi" || ev.OutputText != "hello" ||
		!ev.Interrupted || !ev.TurnComplete || ev.ResumeHandle != "h" || !ev.GoAway {
		t.Fatalf("event = %+v", ev)
	}
}

func TestConvertSkipsUselessMessages(t *testing.T) {
	for name, msg := range map[string]*genai.LiveServerMessage{
		"setup complete":       {SetupComplete: &genai.LiveServerSetupComplete{}},
		"non-resumable handle": {SessionResumptionUpdate: &genai.LiveServerSessionResumptionUpdate{NewHandle: "", Resumable: false}},
		"empty transcription":  {ServerContent: &genai.LiveServerContent{InputTranscription: &genai.Transcription{}}},
		"empty":                {},
	} {
		if _, ok := convert(msg); ok {
			t.Errorf("%s: should be skipped", name)
		}
	}
}
