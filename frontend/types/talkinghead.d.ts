// Minimal typings for the parts of TalkingHead that Feelio uses. The package ships no types.
// When upgrading TalkingHead (see docs/UPGRADING_TALKINGHEAD.md), re-check these members.
declare module "@met4citizen/talkinghead" {
  export class TalkingHead {
    constructor(node: HTMLElement, options?: Record<string, unknown>);
    /** Web Audio context owned by TalkingHead; everything the avatar says must flow through it. */
    audioCtx: AudioContext;
    /** Gain node feeding the avatar's speech into its analyser and lip-sync consumers. */
    audioSpeechGainNode: GainNode;
    /** Morph-target (blend shape) state keyed by name, e.g. "viseme_aa". */
    mtAvatar: Record<string, Record<string, unknown>>;
    /** Options object; `update` is called every animation frame with the delta in ms. */
    opt: Record<string, unknown> & { update?: ((dt: number) => void) | null };
    showAvatar(avatar: Record<string, unknown>, onprogress?: ((ev: ProgressEvent) => void) | null): Promise<void>;
    start(): void;
    stop(): void;
    dispose(): void;
    lookAtCamera(ms: number): void;
    speakWithHands(delay?: number, prob?: number): void;
  }
}
