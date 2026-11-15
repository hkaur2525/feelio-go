#!/usr/bin/env bash
# Compares the TalkingHead / three / HeadAudio versions Feelio uses with upstream.
#
#   scripts/check-upstream.sh          # prints a report, exits 0
#   scripts/check-upstream.sh --strict # exits 1 when anything is behind (used by CI)
#
# See docs/UPGRADING_TALKINGHEAD.md for what to do when something is behind.
set -euo pipefail

cd "$(dirname "$0")/.."
strict=0
[[ "${1:-}" == "--strict" ]] && strict=1

behind=0
row() { printf '%-34s %-14s %-14s %s\n' "$1" "$2" "$3" "$4"; }

pinned() { node -p "require('./frontend/package.json').dependencies['$1']"; }

echo "Upstream check ($(date -u +%Y-%m-%dT%H:%MZ))"
echo
row "COMPONENT" "PINNED" "LATEST" "STATUS"

for pkg in @met4citizen/talkinghead; do
  have=$(pinned "$pkg")
  latest=$(npm view "$pkg" version 2>/dev/null || echo "?")
  if [[ "$have" == "$latest" ]]; then st="up to date"; else st="BEHIND"; behind=1; fi
  row "npm $pkg" "$have" "$latest" "$st"
done

# three must stay inside the range TalkingHead declares; report the newest allowed release.
th_range=$(npm view "@met4citizen/talkinghead@$(pinned @met4citizen/talkinghead)" dependencies.three 2>/dev/null || echo "?")
three_have=$(pinned three)
three_latest=$(npm view "three@$th_range" version 2>/dev/null | tail -1 | awk '{print $NF}' | tr -d "'" || true)
[[ -z "$three_latest" ]] && three_latest="?"
if [[ "$three_have" == "$three_latest" ]]; then st="up to date (range $th_range)"; else st="newer allowed ($th_range)"; fi
row "npm three" "$three_have" "$three_latest" "$st"

# HeadAudio is vendored (not on npm): compare the recorded commit with upstream HEAD.
vendored=$(grep -oE 'Upstream commit: `[0-9a-f]{40}`' frontend/public/headaudio/VENDORED.md | grep -oE '[0-9a-f]{40}' || true)
upstream=$(git ls-remote https://github.com/met4citizen/HeadAudio HEAD 2>/dev/null | cut -f1 || true)
if [[ -z "$upstream" ]]; then
  row "HeadAudio (vendored)" "${vendored:0:10}" "?" "could not reach GitHub"
elif [[ "$vendored" == "$upstream" ]]; then
  row "HeadAudio (vendored)" "${vendored:0:10}" "${upstream:0:10}" "up to date"
else
  row "HeadAudio (vendored)" "${vendored:0:10}" "${upstream:0:10}" "BEHIND"; behind=1
fi

echo
if [[ $behind -eq 1 ]]; then
  echo "Something is behind. Read the release notes, then follow docs/UPGRADING_TALKINGHEAD.md."
  echo "  TalkingHead releases: https://github.com/met4citizen/TalkingHead/releases"
  echo "  HeadAudio commits:    https://github.com/met4citizen/HeadAudio/commits/main"
  [[ $strict -eq 1 ]] && exit 1
fi
exit 0
