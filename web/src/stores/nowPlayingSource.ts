import { defineStore } from 'pinia';
import { computed, ref, watch } from 'vue';
import { usePlayerStore } from './player';
import { useSpotifyStore } from './spotify';

export type NowPlayingKind = 'musicd' | 'spotify';

/**
 * Which source the bar shows: the one that most recently started playing, musicd at first. A
 * paused source stays shown until the other starts; Spotify without a track gives way to musicd.
 * A store, so the bar and the keyboard agree; a start of musicd from this app also takes the bar
 * (`select`), which the state alone can't tell when a session already plays.
 */
export const useSourceStore = defineStore('nowPlayingSource', () => {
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
  // The switch overrides the automatic choice until the next start.
  const canSwitch = computed(() => !!player.track && spotifyTrack.value);
  function select(k: NowPlayingKind) {
    source.value = k;
  }
  return { kind, musicdPlaying, canSwitch, select };
});
