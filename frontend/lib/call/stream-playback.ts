/**
 * Routes a remote WebRTC audio stream into a Web Audio graph, so the avatar's
 * lip-sync (HeadAudio, fed from `destination`) hears the companion's voice and
 * the avatar's gain controls volume, exactly like PCM audio does.
 *
 * Chromium delivers no samples from a remote WebRTC stream to Web Audio unless
 * the stream is also attached to a media element. The element is muted, so the
 * sound is played once, through the graph.
 *
 * Returns a function that disconnects everything.
 */
export function attachRemoteStream(ctx: AudioContext, destination: AudioNode, stream: MediaStream): () => void {
  const el = new Audio();
  el.muted = true;
  el.autoplay = true;
  el.srcObject = stream;
  void el.play().catch(() => {
    /* autoplay is allowed after the user's click; the graph works regardless */
  });

  const source = ctx.createMediaStreamSource(stream);
  source.connect(destination);

  return () => {
    try {
      source.disconnect();
    } catch {
      /* already disconnected */
    }
    el.pause();
    el.srcObject = null;
  };
}
