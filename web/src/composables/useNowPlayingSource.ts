import { defineStore } from 'pinia';
import { computed, ref, watch } from 'vue';
import type { SpotifyRepeat } from '@/api/types';
import { formatQuality, isHiRes } from '@/lib/format';
import { usePlayerStore } from '@/stores/player';
import { useSpotifyStore } from '@/stores/spotify';
import { useToastsStore } from '@/stores/toasts';
import { usePlayback } from './usePlayback';
import { useReconnecting } from './useReconnecting';

export type NowPlayingKind = 'musicd' | 'spotify';
export type NowPlayingRepeat = 'off' | 'all' | 'one';

/** What the player bar shows, from musicd's selected player or from Spotify. */
export type NowPlayingState = {
  kind: NowPlayingKind;
  /** null when nothing is loaded. */
  title: string | null;
  subtitle: string;
  /** One of the two, by kind: musicd's artwork, or Spotify's cover URL. */
  artworkId: number | null;
  coverUrl: string;
  to: { name: string };
  playing: boolean;
  loading: boolean;
  positionMs: number;
  durationMs: number;
  /** 0 to 100, or null when the player doesn't say. */
  volume: number | null;
  shuffle: boolean;
  repeat: NowPlayingRepeat;
  muted: boolean;
  canMute: boolean;
  canSeek: boolean;
  badge: { label: string; hires: boolean } | null;
  /** A ticking clock (milliseconds) for held values. */
  clock: number;
  /** Whether the controls wait. */
  disabled: boolean;
  /** Whether they wait for musicd or its player to come back. */
  reconnecting: boolean;
};

const fromSpotify: Record<SpotifyRepeat, NowPlayingRepeat> = {
  off: 'off',
  context: 'all',
  track: 'one',
};
const nextSpotify: Record<SpotifyRepeat, SpotifyRepeat> = {
  off: 'context',
  context: 'track',
  track: 'off',
};

/**
 * Which source the bar shows: the one that most recently started playing, musicd at first. A
 * paused source stays shown until the other starts; Spotify without a track gives way to musicd.
 * A store, so the bar and the keyboard agree.
 */
const useSourceStore = defineStore('nowPlayingSource', () => {
  const player = usePlayerStore();
  const spotify = useSpotifyStore();
  const source = ref<NowPlayingKind>('musicd');

  // A player another app took over (a WiiM playing Spotify) is detached: not musicd playing.
  const musicdPlaying = computed(() => {
    const s = player.session;
    return !!s && (s.state === 'playing' || s.state === 'loading') && !s.detached;
  });
  const spotifyPlaying = computed(() => !!spotify.nowPlaying?.track && spotify.nowPlaying.playing);
  const spotifyTrack = computed(() => !!spotify.nowPlaying?.track);

  // musicd wins when both play at load: Spotify's first reading doesn't take the bar from a
  // musicd session already playing, whichever arrived first. musicd's watch comes after
  // Spotify's, so it wins when both are there before the store.
  let spotifyRead = false;
  watch(
    [spotifyPlaying, () => spotify.state !== null],
    ([playing, read]) => {
      if (playing && (spotifyRead || !musicdPlaying.value)) source.value = 'spotify';
      spotifyRead = read;
    },
    { immediate: true },
  );
  watch(musicdPlaying, (p) => p && (source.value = 'musicd'), { immediate: true });
  watch(spotifyTrack, (t) => !t && (source.value = 'musicd'), { immediate: true });

  const kind = computed<NowPlayingKind>(() =>
    source.value === 'spotify' && spotifyTrack.value ? 'spotify' : 'musicd',
  );
  return { kind, musicdPlaying };
});

