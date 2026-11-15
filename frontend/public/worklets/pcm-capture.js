/**
 * Microphone capture worklet. Runs on the audio rendering thread (not the main
 * thread), so UI work such as 3D rendering cannot make the microphone stutter.
 *
 * It converts the microphone signal to mono PCM16 at `targetRate` (default 24 kHz,
 * the rate Feelio sends to and receives from the model) and posts fixed-size
 * chunks of raw bytes (an ArrayBuffer, transferred without copying) to the page.
 * If the AudioContext already runs at the target rate this is a straight
 * conversion; otherwise samples are linearly resampled, which keeps capture
 * working in browsers that cannot create a 24 kHz context next to a microphone
 * (for example Firefox).
 */
class PcmCaptureProcessor extends AudioWorkletProcessor {
  constructor(options) {
    super();
    const opts = (options && options.processorOptions) || {};
    this.target = opts.targetRate || 24000;
    this.chunk = opts.chunkSamples || 960; // 40 ms at 24 kHz
    this.ratio = sampleRate / this.target; // `sampleRate` is the context rate (worklet global)
    this.out = new Int16Array(this.chunk);
    this.n = 0;
    this.carry = new Float32Array(0);
    this.pos = 0; // fractional read position into carry+input
  }

  push(sample) {
    const s = sample < -1 ? -1 : sample > 1 ? 1 : sample;
    this.out[this.n++] = s < 0 ? s * 32768 : s * 32767;
    if (this.n === this.chunk) {
      this.port.postMessage(this.out.buffer, [this.out.buffer]);
      this.out = new Int16Array(this.chunk);
      this.n = 0;
    }
  }

  process(inputs) {
    const ch = inputs[0] && inputs[0][0];
    if (!ch) return true;

    if (this.ratio === 1) {
      for (let i = 0; i < ch.length; i++) this.push(ch[i]);
      return true;
    }

    const input = new Float32Array(this.carry.length + ch.length);
    input.set(this.carry, 0);
    input.set(ch, this.carry.length);

    let p = this.pos;
    while (p + 1 < input.length) {
      const i = Math.floor(p);
      const f = p - i;
      this.push(input[i] * (1 - f) + input[i + 1] * f);
      p += this.ratio;
    }
    const keep = Math.floor(p);
    this.carry = input.slice(keep);
    this.pos = p - keep;
    return true;
  }
}

registerProcessor("pcm-capture", PcmCaptureProcessor);
