"use client";

import { useCallback, useEffect, useMemo, useRef, useState } from "react";
import Link from "next/link";
import { useRouter } from "next/navigation";
import { Loader2, Mic, MicOff, PhoneOff, ShieldCheck, X } from "lucide-react";
import { toast } from "sonner";

import { AvatarStage, type AvatarConfig, type AvatarHandle } from "@/components/call/avatar-stage";
import { addCaption, closeTurn, type CaptionLine } from "@/components/call/captions";
import { ConfirmDialog } from "@/components/confirm-dialog";
import { Button } from "@/components/ui/button";
import { API_BASE, api, ApiError } from "@/lib/api";
import { useAuth } from "@/lib/auth";
import { CallClient, type CallDeps, type CallEvents, type CallState, type SocketLike } from "@/lib/call/call-client";
import { getMicStream, MicError, openMic } from "@/lib/call/mic";
import { callSocketUrl, type FinishResponse, type RealtimeStartResponse, type StartCallResponse } from "@/lib/call/protocol";
import { RealtimeCallClient, type PeerLike, type RealtimeDeps } from "@/lib/call/realtime-client";
import type { FamilyMember } from "@/lib/family";
import type { LiveProvider } from "@/lib/insights";
import type { User } from "@/lib/types";
import { cn } from "@/lib/utils";

// Subtitles/captions are intentionally suppressed for now. The caption data is
// still received and collected (onCaption/lines); flip this to true to display.
const SHOW_CAPTIONS = false;

const AVATARS: AvatarConfig[] = [
  { url: "/avatars/agent.glb", body: "F" },
  // { url: "/avatars/david.glb", body: "M" },
];

/** A stable avatar per person, so each family member always meets the same face. */
export function avatarFor(memberId: string): AvatarConfig {
  let h = 0;
  for (const c of memberId) h = (h * 31 + c.charCodeAt(0)) >>> 0;
  return AVATARS[h % AVATARS.length];
}

function realDeps(memberId: string): CallDeps {
  return {
    startCall: (_member, callId) =>
      api<StartCallResponse>("/calls/", {
        method: "POST",
        body: { member_id: memberId, ...(callId ? { call_id: callId } : {}) },
      }),
    openMic,
    // The DOM WebSocket satisfies SocketLike structurally; handler event types are narrower.
    createSocket: (wsPath, ticket) =>
      new WebSocket(callSocketUrl(API_BASE, wsPath, ticket, window.location.origin)) as unknown as SocketLike,
  };
}

/** Calls over WebRTC straight to OpenAI / Azure OpenAI. The server mints the token and the WebRTC URL. */
function realtimeDeps(memberId: string): RealtimeDeps {
  return {
    startCall: (_member, callId) =>
      api<RealtimeStartResponse>("/calls/realtime", {
        method: "POST",
        body: { member_id: memberId, ...(callId ? { call_id: callId } : {}) },
      }),
    openMic: getMicStream,
    createPeerConnection: () => new RTCPeerConnection() as unknown as PeerLike,
    exchangeSdp: async (url, token, offerSdp) => {
      const res = await fetch(url, {
        method: "POST",
        body: offerSdp,
        headers: { Authorization: `Bearer ${token}`, "Content-Type": "application/sdp" },
      });
      if (!res.ok) throw new Error(`The voice service refused the connection (${res.status}).`);
      return res.text();
    },
    checkpoint: async (callId, turns, opts) => {
      await api(`/calls/${encodeURIComponent(callId)}/transcript`, { method: "PUT", body: { turns }, keepalive: opts?.keepalive });
    },
    finish: (callId, turns, opts) =>
      api<FinishResponse>(`/calls/${encodeURIComponent(callId)}/finish`, { method: "POST", body: { turns }, keepalive: opts?.keepalive }),
    onPageHide: (cb) => {
      window.addEventListener("pagehide", cb);
      return () => window.removeEventListener("pagehide", cb);
    },
  };
}

/** What the screen needs from either call engine. */
interface CallController {
  start(): Promise<void>;
  end(): void;
  dispose(): void;
  setMuted(muted: boolean): void;
}

