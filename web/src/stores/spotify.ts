import { defineStore } from 'pinia';
import { computed, ref } from 'vue';
import { api } from '@/api/client';
import type { SoloistSnapshot, SpotifyRepeat, SpotifyState } from '@/api/types';
import { desktopPlayerId } from '@/lib/desktop';

/** What the page shows as playing: the account's playback, or else the Soloist's. */
export type SpotifyNowPlaying = {
  source: 'account' | 'soloist';
  deviceName: string;
  playing: boolean;
  track: {
    uri: string;
    name: string;
    artists: string[];
    album: string;
    coverUrl: string;
    durationMs: number;
    /** The item on open.spotify.com, or '' when the URI names none. */
    url: string;
  } | null;
  positionMs: number;
  /** 0 to 100, or null when the device doesn't say. */
  volume: number | null;
  shuffle: boolean;
  repeat: SpotifyRepeat;
};

const openTypes = new Set(['track', 'episode', 'album', 'artist', 'playlist', 'show']);

/** The open.spotify.com page of a "spotify:<type>:<id>" URI, or '' for any other URI. */
export function spotifyUrl(uri: string): string {
  const [scheme, type, id, ...rest] = uri.split(':');
  if (scheme !== 'spotify' || !openTypes.has(type!) || !id || rest.length) return '';
  if (!/^[A-Za-z0-9]+$/.test(id)) return '';
  return `https://open.spotify.com/${type}/${id}`;
}

function fromSoloist(s: SoloistSnapshot, deviceName: string): SpotifyNowPlaying {
  const t = s.track;
  return {
    source: 'soloist',
    deviceName: s.deviceName || deviceName,
    playing: s.playing,
    track: t ? { ...t, artists: t.artists ?? [], url: spotifyUrl(t.uri) } : null,
    positionMs: s.positionMs,
    volume: s.volume,
    shuffle: s.shuffle,
    repeat: s.repeatTrack ? 'track' : s.repeatContext ? 'context' : 'off',
  };
}

const pollMs = 1000;
const tickMs = 250;

/**
 * The desktop app's Spotify state, polled from its proxy while the Spotify page is open and
 * the window visible. Outside the app it never polls.
 */
