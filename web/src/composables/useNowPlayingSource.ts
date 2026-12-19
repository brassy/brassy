import { computed } from 'vue';
import type { SpotifyRepeat, SpotifyTrack } from '@/api/types';
import { spotifyDeviceName } from '@/lib/deviceIcon';
import { formatQuality, formatStream, isHiRes } from '@/lib/format';
import { useSourceStore, type NowPlayingKind } from '@/stores/nowPlayingSource';
import { usePlayerStore } from '@/stores/player';
import { useSpotifyStore } from '@/stores/spotify';
import { useToastsStore } from '@/stores/toasts';
import { usePlayback } from './usePlayback';
import { useReconnecting } from './useReconnecting';

export type { NowPlayingKind };
export type NowPlayingRepeat = 'off' | 'all' | 'one';

/** What the player bar shows, from Brassy's selected player or from Spotify. */
export type NowPlayingState = {
  kind: NowPlayingKind;
  /** null when nothing is loaded. */
  title: string | null;
  subtitle: string;
  /** A Spotify track whose artist and album names are links, then the suffix; replaces subtitle. */
  linked?: { track: SpotifyTrack; suffix: string };
  /** One of the two, by kind: Brassy's artwork, or Spotify's cover URL. */
  artworkId: number | null;
  artworkVersion?: string;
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
  /** A paused track waits on its device: only Play and seek do anything. */
  held: boolean;
  /** Whether they wait for Brassy or its player to come back. */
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

/** The player bar's source, Brassy or Spotify, with the controls aimed at it. */
export function useNowPlayingSource() {
  const player = usePlayerStore();
  const spotify = useSpotifyStore();
  const toasts = useToastsStore();
  const pb = usePlayback();
  const reconnecting = useReconnecting();
  const choice = useSourceStore();

  const brassy = (): NowPlayingState => {
    const s = player.session;
    const t = player.track;
    let suffix = '';
    if (player.external) suffix = ' · playing from another app';
    else if (s?.detached) suffix = ' · another app took over this player';
    else if (s && !s.online && t) suffix = ' · player offline';
    return {
      kind: 'brassy',
      title: t?.title ?? null,
      subtitle: `${t?.artist ?? ''}${suffix}`,
      artworkId: t?.artwork?.id ?? null,
      artworkVersion: t?.artwork?.version,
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
      held: false,
      reconnecting: reconnecting.value,
    };
  };

  const fromStore = (): NowPlayingState => {
    const np = spotify.nowPlaying!;
    const t = np.track!;
    // A restricted device refuses every command: the controls wait as for an unreachable app.
    const noResume = spotify.held && !spotify.canResume;
    const disabled = !!spotify.error || np.restricted || noResume;
    const suffix =
      (np.deviceName ? ` · on ${spotifyDeviceName(np.deviceName, np.deviceType)}` : '') +
      (np.restricted ? " · can't be controlled from here" : '') +
      (noResume ? " · can't be resumed there" : '');
    return {
      kind: 'spotify',
      title: t.name,
      subtitle: t.artists.join(', ') + suffix,
      linked: { track: t, suffix },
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
      // Spotify has no mute: volume 0 stands in for it.
      muted: np.volume === 0,
      canMute: np.volume !== null,
      canSeek: !disabled,
      // Only a Soloist's log tells the stream's format; the Web API doesn't.
      badge: np.source === 'soloist' && np.format ? formatStream(np.format) : null,
      clock: spotify.now,
      disabled,
      held: spotify.held,
      reconnecting: false,
    };
  };

  const state = computed(() => (choice.kind === 'spotify' ? fromStore() : brassy()));
  const onSpotify = () => choice.kind === 'spotify';

  /** Runs a Spotify command, its failure shown as a toast. */
  async function run(f: () => Promise<void>) {
    try {
      await f();
    } catch (e) {
      toasts.push(e instanceof Error ? e.message : String(e), 'error');
    }
  }

  /** Spotify's play and pause; a play pauses a Brassy player that plays, not waiting for it. */
  function toggleSpotify() {
    if (spotify.nowPlaying?.playing) return run(spotify.pause);
    if (choice.brassyPlaying) void pb.pause();
    return run(spotify.play);
  }

  return {
    state,
    select: choice.select,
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
    /** On Spotify, mutes by setting its volume to 0 and unmutes back to the last level. */
    toggleMute: () => (onSpotify() ? run(spotify.toggleMute) : pb.toggleMute()),
  };
}