const STATUS_LABEL: Partial<Record<CallState, string>> = {
  starting: "Starting…",
  connecting: "Connecting…",
  reconnecting: "Reconnecting…",
  ending: "Wrapping up…",
};

function ConsentPanel({ onAccepted }: { onAccepted: (u: User) => void }) {
  const [agreed, setAgreed] = useState(false);
  const [saving, setSaving] = useState(false);

  const accept = async () => {
    setSaving(true);
    try {
      onAccepted(await api<User>("/me/consent", { method: "POST" }));
    } catch (err) {
      toast.error(err instanceof ApiError ? err.message : "Couldn't save. Please try again.");
      setSaving(false);
    }
  };

  return (
    <div className="space-y-4 text-left">
      <h2 className="flex items-center gap-2 text-lg font-semibold">
        <ShieldCheck className="size-5 text-primary" aria-hidden /> Before the first call
      </h2>
      <ul className="list-disc space-y-1.5 pl-5 text-sm text-muted-foreground">
        <li>The Feelio companion is an AI. It is not a person, doctor or licensed therapist, and it can&apos;t give medical advice or help in an emergency.</li>
        <li>We save a written transcript and a summary of each call to your account. We never save audio.</li>
        <li>Summaries are for you, the parent or guardian. The companion won&apos;t promise to keep safety concerns secret.</li>
        <li>If someone is in danger, contact local emergency services (in the US, call or text 988 for crisis support).</li>
      </ul>
      <label className="flex min-h-11 cursor-pointer items-start gap-3 rounded-lg border p-3 text-sm">
        <input type="checkbox" className="mt-0.5 size-5 shrink-0 accent-[var(--primary)]" checked={agreed} onChange={(e) => setAgreed(e.target.checked)} />
        <span>I&apos;m the parent, guardian or adult responsible for this account, and I agree to the above.</span>
      </label>
      <Button className="w-full" size="lg" disabled={!agreed || saving} onClick={accept}>
        {saving && <Loader2 className="animate-spin" aria-hidden />}
        Continue
      </Button>
    </div>
  );
}

