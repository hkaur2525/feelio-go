import { AUDIO_SAMPLE_RATE } from "@/lib/call/protocol";

/**
 * Plays a stream of PCM16 chunks gaplessly through a Web Audio node by
 * scheduling each chunk to start exactly when the previous one ends.
 * `interrupt()` stops everything queued, for when the speaker barges in.
 */
export class PcmPlayer {
  private nextTime = 0;
  private active = new Set<AudioBufferSourceNode>();

  constructor(
    private ctx: AudioContext,
    private destination: AudioNode,
    private sampleRate = AUDIO_SAMPLE_RATE,
  ) {}

  /** Seconds of audio still queued (for UI "speaking" state). */
  get queuedSeconds(): number {
    return Math.max(0, this.nextTime - this.ctx.currentTime);
  }

  play(pcm: Int16Array) {
    if (pcm.length === 0) return;
    const floats = new Float32Array(pcm.length);
    for (let i = 0; i < pcm.length; i++) floats[i] = pcm[i] / 32768;

    const buffer = this.ctx.createBuffer(1, floats.length, this.sampleRate);
    buffer.copyToChannel(floats, 0);
    const source = this.ctx.createBufferSource();
    source.buffer = buffer;
    source.connect(this.destination);

    // Start slightly ahead the first time so network jitter doesn't cause an immediate underrun.
    const now = this.ctx.currentTime;
    const startAt = this.nextTime > now ? this.nextTime : now + 0.05;
    source.start(startAt);
    this.nextTime = startAt + buffer.duration;

    this.active.add(source);
    source.onended = () => this.active.delete(source);
  }

  interrupt() {
    for (const s of this.active) {
      s.onended = null;
      try {
        s.stop();
      } catch {
        /* already stopped */
      }
      s.disconnect();
    }
    this.active.clear();
    this.nextTime = 0;
  }
}
