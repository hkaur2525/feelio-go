// Re-engages a quiet child during a browser-run (WebRTC) call, matching the
// Gemini session's behaviour (internal/live/quiet.go).
//
// The realtime model only speaks when something happens: the child talks, or
// the app asks for a response. A system-prompt rule like "check in if they go
// quiet" can't help on its own, because silence produces no event and so the
// model never gets a turn. This watches the provider's events and, after a
// silence, asks the companion to re-engage with wording supplied by the server.
//
// Events used (all are forwarded by Azure's webrtcfilter=on):
//   output_audio_buffer.started / .stopped   the companion's audio actually playing
//   input_audio_buffer.speech_started        the child started talking
//   input_audio_buffer.speech_stopped        the child stopped talking

export interface QuietCueConfig {
  /** quiet[n] is sent for the n-th cue in one silence; the count caps cues per silence. */
  quiet: string[];
  /** Sent when the child spoke and the companion didn't reply. */
  unanswered: string;
  afterMs: number;
}

export class QuietCuer {
  private timer: ReturnType<typeof setTimeout> | undefined;
  private cues = 0; // cues of any kind since the child last spoke
  private quietN = 0; // quiet cues since the child last spoke (picks the wording)
  private unanswered = false; // the child spoke after the companion finished
  private companionSpeaking = false;
  private childSpeaking = false;
  private stopped = false;

  constructor(
    private config: QuietCueConfig,
    /** Sends one cue to the companion. */
    private send: (cue: string) => void,
    /** Muted means the child can't answer, so don't nag. */
    private isMuted: () => boolean,
  ) {}

  /** Starts watching once the call is live. The opening cue's reply arms the first timer. */
  start() {
    this.stopped = false;
    this.arm();
  }

  /** Feeds one parsed data-channel event. */
  handle(ev: unknown) {
    const type = (ev as { type?: unknown } | null)?.type;
    switch (type) {
      case "output_audio_buffer.started":
        this.companionSpeaking = true;
        this.unanswered = false;
        return this.disarm();
      case "output_audio_buffer.stopped":
      case "output_audio_buffer.cleared": // interrupted
        this.companionSpeaking = false;
        return this.arm();
      case "input_audio_buffer.speech_started":
        this.childSpeaking = true;
        this.cues = this.quietN = 0;
        return this.disarm();
      case "input_audio_buffer.speech_stopped":
        this.childSpeaking = false;
        if (!this.companionSpeaking) this.unanswered = true;
        return this.arm();
    }
  }

  /** Mute changed: unmuting starts a fresh wait, so nobody is cued the instant they unmute. */
  onMuteChanged() {
    this.arm();
  }

  stop() {
    this.stopped = true;
    this.disarm();
  }

  private arm() {
    this.disarm();
    if (this.stopped || this.companionSpeaking || this.childSpeaking) return;
    if (this.cues >= this.config.quiet.length) return; // already nudged enough in this silence
    this.timer = setTimeout(() => this.fire(), this.config.afterMs);
  }

  private disarm() {
    clearTimeout(this.timer);
    this.timer = undefined;
  }

  private fire() {
    this.timer = undefined;
    if (this.stopped || this.companionSpeaking || this.childSpeaking) return;
    if (this.isMuted()) return; // onMuteChanged re-arms
    let cue: string;
    if (this.unanswered && this.config.unanswered) {
      cue = this.config.unanswered;
      this.unanswered = false;
    } else {
      cue = this.config.quiet[Math.min(this.quietN, this.config.quiet.length - 1)];
      this.quietN++;
    }
    this.cues++;
    this.send(cue);
    // If the reply produces audio, output_audio_buffer.stopped re-arms. This
    // covers a reply that never plays (the model stayed silent).
    this.arm();
  }
}
