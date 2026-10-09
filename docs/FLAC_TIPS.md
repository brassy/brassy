# FLAC tips and tricks

Recipes for inspecting and fixing FLAC tags with `metaflac`, the command-line tool that ships with
the reference FLAC package (`brew install flac`, `apt install flac`). They are for tag problems that
show up in musicd as duplicate or misplaced artists and albums.

The examples are written for zsh or bash and run inside an album folder. Back up files before
rewriting tags in bulk.

## How musicd reads tags

- Artists come from `ARTIST`, and album artists from `ALBUMARTIST` (`ALBUM ARTIST` and
  `ALBUM_ARTIST` are read as aliases). Without an album artist, the track artists are used.
- Names are normalized to Unicode NFC, then compared ignoring the case of ASCII letters, so `dżem`
  and `Dżem` match. Spelling differences such as `Dzem` and `Dżem` never match, and they become
  separate artists. Case differences in non-ASCII letters (`DŻEM` and `Dżem`) are not reliably merged
  either, so keep the spelling consistent.
- An incremental scan only re-reads files whose size or modification time changed. If you keep
  modification times (`--preserve-modtime`), start a full rescan from the settings page afterwards.

## Inspect tags

Show one tag for every file, with file names:

```sh
metaflac --show-tag=ALBUMARTIST *.flac
```

Count the distinct values in a folder. More than one line means the album is tagged inconsistently:

```sh
metaflac --no-filename --show-tag=ALBUMARTIST *.flac | sort | uniq -c
```

Dump every tag of one file:

```sh
metaflac --export-tags-to=- "01 - Track.flac"
```

## Fix a misspelled album artist

An album artist that differs in one track splits the album's artist into two entries, for example
`Dzem` with 0 tracks next to `Dżem`. Replace the tag in the files that are wrong:

```sh
metaflac --remove-tag=ALBUMARTIST --set-tag=ALBUMARTIST=$'Dżem' "04 - Track.flac"
```

- `--set-tag` on its own adds a second value next to the old one, so remove the old value first.
- `$'Dżem'` spells a non-ASCII character by its code point, which avoids depending on how
  your keyboard or terminal enters it. Typing `Dżem` directly works as well.
- To set the same value on the whole album, use `*.flac` instead of a file name.

## Find and fix decomposed characters

A letter with a diacritic can be stored precomposed (`ż`, U+017C) or as a base letter followed by a
combining mark (`z` + U+0307). Both look identical. Taggers on macOS often write the second form. musicd
normalizes tags to NFC when it reads them, so this no longer causes duplicates, but other players and
tools may still treat the two forms as different.

List the files that contain combining marks in any tag:

```sh
for f in *.flac; do
  metaflac --export-tags-to=- "$f" | perl -CSD -ne 'exit 1 if /\p{Mn}/' || echo "$f"
done
```

Rewrite every tag in NFC:

```sh
for f in *.flac; do
  metaflac --export-tags-to=- "$f" | perl -CSD -MUnicode::Normalize -pe '$_ = NFC($_)' > tags.txt &&
  metaflac --remove-all-tags --import-tags-from=tags.txt "$f"
done
rm -f tags.txt
```

`--remove-all-tags` only clears the Vorbis comments. Embedded pictures and the audio are kept.
Values that span several lines, such as lyrics, are split into separate tags by the export and import
round trip, so check files with multi-line tags before running this on them.

## Check that files are intact

Decode every file and report errors without writing anything:

```sh
flac -t -s *.flac
```
