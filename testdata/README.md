# Test data

Everything in this directory except this file and `gen/` is generated and
gitignored. Never add real audio, album art or tag dumps of commercial releases.

- `make fixtures` runs `gen/fixtures.sh`, which writes a small synthetic library
  (sine waves with made-up tags) to `testdata/library`: 4 albums, one each in
  FLAC, MP3, M4A and WAV.
- `testdata/gen/fixtures.sh testdata/library 7` generates 7 albums, which adds
  AIFF, Ogg and a 96 kHz FLAC album: the formats repeat every 6 albums, and
  every second FLAC album is 96 kHz.
- `testdata/gen/fixtures.sh /tmp/big 1000` generates 1,000 albums (10,000
  tracks) for scanner performance tests.
- Go unit tests generate their own fixtures with ffmpeg in a temporary directory
  and skip when ffmpeg is not installed.
