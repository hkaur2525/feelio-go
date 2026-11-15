"use client";

import { forwardRef, useEffect, useImperativeHandle, useRef, useState } from "react";
import type { TalkingHead } from "@met4citizen/talkinghead";

import { PcmPlayer } from "@/lib/call/playback";
import { INSECURE_PAGE_MESSAGE } from "@/lib/call/mic";
import { attachRemoteStream } from "@/lib/call/stream-playback";

export interface AvatarHandle {
  /** Queue companion audio (PCM16 mono 24 kHz) for playback and lip-sync. */
  play(pcm: Int16Array): void;
  /** Play and lip-sync the companion's live WebRTC audio (OpenAI / Azure OpenAI calls). */
  playStream(stream: MediaStream): void;
  /** Stop playing a stream started with playStream. */
  stopStream(): void;
  /** Drop queued audio (the speaker interrupted). */
  interrupt(): void;
  /** Resume the audio engine. Call from a user gesture (required by iOS Safari / autoplay rules). */
  unlock(): Promise<void>;
}

export interface AvatarConfig {
  url: string;
  body: "F" | "M";
}

interface Props {
  avatar: AvatarConfig;
  onStatus?: (status: "loading" | "ready" | "error", detail?: string) => void;
}

// HeadAudio is vendored under /public/headaudio (see VENDORED.md there); it is loaded
// at runtime, not bundled, so it stays byte-identical to upstream.
const HEADAUDIO_MODULE = "/headaudio/headaudio.min.mjs";
const HEADAUDIO_WORKLET = "/headaudio/headworklet.min.mjs";
const HEADAUDIO_MODEL = "/headaudio/model-en-mixed.bin";

type HeadAudioNode = AudioNode & {
  loadModel(url: string): Promise<void>;
  update(dt: number): void;
  start(): void;
  stop(): void;
  onvalue: ((key: string, value: number) => void) | null;
  onstarted: (() => void) | null;
  onended: (() => void) | null;
};

/**
 * Full-bleed 3D avatar (TalkingHead) lip-synced from the companion's audio
 * (HeadAudio). Audio is played through TalkingHead's own AudioContext so that
 * lip-sync, volume and the avatar's animation loop share one clock.
 */
