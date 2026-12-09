#!/usr/bin/env bash
# Fill reelzero with real videos: clips cut from the Blender open movies
# (Creative Commons Attribution), published through the real API so they go
# to S3, fan out to followers and show up in every feed.
#
#   bash deploy/ec2/ingest-open-movies.sh            # 6 clips per film
#   CLIPS=10 bash deploy/ec2/ingest-open-movies.sh
#
# Each clip's description carries the attribution the licence requires; the
# full list is in deploy/ec2/VIDEO_CREDITS.md.
set -euo pipefail

GW="${GATEWAY:-http://127.0.0.1:8888}"
CLIPS="${CLIPS:-6}"
SECONDS_PER_CLIP="${SECONDS_PER_CLIP:-12}"
WORK="${WORK:-$HOME/reelzero-media}"
PASSWORD="${SEED_PASSWORD:-reelzero123}"
mkdir -p "$WORK"
JAR="$WORK/cookies"; mkdir -p "$JAR"

# id|title|year|credit|licence|sources
# A source is a direct URL, or index:<directory URL>#<regex> to pick the first
# file in that directory listing whose name matches (case-insensitive), so a
# renamed file on the mirror doesn't break the script.
BLENDER=https://download.blender.org
IA=https://archive.org/download
FILMS=(
  "bbb|Big Buck Bunny|2008|Blender Foundation, bigbuckbunny.org|CC BY 3.0|$IA/BigBuckBunny_124/Content/big_buck_bunny_720p_surround.mp4 $BLENDER/peach/bigbuckbunny_movies/big_buck_bunny_720p_h264.mov index:$BLENDER/peach/bigbuckbunny_movies/#720p.*\.(mov|mp4|avi)$ index:$BLENDER/peach/bigbuckbunny_movies/#\.(mov|mp4|avi)$"
  "sintel|Sintel|2010|Blender Foundation, durian.blender.org|CC BY 3.0|$IA/Sintel/sintel-2048-stereo.mp4 $IA/Sintel/sintel-2048-stereo_512kb.mp4 index:$BLENDER/durian/movies/#(1280|720p).*\.(mp4|mkv|mov)$ index:$BLENDER/durian/movies/#\.(mp4|mkv|mov)$"
  "tos|Tears of Steel|2012|Blender Foundation, mango.blender.org|CC BY 3.0|$BLENDER/demo/movies/ToS/tears_of_steel_720p.mov index:$BLENDER/demo/movies/ToS/#720p.*\.(mov|mp4|mkv)$"
  "ed|Elephants Dream|2006|Orange Open Movie Project (Blender Foundation), elephantsdream.org|CC BY 2.5|$IA/ElephantsDream/ed_hd.mp4 $IA/ElephantsDream/ed_1024.mp4 index:$BLENDER/ED/#(720|1024|1280).*\.(mp4|mov|avi|mkv)$ index:$BLENDER/ED/#\.(mp4|mov|avi|mkv)$"
)
# ONLY=bbb,sintel limits the run to some films.
ONLY="${ONLY:-}"
# Which demo account posts which film.
declare -A OWNER=([bbb]=bunny.clips [sintel]=sintel.cuts [tos]=steel.reels [ed]=dream.frames)
VIEWERS=(alex sam mika)

json_field() { sed -n "s/.*\"$1\":\"\{0,1\}\([^\",}]*\).*/\1/p" | head -n1; }

login() { # name -> user id; registers on first use
  curl -s -X POST "$GW/users" --data-urlencode "username=$1" --data-urlencode "password=$PASSWORD" >/dev/null
  curl -s -c "$JAR/$1" -X POST "$GW/sessions" --data-urlencode "username=$1" --data-urlencode "password=$PASSWORD" | json_field user_id
}

