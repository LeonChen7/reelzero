#!/usr/bin/env bash
# Seed demo data through the real HTTP API: three users, follows, twelve
# videos and a few likes. Every request goes through the gateway, so seeding
# also exercises uploads, fan-out and the like pipeline.
#
# Prerequisites: make infra-up && make migrate-up && make storage-init,
# services running (bash deploy/scripts/run-local.sh).
# Usage: bash deploy/scripts/seed.sh   (GATEWAY=http://host:port to override)
set -euo pipefail

GW="${GATEWAY:-http://localhost:8888}"
DIR="$(cd "$(dirname "$0")/../seed/videos" && pwd)"
TMP="$(mktemp -d)"
trap 'rm -rf "$TMP"' EXIT
PASSWORD=reelzero123

json_field() { sed -n "s/.*\"$1\":\"\{0,1\}\([^\",}]*\).*/\1/p" | head -n1; }

user() { # name -> prints user_id, leaves a cookie jar in $TMP/name
  local name=$1
  curl -s -X POST "$GW/users" -d "username=$name&password=$PASSWORD" >/dev/null
  local resp
  resp=$(curl -s -c "$TMP/$name" -X POST "$GW/sessions" -d "username=$name&password=$PASSWORD")
  local id
  id=$(echo "$resp" | json_field user_id)
  if [[ -z "$id" ]]; then echo "login failed for $name: $resp" >&2; exit 1; fi
  echo "$id"
}

publish() { # name file title description -> prints video_id
  curl -s -b "$TMP/$1" -X POST "$GW/videos" \
    -F "file=@$2;type=video/mp4" --form-string "title=$3" --form-string "description=$4" | json_field video_id
}

curl -fsS -o /dev/null "$GW/feed-items?scene=timeline" 2>/dev/null || {
  echo "gateway is not reachable at $GW (start the services first)" >&2; exit 1; }

echo "users"
MIKA=$(user mika); ALEX=$(user alex); SAM=$(user sam)
echo "  mika=$MIKA alex=$ALEX sam=$SAM (password: $PASSWORD)"

echo "follows"
curl -s -b "$TMP/alex" -X PUT "$GW/users/me/following/$MIKA" >/dev/null
curl -s -b "$TMP/sam"  -X PUT "$GW/users/me/following/$MIKA" >/dev/null
curl -s -b "$TMP/sam"  -X PUT "$GW/users/me/following/$ALEX" >/dev/null
curl -s -b "$TMP/mika" -X PUT "$GW/users/me/following/$ALEX" >/dev/null

echo "videos"
owners=(mika mika alex mika sam alex mika alex mika sam alex mika)
titles=("Into the set" "Colour drift" "Game of life" "Rule 110" "Golden hour" "Carpet" \
        "Slow orbit" "Night shift" "Spiral" "Rule 30" "Triangles" "Spectrum")
ids=()
for i in "${!owners[@]}"; do
  n=$(printf %02d $((i + 1)))
  vid=$(publish "${owners[$i]}" "$DIR/sample-$n.mp4" "${titles[$i]}" "Generated sample $n #reelzero")
  [[ -z "$vid" ]] && { echo "  publishing sample-$n failed" >&2; continue; }
  ids+=("$vid")
  echo "  sample-$n -> ${owners[$i]} video $vid"
done

echo "likes"
for vid in "${ids[@]:0:6}"; do
  curl -s -b "$TMP/alex" -X PUT "$GW/videos/$vid/like" >/dev/null
  curl -s -b "$TMP/sam"  -X PUT "$GW/videos/$vid/like" >/dev/null
done

echo "done: ${#ids[@]} videos. Log in as mika / alex / sam with password $PASSWORD."