export const AvatarStage = forwardRef<AvatarHandle, Props>(function AvatarStage({ avatar, onStatus }, ref) {
  const container = useRef<HTMLDivElement>(null);
  const headRef = useRef<TalkingHead | null>(null);
  const playerRef = useRef<PcmPlayer | null>(null);
  const detachStreamRef = useRef<(() => void) | null>(null);
  const onStatusRef = useRef(onStatus);
  const [progress, setProgress] = useState<string>("");
  const [failed, setFailed] = useState<string | null>(null);

  useEffect(() => {
    onStatusRef.current = onStatus;
  }, [onStatus]);

  useImperativeHandle(
    ref,
    () => ({
      play: (pcm) => playerRef.current?.play(pcm),
      playStream: (stream) => {
        const head = headRef.current;
        if (!head) return;
        detachStreamRef.current?.();
        detachStreamRef.current = attachRemoteStream(head.audioCtx, head.audioSpeechGainNode, stream);
      },
      stopStream: () => {
        detachStreamRef.current?.();
        detachStreamRef.current = null;
      },
      interrupt: () => playerRef.current?.interrupt(),
      unlock: async () => {
        const head = headRef.current;
        if (!head) return;
        head.start();
        if (head.audioCtx.state !== "running") {
          try {
            // Never hang on a stuck resume() (seen on some mobile browsers).
            await Promise.race([head.audioCtx.resume(), new Promise((r) => setTimeout(r, 2000))]);
          } catch {
            /* the next user gesture will retry */
          }
        }
      },
    }),
    [],
  );

  useEffect(() => {
    const node = container.current;
    if (!node) return;

    let cancelled = false;
    let head: TalkingHead | null = null;
    let headaudio: HeadAudioNode | null = null;
    let onVisibility: (() => void) | null = null;

    const report = (s: "loading" | "ready" | "error", detail?: string) => onStatusRef.current?.(s, detail);

    (async () => {
      report("loading");
      try {
        const { TalkingHead } = await import("@met4citizen/talkinghead");
        if (cancelled) return;

        head = new TalkingHead(node, {
          ttsEndpoint: "N/A", // we bring our own audio; no built-in TTS
          lipsyncModules: [],
          cameraView: "upper",
          mixerGainSpeech: 3,
          cameraDistance: -0.9,
          cameraRotateEnable: false,
          lightAmbientIntensity: 0,
          lightDirectIntensity: 0,
          lightSpotIntensity: 0,
        });
        headRef.current = head;

        await head.showAvatar({ url: avatar.url, body: avatar.body, avatarMood: "neutral" }, (ev) => {
          if (cancelled) return;
          setProgress(ev.lengthComputable ? `${Math.min(100, Math.round((ev.loaded / ev.total) * 100))}%` : `${Math.round(ev.loaded / 1000)} KB`);
        });
        if (cancelled) return;

        // Lip-sync: audio-driven visemes from the avatar's speech output.
        await head.audioCtx.audioWorklet.addModule(HEADAUDIO_WORKLET);
        const mod = await import(/* webpackIgnore: true */ /* turbopackIgnore: true */ HEADAUDIO_MODULE);
        if (cancelled) return;
        const HeadAudio = mod.HeadAudio as new (ctx: AudioContext) => HeadAudioNode;
        headaudio = new HeadAudio(head.audioCtx);
        await headaudio.loadModel(HEADAUDIO_MODEL).catch((e: unknown) => console.warn("HeadAudio model failed to load", e));
        head.audioSpeechGainNode.connect(headaudio);

        const h = head;
        headaudio.onvalue = (key, value) => {
          if (h.mtAvatar[key]) Object.assign(h.mtAvatar[key], { newvalue: value, needsUpdate: true });
        };
        h.opt.update = headaudio.update.bind(headaudio);

        // Look at the camera and gesture when the companion starts speaking after a pause.
        let lastEnded = 0;
        headaudio.onended = () => {
          lastEnded = Date.now();
        };
        headaudio.onstarted = () => {
          if (Date.now() - lastEnded > 150) {
            h.lookAtCamera(500);
            h.speakWithHands();
          }
        };

        playerRef.current = new PcmPlayer(head.audioCtx, head.audioSpeechGainNode);

        // Save battery: pause rendering when the tab is hidden.
        const ha = headaudio;
        onVisibility = () => {
          if (document.visibilityState === "visible") {
            h.start();
            ha.start();
          } else {
            ha.stop();
            h.stop();
          }
        };
        document.addEventListener("visibilitychange", onVisibility);

        setProgress("");
        report("ready");
      } catch (err) {
        if (cancelled) return;
        console.error("Avatar failed to start", err);
        // On an insecure page (http://<LAN-IP>) the 3D model renders but the lip-sync
        // AudioWorklet is unavailable, so say what is actually wrong.
        const msg = window.isSecureContext === false
          ? INSECURE_PAGE_MESSAGE
          : "The avatar couldn't load. Your device may not support 3D graphics.";
        setFailed(msg);
        report("error", msg);
      }
    })();

    return () => {
      cancelled = true;
      if (onVisibility) document.removeEventListener("visibilitychange", onVisibility);
      playerRef.current?.interrupt();
      playerRef.current = null;
      detachStreamRef.current?.();
      detachStreamRef.current = null;
      headaudio?.stop();
      headaudio?.disconnect();
      try {
        head?.stop();
        head?.dispose();
      } catch {
        /* partially initialised */
      }
      headRef.current = null;
    };
  }, [avatar.url, avatar.body]);

  return (
    <div className="absolute inset-0 bg-gradient-to-b from-secondary to-background">
      <div ref={container} className="absolute inset-0" aria-hidden />
      {!failed && progress && (
        <p className="pointer-events-none absolute inset-x-0 top-1/2 text-center text-sm text-muted-foreground" aria-hidden>
          Loading companion {progress}
        </p>
      )}
      {failed && (
        <p role="alert" className="absolute inset-x-4 top-1/3 rounded-xl bg-background/90 p-4 text-center text-sm">
          {failed}
        </p>
      )}
    </div>
  );
});
