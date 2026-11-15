# Upgrading TalkingHead and HeadAudio

Feelio's avatar is built on two open-source projects by Mika Suominen (MIT):

| Piece | How Feelio consumes it | Pinned at | Where |
| --- | --- | --- | --- |
| [TalkingHead](https://github.com/met4citizen/TalkingHead) (3D avatar, animation) | npm package, bundled by Next.js | `@met4citizen/talkinghead` 1.8.2 | `frontend/package.json` |
| [three.js](https://threejs.org) (TalkingHead's renderer) | npm package; must satisfy TalkingHead's `three` range | 0.186.1 | `frontend/package.json` |
| [HeadAudio](https://github.com/met4citizen/HeadAudio) (audio-driven lip-sync) | **Vendored build** loaded at runtime, not bundled | commit `c6d8af35…` | `frontend/public/headaudio/` (see `VENDORED.md`) |
| Avatar models (`julia.glb`, `david.glb`) | Copied from the HeadAudio/TalkingHead repos | n/a | `frontend/public/avatars/` |
| Typings for TalkingHead (it ships none) | Hand-written, minimal | n/a | `frontend/types/talkinghead.d.ts` |

HeadAudio isn't published to npm, so nothing will tell you it changed. That is why this
process exists: **new upstream releases bring fixes and enhancements (better lip-sync models,
new animations, bug fixes) that we only get if we look.**

## How you find out about updates

1. **Dependabot** (`.github/dependabot.yml`) opens weekly PRs for `@met4citizen/talkinghead`
   and `three`. They are grouped, because they must move together.
2. **A scheduled workflow** (`.github/workflows/upstream-check.yml`) runs
   `scripts/check-upstream.sh --strict` every Monday and opens (or updates) a GitHub issue named
   "Upstream update available" when TalkingHead, three or the vendored HeadAudio build is behind.
3. **By hand, any time:**

   ```sh
   scripts/check-upstream.sh
   ```

   Also watch the release pages: [TalkingHead releases](https://github.com/met4citizen/TalkingHead/releases)
   and [HeadAudio commits](https://github.com/met4citizen/HeadAudio/commits/main).

## The surface we depend on

Upgrades are safe when these keep working. If upstream renames or changes any of them, update
`frontend/components/call/avatar-stage.tsx` and `frontend/types/talkinghead.d.ts`.

**TalkingHead**: constructor options `ttsEndpoint`, `lipsyncModules`, `cameraView`,
`mixerGainSpeech`, `cameraDistance`, `cameraRotateEnable`, `lightAmbientIntensity`,
`lightDirectIntensity`, `lightSpotIntensity`; members `audioCtx`, `audioSpeechGainNode`,
`mtAvatar`, `opt.update`; methods `showAvatar()`, `start()`, `stop()`, `dispose()`,
`lookAtCamera()`, `speakWithHands()`. It also imports `three` and `three/addons/*`.

**HeadAudio**: `HeadAudio` class (`loadModel()`, `update()`, `start()`, `stop()`, `onvalue`,
`onstarted`, `onended`), the worklet module `headworklet.min.mjs` (registered with
`audioWorklet.addModule`), and the model file `model-en-mixed.bin`.

## Upgrade procedure

1. **Read the release notes** for breaking changes, renamed options, or new `three` requirements.
2. **Create a branch.**
3. **TalkingHead and three (npm):**

   ```sh
   cd frontend
   npm view @met4citizen/talkinghead version dependencies.three   # latest + required three range
   npm install --save-exact @met4citizen/talkinghead@<new> three@<newest within that range>
   ```

   Keep both versions **exact** (no `^`). Then check `npm run typecheck`; fix
   `types/talkinghead.d.ts` if members changed.
4. **HeadAudio (vendored):**

   ```sh
   git clone https://github.com/met4citizen/HeadAudio /tmp/HeadAudio
   cp /tmp/HeadAudio/dist/headaudio.min.mjs /tmp/HeadAudio/dist/headworklet.min.mjs \
      /tmp/HeadAudio/dist/model-en-mixed.bin frontend/public/headaudio/
   git -C /tmp/HeadAudio rev-parse HEAD     # paste into frontend/public/headaudio/VENDORED.md
   ```

   Update the "Upstream commit" line in `VENDORED.md` (the check script reads it). If upstream
   renamed files in `dist/`, update the paths in `avatar-stage.tsx`.
5. **Avatars (optional):** new models may appear in `avatars/` upstream. Each `.glb` is ~5 MB and
   is embedded in the Go binary, so only ship the ones we use. Confirm the license of any new model.
6. **Verify**:

   ```sh
   cd frontend && npm run lint && npm run typecheck && npm test && npm run build
   cd .. && go test ./internal/web/      # includes a check that exported pages work with our strict CSP
   ```

7. **Test in real browsers**. Unit tests can't cover WebGL or audio. At minimum:
   - Chrome desktop and **Safari on iPhone**: the avatar loads and idles; Start call; the companion
     speaks and the **mouth moves in sync**; you can interrupt it; mute/unmute works; End call.
   - The browser console shows **no Content-Security-Policy violations** (new TalkingHead/three
     versions sometimes load new resource types, such as workers or wasm). If they do, adjust
     `buildCSP` in `internal/web/security.go` rather than loosening it blindly.
   - Dark mode and a small phone viewport.
   - Cold load on a throttled network: check the bundle size didn't jump (`npm run build` output).
8. **Update this file's version table**, commit, and deploy.

## Rolling back

Revert the commit. The lockfile pins exact versions and `VENDORED.md` records the HeadAudio
commit, so a revert restores the previous behaviour exactly.