/** The player bar's source, musicd or Spotify, with the controls aimed at it. */
export function useNowPlayingSource() {
  const player = usePlayerStore();
  const spotify = useSpotifyStore();
  const toasts = useToastsStore();
  const pb = usePlayback();
  const reconnecting = useReconnecting();
  const choice = useSourceStore();

  const musicd = (): NowPlayingState => {
    const s = player.session;
    const t = player.track;
    let suffix = '';
    if (player.external) suffix = ' · playing from another app';
    else if (s?.detached) suffix = ' · another app took over this player';
    else if (s && !s.online && t) suffix = ' · player offline';
    return {
      kind: 'musicd',
      title: t?.title ?? null,
      subtitle: `${t?.artist ?? ''}${suffix}`,
      artworkId: t?.artwork?.id ?? null,
      coverUrl: '',
      to: { name: 'now-playing' },
      playing: player.playing,
      loading: s?.state === 'loading',
      positionMs: player.positionMs,
      durationMs: player.durationMs,
      volume: s && s.volume >= 0 ? s.volume : null,
      shuffle: !!s?.shuffle,
      repeat: s?.repeat ?? 'off',
      muted: !!s?.muted,
      canMute: true,
      canSeek: !player.external && !reconnecting.value,
      badge: t ? { label: formatQuality(t), hires: isHiRes(t) } : null,
      clock: player.now,
      disabled: reconnecting.value,
      reconnecting: reconnecting.value,
    };
  };

  const fromStore = (): NowPlayingState => {
    const np = spotify.nowPlaying!;
    const t = np.track!;
    // A restricted device refuses every command: the controls wait as for an unreachable app.
    const disabled = !!spotify.error || np.restricted;
    return {
      kind: 'spotify',
      title: t.name,
      subtitle:
        t.artists.join(', ') +
        (np.deviceName ? ` · on ${np.deviceName}` : '') +
        (np.restricted ? " · can't be controlled from here" : ''),
      artworkId: null,
      coverUrl: t.coverUrl,
      to: { name: 'spotify' },
      playing: np.playing,
      loading: false,
      positionMs: spotify.positionMs,
      durationMs: t.durationMs,
      volume: np.volume,
      shuffle: np.shuffle,
      repeat: fromSpotify[np.repeat],
      muted: false,
      canMute: false,
      canSeek: !disabled,
      badge: null,
      clock: spotify.now,
      disabled,
      reconnecting: false,
    };
  };

  const state = computed(() => (choice.kind === 'spotify' ? fromStore() : musicd()));
  const onSpotify = () => choice.kind === 'spotify';

  /** Runs a Spotify command, its failure shown as a toast. */
  async function run(f: () => Promise<void>) {
    try {
      await f();
    } catch (e) {
      toasts.push(e instanceof Error ? e.message : String(e), 'error');
    }
  }

  /** Spotify's play and pause; a play pauses a musicd player that plays, not waiting for it. */
  function toggleSpotify() {
    if (spotify.nowPlaying?.playing) return run(spotify.pause);
    if (choice.musicdPlaying) void pb.pause();
    return run(spotify.play);
  }

  return {
    state,
    toggle: () => (onSpotify() ? toggleSpotify() : pb.toggle()),
    next: () => (onSpotify() ? run(spotify.next) : pb.next()),
    previous: () => (onSpotify() ? run(spotify.previous) : pb.previous()),
    seek: (ms: number) => (onSpotify() ? run(() => spotify.seek(ms)) : pb.seek(ms)),
    setVolume: (v: number) => (onSpotify() ? run(() => spotify.setVolume(v)) : pb.setVolume(v)),
    toggleShuffle: () =>
      onSpotify()
        ? run(() => spotify.setShuffle(!spotify.nowPlaying?.shuffle))
        : pb.toggleShuffle(),
    cycleRepeat: () =>
      onSpotify()
        ? run(() => spotify.setRepeat(nextSpotify[spotify.nowPlaying?.repeat ?? 'off']))
        : pb.cycleRepeat(),
    /** Spotify has no mute: does nothing there. */
    toggleMute: () => (onSpotify() ? Promise.resolve() : pb.toggleMute()),
  };
}
