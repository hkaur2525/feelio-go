import { AUDIO_SAMPLE_RATE } from "@/lib/call/protocol";

export interface Mic {
  stop(): void;
}

/** Shown when the page isn't a secure context (e.g. http://<LAN-IP>), where browsers hide the mic and audio worklets. */
export const INSECURE_PAGE_MESSAGE =
  "Calls need a secure (https://) connection. Open Feelio over HTTPS, or on http://localhost when testing.";

export class MicError extends Error {
  constructor(
    public code: "mic_denied" | "mic_unavailable",
    message: string,
  ) {
    super(message);
    this.name = "MicError";
  }
}

/**
 * Asks for the microphone. Echo cancellation matters: the companion's voice plays
 * from the same device. Errors are translated to messages a parent can act on.
 */
export async function getMicStream(): Promise<MediaStream> {
  // Browsers only expose the microphone on HTTPS pages (and http://localhost).
  if (typeof window !== "undefined" && window.isSecureContext === false) {
    throw new MicError("mic_unavailable", INSECURE_PAGE_MESSAGE);
  }
  if (!navigator.mediaDevices?.getUserMedia) {
    throw new MicError("mic_unavailable", "This browser can't use the microphone. Try a recent Chrome, Edge, Firefox or Safari.");
  }
  try {
    return await navigator.mediaDevices.getUserMedia({
      audio: { echoCancellation: true, noiseSuppression: true, autoGainControl: true, channelCount: 1 },
    });
  } catch (err) {
    const name = (err as DOMException).name;
    if (name === "NotAllowedError" || name === "SecurityError") {
      throw new MicError("mic_denied", "Microphone access is blocked. Allow it in your browser settings and try again.");
    }
    throw new MicError("mic_unavailable", "We couldn't find a working microphone.");
  }
}

/**
 * Opens the microphone and streams PCM16 mono 24 kHz chunks to onChunk.
 * Capture runs in an AudioWorklet (see public/worklets/pcm-capture.js), so it
 * is not affected by main-thread load such as 3D rendering. Must be called from
 * a user gesture so the AudioContext may start (iOS Safari).
 */
export async function openMic(onChunk: (pcm: ArrayBuffer) => void): Promise<Mic> {
  const stream = await getMicStream();
  let ctx: AudioContext;
  try {
    ctx = new AudioContext({ sampleRate: AUDIO_SAMPLE_RATE });
  } catch {
    ctx = new AudioContext(); // the worklet resamples to 24 kHz
  }

  try {
    await ctx.audioWorklet.addModule("/worklets/pcm-capture.js");
    const source = ctx.createMediaStreamSource(stream);
    const node = new AudioWorkletNode(ctx, "pcm-capture", {
      numberOfInputs: 1,
      numberOfOutputs: 1,
      outputChannelCount: [1],
      processorOptions: { targetRate: AUDIO_SAMPLE_RATE, chunkSamples: 960 },
    });
    node.port.onmessage = (e: MessageEvent<ArrayBuffer>) => onChunk(e.data);
    source.connect(node);
    // Keep the node in the rendering graph without playing the mic back.
    const silent = ctx.createGain();
    silent.gain.value = 0;
    node.connect(silent);
    silent.connect(ctx.destination);
    if (ctx.state === "suspended") await ctx.resume();

    return {
      stop() {
        node.port.onmessage = null;
        node.disconnect();
        source.disconnect();
        stream.getTracks().forEach((t) => t.stop());
        void ctx.close();
      },
    };
  } catch (err) {
    stream.getTracks().forEach((t) => t.stop());
    void ctx.close();
    throw new MicError("mic_unavailable", `Audio setup failed: ${(err as Error).message}`);
  }
}
