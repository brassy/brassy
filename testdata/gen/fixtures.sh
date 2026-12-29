#!/usr/bin/env bash
# Generates a synthetic test library: short sine waves in every supported format,
# tagged with made-up metadata. Nothing here is real or copyrighted audio.
#
# Usage: testdata/gen/fixtures.sh [out_dir] [albums]
#   out_dir  defaults to testdata/library
#   albums   number of synthetic albums (10 tracks each); default 4
set -euo pipefail

OUT="${1:-testdata/library}"
ALBUMS="${2:-4}"
command -v ffmpeg >/dev/null || { echo "ffmpeg is required" >&2; exit 1; }

FORMATS=(flac mp3 m4a wav aiff ogg)
ff() { ffmpeg -nostdin -hide_banner -loglevel error -y "$@"; }

gen_track() { # dir file ext rate title artist album albumartist track disc year genre
  local dir=$1 file=$2 ext=$3 rate=$4
  local -a meta=(-metadata "title=$5" -metadata "artist=$6" -metadata "album=$7"
    -metadata "album_artist=$8" -metadata "track=$9" -metadata "disc=${10}"
    -metadata "date=${11}" -metadata "genre=${12}")
  local freq=$((220 + ${9} * 40))
  local src=(-f lavfi -i "sine=frequency=${freq}:sample_rate=${rate}:duration=2")
  case $ext in
    flac) ff "${src[@]}" -ac 2 -sample_fmt s32 -bits_per_raw_sample 24 "${meta[@]}" "$dir/$file.flac" ;;
    mp3)  ff "${src[@]}" -ac 2 -c:a libmp3lame -b:a 128k -id3v2_version 4 "${meta[@]}" "$dir/$file.mp3" ;;
    m4a)  ff "${src[@]}" -ac 2 -c:a aac -b:a 128k "${meta[@]}" "$dir/$file.m4a" ;;
    wav)  ff "${src[@]}" -ac 2 -c:a pcm_s16le -write_id3v2 1 "${meta[@]}" "$dir/$file.wav" ;;
    aiff) ff "${src[@]}" -ac 2 -c:a pcm_s16be -write_id3v2 1 "${meta[@]}" "$dir/$file.aiff" ;;
    ogg)  ff "${src[@]}" -ac 2 -c:a libvorbis "${meta[@]}" "$dir/$file.ogg" 2>/dev/null \
            || ff "${src[@]}" -ac 2 -c:a vorbis -strict -2 "${meta[@]}" "$dir/$file.ogg" ;;
  esac
}

mkdir -p "$OUT"
# A cover image (a flat colour square) for folder-art tests.
COVER="$OUT/.cover.png"
ff -f lavfi -i "color=c=0x6d28d9:s=600x600" -frames:v 1 "$COVER"

for ((a = 1; a <= ALBUMS; a++)); do
  ext=${FORMATS[$(((a - 1) % ${#FORMATS[@]}))]}
  artist="Test Artist $(((a - 1) / 2 + 1))"
  album="Synthetic Album $a"
  dir="$OUT/$artist/$album"
  mkdir -p "$dir"
  rate=44100; [[ $ext == flac && $(((a - 1) / ${#FORMATS[@]} % 2)) -eq 1 ]] && rate=96000
  for t in $(seq 1 10); do
    gen_track "$dir" "$(printf '%02d' "$t") Tone $t" "$ext" "$rate" "Tone $t" "$artist" "$album" "$artist" "$t" 1 "$((2000 + a))" "Test Genre $((a % 3 + 1))"
  done
  cp "$COVER" "$dir/cover.png"
  echo "generated $dir ($ext)"
done
rm -f "$COVER"
