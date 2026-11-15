import type { TranscriptTurn } from "@/lib/call/protocol";

// Builds the call transcript from OpenAI Realtime data-channel ("oai-events")
// events. Works for OpenAI and Azure OpenAI, and accepts both the GA event names
// and the older preview names:
//
//   conversation.item.added | .created          an item (turn) exists; gives its order
//   conversation.item.input_audio_transcription.completed   what the speaker said
//   response.output_audio_transcript.delta | .done           what the companion said
//   response.audio_transcript.delta | .done                  (older name for the above)
//   input_audio_buffer.speech_started           the speaker barged in
//   response.done                               the companion finished a reply
//
// The speaker's transcription is produced after the fact, so it can arrive after
// the companion has already started replying. Turns are therefore placed by the
// server's item order, not by the order the transcripts arrive.

type Role = "member" | "companion";

interface Item {
  id: string;
  role: Role;
  text: string;
  ts: number;
  /** Text was received as streamed fragments (so the final text isn't shown twice). */
  streamed: boolean;
}

export interface CollectorEvents {
  /** A fragment (companion) or whole utterance (speaker) to show as a caption. */
  onCaption(role: Role, text: string): void;
  onInterrupted(): void;
  onTurnComplete(): void;
}

const MAX_TEXT = 4000; // the server also caps a turn

export class TranscriptCollector {
  private items: Item[] = [];
  private byId = new Map<string, Item>();
  private _version = 0;

  constructor(
    private events: CollectorEvents,
    private now: () => number = Date.now,
  ) {}

  /** Increases whenever the transcript text changes (to decide if a checkpoint is needed). */
  get version(): number {
    return this._version;
  }

  /** The conversation so far, in order, without empty turns. */
  turns(): TranscriptTurn[] {
    const out: TranscriptTurn[] = [];
    for (const it of this.items) {
      const text = it.text.trim().slice(0, MAX_TEXT);
      if (text) out.push({ role: it.role, text, ts: new Date(it.ts).toISOString() });
    }
    return out;
  }

  /** Feeds one parsed data-channel event. Unknown or malformed events are ignored. */
  handle(ev: unknown) {
    if (!ev || typeof ev !== "object") return;
    const e = ev as Record<string, unknown>;
    switch (e.type) {
      case "conversation.item.added":
      case "conversation.item.created":
        return this.onItem(e);
      case "conversation.item.input_audio_transcription.completed":
        return this.onUserTranscript(e);
      case "conversation.item.input_audio_transcription.failed":
        // The speaker's words won't be in the transcript. Usually a misconfigured
        // transcription model (on Azure: a deployment name that doesn't exist).
        // Azure's webrtcfilter=on drops this event, so it is only seen elsewhere.
        console.warn("Realtime: transcription of the speaker failed", (e.error as { message?: unknown } | undefined)?.message ?? "");
        return;
      case "response.output_audio_transcript.delta":
      case "response.audio_transcript.delta":
        return this.onCompanionDelta(e);
      case "response.output_audio_transcript.done":
      case "response.audio_transcript.done":
        return this.onCompanionDone(e);
      case "input_audio_buffer.speech_started":
        return this.events.onInterrupted();
      case "response.done":
        return this.events.onTurnComplete();
    }
  }

  // ---- internals ------------------------------------------------------------

  private onItem(e: Record<string, unknown>) {
    const item = e.item as { id?: unknown; type?: unknown; role?: unknown } | undefined;
    if (!item || typeof item.id !== "string" || item.type !== "message") return;
    const role = toRole(item.role);
    if (!role) return; // system messages, tool calls
    this.ensure(item.id, role, typeof e.previous_item_id === "string" ? e.previous_item_id : null);
  }

  private onUserTranscript(e: Record<string, unknown>) {
    if (typeof e.item_id !== "string" || typeof e.transcript !== "string") return;
    const it = this.ensure(e.item_id, "member", null);
    it.text = e.transcript;
    this._version++;
    if (e.transcript.trim()) this.events.onCaption("member", e.transcript.trim());
  }

  private onCompanionDelta(e: Record<string, unknown>) {
    if (typeof e.item_id !== "string" || typeof e.delta !== "string" || !e.delta) return;
    const it = this.ensure(e.item_id, "companion", null);
    it.text += e.delta;
    it.streamed = true;
    this._version++;
    this.events.onCaption("companion", e.delta);
  }

  private onCompanionDone(e: Record<string, unknown>) {
    if (typeof e.item_id !== "string") return;
    const it = this.ensure(e.item_id, "companion", null);
    if (typeof e.transcript === "string" && e.transcript) {
      // The final text is authoritative; show it only if no fragments were shown.
      if (!it.streamed) this.events.onCaption("companion", e.transcript);
      if (it.text !== e.transcript) {
        it.text = e.transcript;
        this._version++;
      }
    }
  }

  /** Finds an item or creates it right after `previousId` (or at the end when unknown). */
  private ensure(id: string, role: Role, previousId: string | null): Item {
    const found = this.byId.get(id);
    if (found) return found;
    const it: Item = { id, role, text: "", ts: this.now(), streamed: false };
    this.byId.set(id, it);
    const prev = previousId ? this.items.findIndex((x) => x.id === previousId) : -1;
    if (prev >= 0) this.items.splice(prev + 1, 0, it);
    else this.items.push(it);
    return it;
  }
}

function toRole(role: unknown): Role | null {
  if (role === "user") return "member";
  if (role === "assistant") return "companion";
  return null;
}
