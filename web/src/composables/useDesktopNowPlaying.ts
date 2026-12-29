import { onScopeDispose, watch } from 'vue';
import { useRouter } from 'vue-router';
import { desktopPlayerId } from '@/lib/desktop';
import { usePlayerStore } from '@/stores/player';
import { useSpotifyStore } from '@/stores/spotify';
import { useNowPlayingSource, type NowPlayingState } from './useNowPlayingSource';
import { usePlayback } from './usePlayback';

/** The app closes a page's socket with this code when a newer page took over. */
const REPLACED = 4000;
const SEND_DELAY_MS = 150;
/** A position this far from where the clock puts it is a seek, and is sent. */
const SEEK_JUMP_MS = 2000;
const BACKOFF_START_MS = 1000;
const BACKOFF_MAX_MS = 30_000;

type StateMessage = {
  type: 'state';
  title: string | null;
  artist: string;
  album: string;
  durationMs: number;
  positionMs: number;
  sentAt: number;
  playing: boolean;
  canSeek: boolean;
  disabled: boolean;
  art?: { brassyId: number } | { spotifyUrl: string };
};

/** What the bar shows, in the shape the app's macOS Now Playing bridge takes. */
function message(s: NowPlayingState, artist: string, album: string, now: number): StateMessage {
  const art =
    s.artworkId !== null
      ? { brassyId: s.artworkId }
      : s.coverUrl
        ? { spotifyUrl: s.coverUrl }
        : undefined;
  return {
    type: 'state',
    title: s.title,
    artist,
    album,
    durationMs: Math.round(s.durationMs),
    positionMs: Math.round(s.positionMs),
    sentAt: now,
    playing: s.playing,
    canSeek: s.canSeek,
    disabled: s.disabled,
    ...(art && { art }),
  };
}

/** What a change in the message besides the position makes worth sending. */
function key(m: StateMessage): string {
  const { positionMs: _p, sentAt: _s, ...rest } = m;
  return JSON.stringify(rest);
}

/**
 * Tells the desktop app what the player bar shows, for macOS Now Playing and the media keys, and
 * runs the commands they and the app's menu send back: playback as the bar's own buttons would, and
 * opening a page. Does nothing outside the app.
 */
export function useDesktopNowPlaying() {
  if (!desktopPlayerId()) return;

  const player = usePlayerStore();
  const spotify = useSpotifyStore();
  const src = useNowPlayingSource();
  const pb = usePlayback();
  const router = useRouter();

  let ws: WebSocket | undefined;
  let stopped = false;
  let backoff = BACKOFF_START_MS;
  let retry: ReturnType<typeof setTimeout> | undefined;
  let debounce: ReturnType<typeof setTimeout> | undefined;
  let last: StateMessage | undefined;

  function current(): StateMessage {
    const s = src.state.value;
    let artist: string;
    let album: string;
    if (s.linked) {
      artist = (s.linked.track.artists ?? []).join(', ');
      album = s.linked.track.album;
    } else {
      artist = player.track?.artist ?? '';
      album = player.track?.album ?? '';
    }
    return message(s, artist, album, Date.now());
  }

  function send() {
    clearTimeout(debounce);
    debounce = undefined;
    if (ws?.readyState !== WebSocket.OPEN) return;
    last = current();
    ws.send(JSON.stringify(last));
  }

  /** Whether the app's picture is out of date: something changed, or the position jumped. */
  function stale(): boolean {
    if (!last) return true;
    const m = current();
    if (key(m) !== key(last)) return true;
    const expected = last.positionMs + (last.playing ? m.sentAt - last.sentAt : 0);
    return Math.abs(m.positionMs - expected) > SEEK_JUMP_MS;
  }

  function onChange() {
    if (debounce || ws?.readyState !== WebSocket.OPEN || !stale()) return;
    debounce = setTimeout(send, SEND_DELAY_MS);
  }

  function onCommand(data: unknown) {
    let c: { cmd?: unknown; positionMs?: unknown; page?: unknown };
    try {
      c = JSON.parse(String(data));
    } catch {
      return;
    }
    if (c.cmd === 'open') {
      if (typeof c.page === 'string' && router.hasRoute(c.page)) void router.push({ name: c.page });
      return;
    }
    const s = src.state.value;
    if (s.disabled) return;
    switch (c.cmd) {
      case 'toggle':
        void src.toggle();
        break;
      case 'play':
        if (!s.playing && !s.loading) void src.toggle();
        break;
      case 'pause':
        if (s.kind === 'brassy') {
          if (s.playing || s.loading) void pb.pause();
        } else if (s.playing) {
          void src.toggle();
        }
        break;
      case 'next':
        void src.next();
        break;
      case 'previous':
        void src.previous();
        break;
      case 'seek':
        if (s.canSeek && typeof c.positionMs === 'number' && Number.isFinite(c.positionMs)) {
          void src.seek(Math.max(0, c.positionMs));
        }
        break;
    }
  }

  function connect() {
    retry = undefined;
    const proto = location.protocol === 'https:' ? 'wss' : 'ws';
    const sock = new WebSocket(`${proto}://${location.host}/desktop/nowplaying`);
    ws = sock;
    sock.onopen = () => {
      backoff = BACKOFF_START_MS;
      last = undefined;
      send();
    };
    sock.onmessage = (e) => onCommand(e.data);
    sock.onclose = (e) => {
      if (ws !== sock) return;
      ws = undefined;
      clearTimeout(debounce);
      debounce = undefined;
      if (e.code === REPLACED) {
        stopped = true;
        unwatchSpotify?.();
        unwatchSpotify = undefined;
      }
      if (stopped) return;
      retry = setTimeout(connect, backoff);
      backoff = Math.min(backoff * 2, BACKOFF_MAX_MS);
    };
  }

  // While the bar shows Spotify the window keeps polling when hidden, so a track change made in
  // the Spotify app reaches the widget.
  let unwatchSpotify: (() => void) | undefined;
  watch(
    () => src.state.value.kind === 'spotify',
    (on) => {
      unwatchSpotify?.();
      unwatchSpotify = on && !stopped ? spotify.watch('background', { hidden: true }) : undefined;
    },
    { immediate: true },
  );

  // The position is watched too, for a seek; it ticks, so onChange sends only on a real change.
  watch(() => [key(current()), src.state.value.positionMs], onChange);

  connect();

  onScopeDispose(() => {
    stopped = true;
    clearTimeout(retry);
    clearTimeout(debounce);
    unwatchSpotify?.();
    ws?.close();
  });
}
