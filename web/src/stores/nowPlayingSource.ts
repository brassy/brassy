import { defineStore } from 'pinia';
import { computed, ref, watch } from 'vue';
import { usePlayerStore } from './player';
import { useSpotifyStore } from './spotify';

export type NowPlayingKind = 'brassy' | 'spotify';

/**
 * Which source the bar shows: the one that most recently started playing, Brassy at first. A
 * paused source stays shown until the other starts; Spotify without a track gives way to Brassy.
 * A store, so the bar and the keyboard agree; a start of Brassy from this app also takes the bar
 * (`select`), which the state alone can't tell when a session already plays.
 */
export const useSourceStore = defineStore('nowPlayingSource', () => {
  const player = usePlayerStore();
  const spotify = useSpotifyStore();
  const source = ref<NowPlayingKind>('brassy');

  // A player another app took over (a WiiM playing Spotify) is detached: not Brassy playing.
  const brassyPlaying = computed(() => {
    const s = player.session;
    return !!s && (s.state === 'playing' || s.state === 'loading') && !s.detached;
  });
  const spotifyPlaying = computed(() => !!spotify.nowPlaying?.track && spotify.nowPlaying.playing);
  const spotifyTrack = computed(() => !!spotify.nowPlaying?.track);

  // Brassy wins when both play at load: Spotify's first reading doesn't take the bar from a
  // Brassy session already playing, whichever arrived first. Brassy's watch comes after
  // Spotify's, so it wins when both are there before the store.
  let spotifyRead = false;
  watch(
    [spotifyPlaying, () => spotify.state !== null],
    ([playing, read]) => {
      if (playing && (spotifyRead || !brassyPlaying.value)) source.value = 'spotify';
      spotifyRead = read;
    },
    { immediate: true },
  );
  watch(brassyPlaying, (p) => p && (source.value = 'brassy'), { immediate: true });
  watch(spotifyTrack, (t) => !t && (source.value = 'brassy'), { immediate: true });

  const kind = computed<NowPlayingKind>(() =>
    source.value === 'spotify' && spotifyTrack.value ? 'spotify' : 'brassy',
  );
  // The output picker overrides the automatic choice until the next start.
  function select(k: NowPlayingKind) {
    source.value = k;
  }
  return { kind, brassyPlaying, select };
});