export const useSpotifyStore = defineStore('spotify', () => {
  const state = ref<SpotifyState | null>(null);
  /** Why the last poll failed, or ''. */
  const error = ref('');
  const now = ref(Date.now());
  /** The position the page counts on from, and when it was taken. */
  const anchor = ref({ positionMs: 0, at: 0 });

  const soloist = computed(() => state.value?.soloist ?? null);
  const account = computed(() => state.value?.account ?? null);
  const player = computed(() => state.value?.player ?? null);
  const devices = computed(() => state.value?.devices ?? []);

  const nowPlaying = computed<SpotifyNowPlaying | null>(() => {
    const s = state.value;
    if (!s) return null;
    if (s.account.connected) {
      const p = s.player;
      if (!p) return null;
      return {
        source: 'account',
        deviceName: p.device?.name ?? '',
        playing: p.playing,
        track: p.track
          ? {
              ...p.track,
              artists: p.track.artists ?? [],
              url: p.track.url || spotifyUrl(p.track.uri),
            }
          : null,
        positionMs: p.positionMs,
        volume: p.device?.volume ?? null,
        shuffle: p.shuffle,
        repeat: p.repeat,
      };
    }
    const snap = s.soloist.snapshot;
    return snap?.track ? fromSoloist(snap, s.soloist.deviceName) : null;
  });

  /** The position counted on from the last one reported while playing, up to the duration. */
  const positionMs = computed(() => {
    const np = nowPlaying.value;
    if (!np) return 0;
    const elapsed = np.playing ? Math.max(0, now.value - anchor.value.at) : 0;
    const pos = anchor.value.positionMs + elapsed;
    const d = np.track?.durationMs ?? 0;
    return d > 0 ? Math.min(pos, d) : pos;
  });

  function setState(next: SpotifyState) {
    const prev = nowPlaying.value;
    state.value = next;
    const np = nowPlaying.value;
    // The account's position is as old as the app's last Web API poll, so a repeat of it is
    // not a fresh reading: keep counting from the first.
    const same =
      prev &&
      np &&
      prev.source === np.source &&
      prev.track?.uri === np.track?.uri &&
      prev.playing === np.playing &&
      prev.positionMs === np.positionMs;
    if (!same) anchor.value = { positionMs: np?.positionMs ?? 0, at: Date.now() };
  }

  let inFlight = false;
  async function refresh() {
    if (inFlight) return;
    inFlight = true;
    try {
      setState(await api.spotifyState());
      error.value = '';
    } catch (e) {
      error.value = e instanceof Error ? e.message : String(e);
    } finally {
      inFlight = false;
    }
  }

  let watching = false;
  let poll: ReturnType<typeof setInterval> | undefined;
  let tick: ReturnType<typeof setInterval> | undefined;

  function schedule() {
    const run = watching && document.visibilityState === 'visible';
    if (run && !poll) {
      void refresh();
      poll = setInterval(() => void refresh(), pollMs);
      tick = setInterval(() => (now.value = Date.now()), tickMs);
    } else if (!run && poll) {
      clearInterval(poll);
      clearInterval(tick);
      poll = tick = undefined;
    }
  }

  /** Polls while the window is visible, until stop. Does nothing outside the desktop app. */
  function start() {
    if (watching || !desktopPlayerId()) return;
    watching = true;
    document.addEventListener('visibilitychange', schedule);
    schedule();
  }

  function stop() {
    if (!watching) return;
    watching = false;
    document.removeEventListener('visibilitychange', schedule);
    schedule();
  }

  /** Runs a command, then polls at once so the page shows its effect. */
  async function send(run: () => Promise<void>) {
    try {
      await run();
    } finally {
      void refresh();
    }
  }

  // Each control goes to the account's playback when one is connected, and else to Soloist.
  const viaAccount = () => !!account.value?.connected;

  const play = () =>
    send(() =>
      viaAccount()
        ? api.spotifyPlayer({ action: 'play' })
        : api.spotifySoloist({ command: 'play' }),
    );
  const pause = () =>
    send(() =>
      viaAccount()
        ? api.spotifyPlayer({ action: 'pause' })
        : api.spotifySoloist({ command: 'pause' }),
    );
  const next = () =>
    send(() =>
      viaAccount()
        ? api.spotifyPlayer({ action: 'next' })
        : api.spotifySoloist({ command: 'skip_next' }),
    );
  const previous = () =>
    send(() =>
      viaAccount()
        ? api.spotifyPlayer({ action: 'previous' })
        : api.spotifySoloist({ command: 'skip_prev' }),
    );
  const seek = (ms: number) =>
    send(() => {
      const positionMs = Math.max(0, Math.round(ms));
      return viaAccount()
        ? api.spotifyPlayer({ action: 'seek', positionMs })
        : api.spotifySoloist({ command: 'seek', positionMs });
    });
  const setVolume = (v: number) =>
    send(() => {
      const volume = Math.min(100, Math.max(0, Math.round(v)));
      return viaAccount()
        ? api.spotifyPlayer({ action: 'volume', volume })
        : api.spotifySoloist({ command: 'set_volume', volume });
    });
  const setShuffle = (enabled: boolean) =>
    send(() =>
      viaAccount()
        ? api.spotifyPlayer({ action: 'shuffle', enabled })
        : api.spotifySoloist({ command: 'set_shuffle', enabled }),
    );
  const setRepeat = (mode: SpotifyRepeat) =>
    send(async () => {
      if (viaAccount()) return api.spotifyPlayer({ action: 'repeat', mode });
      // Soloist has a switch for each; how the two combine is undocumented, so repeating the
      // track leaves the context switch as it is.
      if (mode === 'track') {
        return api.spotifySoloist({ command: 'set_repeat_track', enabled: true });
      }
      await api.spotifySoloist({ command: 'set_repeat_track', enabled: false });
      await api.spotifySoloist({ command: 'set_repeat_context', enabled: mode === 'context' });
    });
  /** Moves the account's playback to a device, playing there. */
  const transfer = (deviceId: string) => send(() => api.spotifyTransfer(deviceId, true));

  return {
    state,
    error,
    now,
    soloist,
    account,
    player,
    devices,
    nowPlaying,
    positionMs,
    refresh,
    start,
    stop,
    play,
    pause,
    next,
    previous,
    seek,
    setVolume,
    setShuffle,
    setRepeat,
    transfer,
  };
});
