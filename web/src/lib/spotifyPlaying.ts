import type { SoloistFormat, SoloistSnapshot, SpotifyRepeat } from '@/api/types';

/** What the page shows as playing: the account's playback, or else the Soloist's. */
export type SpotifyNowPlaying = {
  source: 'account' | 'soloist';
  deviceName: string;
  /** The Connect device's type ("AVR", …), or '' when unknown; the Soloist has none. */
  deviceType: string;
  playing: boolean;
  track: {
    uri: string;
    name: string;
    artists: string[];
    artistUris?: string[] | null;
    album: string;
    albumUri?: string;
    coverUrl: string;
    durationMs: number;
    explicit?: boolean;
    /** The item on open.spotify.com, or '' when the URI names none. */
    url: string;
  } | null;
  positionMs: number;
  /** 0 to 100, or null when the device doesn't say or can't set it. */
  volume: number | null;
  shuffle: boolean;
  repeat: SpotifyRepeat;
  /** Whether the device takes no commands from the app (a car, a receive-only TV). */
  restricted: boolean;
  /** The Soloist's stream format, when known; the account's playback has none. */
  format?: SoloistFormat | null;
  /**
   * What the track plays from: type is album, playlist, artist, collection (Liked Songs), show or
   * another Spotify value. The account's playback carries no name or cover; the Soloist's may.
   */
  context: SpotifyPlayingContext | null;
};

export type SpotifyPlayingContext = { uri: string; type: string; name: string; coverUrl: string };

const openTypes = new Set(['track', 'episode', 'album', 'artist', 'playlist', 'show']);

/** The open.spotify.com page of a "spotify:<type>:<id>" URI, or '' for any other URI. */
export function spotifyUrl(uri: string): string {
  const [scheme, type, id, ...rest] = uri.split(':');
  if (scheme !== 'spotify' || !openTypes.has(type!) || !id || rest.length) return '';
  if (!/^[A-Za-z0-9]+$/.test(id)) return '';
  return `https://open.spotify.com/${type}/${id}`;
}

/**
 * The context type a URI names: the type of "spotify:<type>:<id>", or collection for Liked Songs
 * ("spotify:user:<id>:collection"), or '' for any other URI.
 */
export function contextType(uri: string): string {
  const parts = uri.split(':');
  if (parts[0] !== 'spotify') return '';
  if (parts.length === 4 && parts[1] === 'user' && parts[3] === 'collection') return 'collection';
  return parts.length === 3 && parts[2] ? parts[1]! : '';
}

/**
 * The context URI the app can list: Soloist names the "Popular" tracks of an artist page by a
 * list URI ("spotify:list:<segment>:artist_<id>"), which stands for the artist. Any other URI is
 * kept.
 */
export function contextUri(uri: string): string {
  const m = /^spotify:list:[^:]+:artist_([0-9A-Za-z]+)$/.exec(uri);
  return m ? `spotify:artist:${m[1]}` : uri;
}

/**
 * Adds the tracks of seq that the list lacks. Seq is in the list's order, so a track goes before
 * the next track of seq the list already holds, or after the one before it: a list started from
 * its beginning gets its first tracks at the top, not the bottom.
 */
export function mergeTracks<T extends { uri: string }>(list: T[], seq: T[]) {
  const at = (t: T) => list.findIndex((x) => x.uri === t.uri);
  let pos: number | null = null;
  seq.forEach((t, i) => {
    const found = at(t);
    if (found >= 0) {
      pos = found + 1;
      return;
    }
    if (pos === null) {
      const later = seq.slice(i).find((x) => at(x) >= 0);
      pos = later ? at(later) : list.length;
    }
    list.splice(pos, 0, t);
    pos++;
  });
}

/**
 * Whether the Soloist is the account's active device, or plays the track the account reports. A
 * skip reaches the account and the Soloist at different times, one track apart, so any track the
 * Soloist has played or queued counts as the same playback.
 */
export function soloistPlaysAccount(snap: SoloistSnapshot | null, uri: string | undefined) {
  if (!snap?.track) return false;
  if (snap.active) return true;
  return [snap.track, ...(snap.upcoming ?? []), ...(snap.previous ?? [])].some(
    (t) => t.uri === uri,
  );
}

export function soloistContext(s: SoloistSnapshot): SpotifyNowPlaying['context'] {
  const uri = s.context?.uri;
  if (!uri) return null;
  return { ...s.context!, uri: contextUri(uri), type: contextType(contextUri(uri)) };
}

export function fromSoloist(s: SoloistSnapshot, deviceName: string): SpotifyNowPlaying {
  const t = s.track;
  return {
    source: 'soloist',
    deviceName: s.deviceName || deviceName,
    deviceType: '',
    playing: s.playing,
    track: t ? { ...t, artists: t.artists ?? [], url: spotifyUrl(t.uri) } : null,
    positionMs: s.positionMs,
    volume: s.volume,
    shuffle: s.shuffle,
    repeat: s.repeatTrack ? 'track' : s.repeatContext ? 'context' : 'off',
    restricted: false,
    format: s.format ?? null,
    context: soloistContext(s),
  };
}