resolve() { # source -> direct URL (see FILMS)
  local src=$1
  if [[ $src != index:* ]]; then echo "$src"; return; fi
  src=${src#index:}
  local dir=${src%%#*} re=${src#*#} name
  name=$(curl -fsSL --connect-timeout 15 "$dir" | grep -oE 'href="[^"?#]+"' | cut -d'"' -f2 | sed 's#.*/##' \
    | grep -iE "$re" | grep -viE '4k|2048|4096|trailer|teaser|making|sample' | head -n1) || true
  [[ -n "$name" ]] && echo "$dir$name"
}

fetch() { # id sources... -> path of the downloaded source
  local id=$1; shift
  local out="$WORK/$id.src" url
  [[ -s "$out" ]] && { echo "$out"; return; }
  for candidate in "$@"; do
    url=$(resolve "$candidate") || true
    [[ -n "$url" ]] || { echo "  nothing matched $candidate" >&2; continue; }
    echo "  downloading $url" >&2
    if curl -fL --retry 2 --connect-timeout 15 -o "$out.part" "$url"; then
      mv "$out.part" "$out"; echo "$out"; return
    fi
  done
  rm -f "$out.part"
  return 1
}

curl -fsS -o /dev/null "$GW/feed-items?scene=timeline&limit=1" || { echo "gateway not reachable at $GW" >&2; exit 1; }

echo "accounts"
declare -A UID_OF
for name in "${OWNER[@]}" "${VIEWERS[@]}"; do
  UID_OF[$name]=$(login "$name")
  [[ -n "${UID_OF[$name]}" ]] || { echo "login failed for $name" >&2; exit 1; }
  echo "  $name ${UID_OF[$name]}"
done
for v in "${VIEWERS[@]}"; do
  for o in "${OWNER[@]}"; do curl -s -b "$JAR/$v" -X PUT "$GW/users/me/following/${UID_OF[$o]}" >/dev/null; done
done

published=()
for entry in "${FILMS[@]}"; do
  IFS='|' read -r id title year credit licence urls <<<"$entry"
  [[ -z "$ONLY" || ",$ONLY," == *",$id,"* ]] || continue
  echo; echo "$title ($year)"
  # shellcheck disable=SC2086
  src=$(fetch "$id" $urls) || { echo "  no source reachable, skipping"; continue; }
  dur=$(ffprobe -v error -show_entries format=duration -of csv=p=0 "$src" | cut -d. -f1)
  for k in $(seq 1 "$CLIPS"); do
    # evenly spaced, skipping the first 8% and the last 15% (credits)
    start=$(( dur * 8 / 100 + (dur * 77 / 100) * (k - 1) / CLIPS ))
    clip="$WORK/$id-$k.mp4"
    if [[ ! -s "$clip" ]]; then
      ffmpeg -loglevel error -y -ss "$start" -i "$src" -t "$SECONDS_PER_CLIP" \
        -vf "scale=-2:1280,crop=720:1280,fps=30" -c:v libx264 -preset veryfast -crf 26 -pix_fmt yuv420p \
        -c:a aac -b:a 96k -ac 2 -movflags +faststart "$clip"
    fi
    # a re-run skips clips that were already published
    [[ -s "$clip.published" ]] && { echo "  clip $k already published (video $(cat "$clip.published"))"; continue; }
    owner=${OWNER[$id]}
    vid=$(curl -s -b "$JAR/$owner" -X POST "$GW/videos" -F "file=@$clip;type=video/mp4" \
      --form-string "title=$title · scene $k" \
      --form-string "description=From “$title” ($year) © $credit · $licence #openmovie #$id" | json_field video_id)
    if [[ -n "$vid" ]]; then
      published+=("$vid"); echo "$vid" >"$clip.published"; echo "  clip $k -> video $vid"
    else
      echo "  clip $k: publish failed"
    fi
  done
  rm -f "$src"
done

echo; echo "likes"
for vid in "${published[@]}"; do
  for v in "${VIEWERS[@]}"; do
    (( RANDOM % 3 )) && curl -s -b "$JAR/$v" -X PUT "$GW/videos/$vid/like" >/dev/null || true
  done
done
echo "done: ${#published[@]} clips published. Viewer accounts: ${VIEWERS[*]} (password $PASSWORD)."