export function CallScreen({ member, provider = "gemini" }: { member: FamilyMember; provider?: LiveProvider }) {
  const router = useRouter();
  const { user, setUser } = useAuth();
  const avatarRef = useRef<AvatarHandle>(null);
  const clientRef = useRef<CallController | null>(null);
  const avatar = useMemo(() => avatarFor(member.id), [member.id]);

  const [avatarStatus, setAvatarStatus] = useState<"loading" | "ready" | "error">("loading");
  const [callState, setCallState] = useState<CallState>("idle");
  const [detail, setDetail] = useState<string | undefined>();
  const [lines, setLines] = useState<CaptionLine[]>([]);
  const [muted, setMuted] = useState(false);
  const [confirmEnd, setConfirmEnd] = useState(false);
  const [starting, setStarting] = useState(false);
  // Whether this attempt ever went live (decides if an error screen offers a fresh start).
  const [wasLive, setWasLive] = useState(false);

  const live = callState === "live" || callState === "reconnecting" || callState === "connecting" || callState === "starting";
  const consented = Boolean(user?.call_consent_at);

  // Tear down on navigation away; the server finalises the call.
  useEffect(() => {
    return () => {
      clientRef.current?.dispose();
      clientRef.current = null;
    };
  }, []);

  // Keep the screen awake during a call (best effort; not available everywhere).
  useEffect(() => {
    if (callState !== "live") return;
    let lock: WakeLockSentinel | null = null;
    let cancelled = false;
    navigator.wakeLock
      ?.request("screen")
      .then((l) => {
        if (cancelled) void l.release();
        else lock = l;
      })
      .catch(() => {});
    return () => {
      cancelled = true;
      void lock?.release();
    };
  }, [callState]);

  const startCall = useCallback(async () => {
    setStarting(true);
    setWasLive(false);
    setLines([]);
    setMuted(false);
    // Must happen inside this click handler so the browser lets audio play.
    await avatarRef.current?.unlock();

    const events: Omit<CallEvents, "onAudio"> = {
      onState: (s, d) => {
        setCallState(s);
        setDetail(d);
        if (s === "live") setWasLive(true);
        if (s === "ended" || s === "error") avatarRef.current?.stopStream();
      },
      onCaption: (role, text) => setLines((l) => addCaption(l, role, text)),
      onInterrupted: () => {
        avatarRef.current?.interrupt();
        setLines((l) => closeTurn(l));
      },
      onTurnComplete: () => setLines((l) => closeTurn(l)),
      // The summary is for the parent and is shown in the Calls tab, not on this screen.
      onSummary: () => {},
      onEnded: () => {
        avatarRef.current?.interrupt();
        avatarRef.current?.stopStream();
      },
    };
    const client: CallController =
      provider === "gemini"
        ? new CallClient(member.id, realDeps(member.id), { ...events, onAudio: (pcm) => avatarRef.current?.play(pcm) })
        : new RealtimeCallClient(member.id, realtimeDeps(member.id), {
            ...events,
            onRemoteStream: (stream) => avatarRef.current?.playStream(stream),
          });
    clientRef.current?.dispose();
    clientRef.current = client;
    try {
      await client.start();
    } catch (err) {
      if (!(err instanceof MicError)) toast.error("We couldn't start the call. Please try again.");
    } finally {
      setStarting(false);
    }
  }, [member.id, provider]);

  const toggleMute = () => {
    const next = !muted;
    setMuted(next);
    clientRef.current?.setMuted(next);
  };

  const reset = () => {
    avatarRef.current?.stopStream();
    clientRef.current?.dispose();
    clientRef.current = null;
    setCallState("idle");
    setDetail(undefined);
    setLines([]);
    setWasLive(false);
  };

  const showIntro = callState === "idle" || (callState === "error" && !wasLive);

  return (
    <div className="fixed inset-0 overflow-hidden bg-background">
      <AvatarStage ref={avatarRef} avatar={avatar} onStatus={(s) => setAvatarStatus(s)} />

      {/* Top bar */}
      <div className="absolute inset-x-0 top-0 z-10 flex items-center justify-between p-3 pt-[max(0.75rem,env(safe-area-inset-top))]">
        {live ? (
          <Button variant="secondary" size="icon" aria-label="End call" onClick={() => setConfirmEnd(true)}>
            <X aria-hidden />
          </Button>
        ) : (
          <Button asChild variant="secondary" size="icon" aria-label="Back to dashboard">
            <Link href="/dashboard/family/">
              <X aria-hidden />
            </Link>
          </Button>
        )}
        <p
          role="status"
          aria-live="polite"
          className={cn(
            "rounded-full bg-background/80 px-3 py-1.5 text-sm font-medium backdrop-blur",
            !(STATUS_LABEL[callState] || callState === "live") && "invisible",
          )}
        >
          {callState === "live" ? (
            <span className="flex items-center gap-2">
              <span className="size-2 animate-pulse rounded-full bg-green-500" aria-hidden /> Live with {member.name}
            </span>
          ) : (
            STATUS_LABEL[callState]
          )}
        </p>
      </div>

      {/* Bottom sheet: intro / captions / controls / end */}
      <div className="absolute inset-x-0 bottom-0 z-10 bg-gradient-to-t from-background via-background/90 to-transparent px-4 pb-[max(1rem,env(safe-area-inset-bottom))] pt-16">
        <div className="mx-auto w-full max-w-md space-y-4">
          {showIntro && (
            <div className="rounded-2xl border bg-card p-5 text-center shadow-lg">
              {callState === "error" && (
                <p role="alert" className="mb-4 rounded-lg bg-destructive/10 p-3 text-sm text-destructive">
                  {detail ?? "Something went wrong."}
                </p>
              )}
              {!consented ? (
                <ConsentPanel onAccepted={setUser} />
              ) : (
                <>
                  <h1 className="text-xl font-semibold">Talk with Feelio</h1>
                  <p className="mt-1 text-sm text-muted-foreground">
                    {member.name}, tap the button and say hello. You&apos;ll be asked to allow the microphone.
                  </p>
                  <Button className="mt-4 w-full" size="lg" disabled={avatarStatus === "loading" || starting} onClick={startCall}>
                    {avatarStatus === "loading" || starting ? <Loader2 className="animate-spin" aria-hidden /> : <Mic aria-hidden />}
                    {avatarStatus === "loading" ? "Getting ready…" : "Start call"}
                  </Button>
                  {avatarStatus === "error" && (
                    <p className="mt-3 text-xs text-muted-foreground">The picture didn&apos;t load, but you can still talk. Voice works without it.</p>
                  )}
                </>
              )}
            </div>
          )}

          {(live || callState === "ending") && (
            <>
              {/* Captions are collected (see onCaption/lines) but not shown for now.
                  To re-enable, render `lines` here as before. */}
              {SHOW_CAPTIONS && (
                <div aria-live="polite" className="min-h-20 space-y-1.5 text-center">
                  {lines.map((l) => (
                    <p
                      key={l.id}
                      className={cn(
                        "text-balance leading-snug",
                        l.role === "companion" ? "text-lg font-medium" : "text-sm text-muted-foreground",
                      )}
                    >
                      {l.text}
                    </p>
                  ))}
                </div>
              )}
              {callState === "reconnecting" && (
                <p role="status" className="rounded-lg bg-accent px-3 py-2 text-center text-sm text-accent-foreground">
                  Connection hiccup. Reconnecting, hang on…
                </p>
              )}
              <div className="flex items-center justify-center gap-4 pt-1">
                <Button
                  variant={muted ? "destructive" : "secondary"}
                  size="icon"
                  className="size-14"
                  onClick={toggleMute}
                  disabled={callState === "ending"}
                  aria-pressed={muted}
                  aria-label={muted ? "Unmute microphone" : "Mute microphone"}
                >
                  {muted ? <MicOff aria-hidden /> : <Mic aria-hidden />}
                </Button>
                <Button
                  variant="destructive"
                  className="h-14 min-w-36 rounded-full text-base"
                  onClick={() => setConfirmEnd(true)}
                  disabled={callState === "ending"}
                >
                  {callState === "ending" ? <Loader2 className="animate-spin" aria-hidden /> : <PhoneOff aria-hidden />}
                  {callState === "ending" ? "Wrapping up" : "End call"}
                </Button>
              </div>
            </>
          )}

          {callState === "ended" && (
            <div className="rounded-2xl border bg-card p-5 text-center shadow-lg">
              <h1 className="text-xl font-semibold">Great talking with you, {member.name}!</h1>
              <p className="mt-1 text-sm text-muted-foreground">Your call was saved. A grown-up can see the summary in Calls.</p>
              <div className="mt-4 flex flex-col gap-2 sm:flex-row">
                <Button variant="outline" className="flex-1" onClick={reset}>
                  Talk again
                </Button>
                <Button className="flex-1" onClick={() => router.push("/dashboard/calls/")}>
                  Done
                </Button>
              </div>
            </div>
          )}

          {callState === "error" && !showIntro && (
            <div className="rounded-2xl border bg-card p-5 text-center shadow-lg">
              <p role="alert" className="text-sm">
                {detail ?? "The connection was lost."} What we heard so far was saved.
              </p>
              <div className="mt-4 flex flex-col gap-2 sm:flex-row">
                <Button variant="outline" className="flex-1" onClick={() => router.push("/dashboard/calls/")}>
                  Back to dashboard
                </Button>
                <Button className="flex-1" onClick={reset}>
                  Try again
                </Button>
              </div>
            </div>
          )}
        </div>
      </div>

      <ConfirmDialog
        open={confirmEnd}
        onOpenChange={setConfirmEnd}
        title="End this call?"
        description="The conversation will be saved and summarised for the grown-up."
        confirmLabel="End call"
        destructive
        onConfirm={() => {
          setConfirmEnd(false);
          clientRef.current?.end();
        }}
      />
    </div>
  );
}
