/** What findPlaying compares of a listed track. */
export type ListedTrack = {
  uri: string;
  name: string;
  artists: string[] | null;
  durationMs: number;
  linkedFrom?: string;
};

/** What findPlaying compares of the playing track. */
export type PlayingTrack = {
  uri: string;
  name: string;
  artists: string[] | null;
  durationMs: number;
};

/** How far apart two copies of one recording may run. */
const sameLengthMs = 2000;

/**
 * The index of the playing track in a list, or -1. The player may report another copy of a listed
 * track: one Spotify relinked for the market, which the list links, or another release of the
 * album, which nothing links, so a row with the same name, artists and length stands in for that.
 */
export function findPlaying(tracks: readonly ListedTrack[], current?: PlayingTrack | null): number {
  if (!current) return -1;
  const i = tracks.findIndex((t) => t.uri === current.uri || t.linkedFrom === current.uri);
  if (i >= 0) return i;
  const artists = (current.artists ?? []).join('\n');
  return tracks.findIndex(
    (t) =>
      t.name === current.name &&
      (t.artists ?? []).join('\n') === artists &&
      Math.abs(t.durationMs - current.durationMs) <= sameLengthMs,
  );
}
