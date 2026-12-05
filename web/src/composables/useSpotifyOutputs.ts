import { computed } from 'vue';
import type { SpotifyDevice } from '@/api/types';
import { usePlayback } from '@/composables/usePlayback';
import { useSourceStore } from '@/stores/nowPlayingSource';
import { useSpotifyStore } from '@/stores/spotify';
import { useToastsStore } from '@/stores/toasts';

/**
 * The Spotify account's Connect devices as outputs, the same in the output picker and on the
 * Devices page: the rows, what each says, and what picking one does.
 */
export function useSpotifyOutputs() {
  const spotify = useSpotifyStore();
  const source = useSourceStore();
  const toasts = useToastsStore();
  const pb = usePlayback();

  const onSpotify = computed(() => source.kind === 'spotify');
  // The account's Connect devices, in the desktop app with an account connected.
  const show = computed(() => !!spotify.account?.connected);

  /**
   * The device rows. A row is the only way to hand the bar back to Spotify, so the device Spotify
   * plays on always has one: the list is fetched less often than the playback, and may still be
   * loading or not show it yet.
   */
  const rows = computed<SpotifyDevice[]>(() => {
    const list = spotify.devices;
    const np = spotify.nowPlaying;
    if (!np?.track || list.some((d) => d.active)) return list;
    const here: SpotifyDevice = {
      id: '',
      name: np.deviceName || 'Spotify',
      type: '',
      active: true,
      volume: np.volume,
      restricted: np.restricted,
      soloist: np.source === 'soloist',
    };
    return [here, ...list];
  });

  /** Whether the bar shows Spotify on this device: the one output marked as chosen. */
  const chosen = (d: SpotifyDevice) => onSpotify.value && d.active;

  // The active device is the one Spotify plays on, or paused on: it stays active, and keeps a
  // WiiM on its Spotify input, until another device takes the playback. A Soloist that waits to
  // be picked says it's ready.
  function note(d: SpotifyDevice) {
    const kind = [d.type, d.soloist && 'Soloist'].filter(Boolean).join(' · ');
    let state: string | false = d.active && (spotify.nowPlaying?.playing ? 'Playing' : 'Paused');
    if (!d.active && d.soloist && spotify.state?.soloist.state === 'ready') state = 'Ready';
    const notes = [state, d.restricted ? "Can't be controlled from here" : kind];
    return notes.filter(Boolean).join(' · ');
  }

  // The device Spotify plays on only takes the bar, as picking musicd's selected player does; even
  // a restricted one, whose playback the bar can still show. Another one takes the playback, which
  // keeps playing or paused as it was: picking an output never starts anything, for musicd or
  // Spotify. Spotify's own "keep the state" pauses a moved playback, so play is sent as it was.
  // When Spotify plays, musicd pauses once the transfer went through.
  async function pick(d: SpotifyDevice) {
    if (d.active) return source.select('spotify');
    const playing = !!spotify.nowPlaying?.playing;
    try {
      await spotify.transfer(d.id, playing);
    } catch (e) {
      toasts.push(e instanceof Error ? e.message : String(e), 'error');
      return;
    }
    if (playing && source.musicdPlaying) void pb.pause();
    source.select('spotify');
  }

  /**
   * Whether picking a row would do anything: not for the chosen one, nor for the active device
   * while nothing plays, which has no playback to show.
   */
  const offered = (d: SpotifyDevice) => !chosen(d) && (!d.active || !!spotify.nowPlaying?.track);

  /** Whether a row can be picked: a restricted device only when it already plays. */
  const pickable = (d: SpotifyDevice) => !d.restricted || d.active;

  function label(d: SpotifyDevice) {
    return d.active ? `Show Spotify on ${d.name} in the player bar` : `Move Spotify to ${d.name}`;
  }

  return { onSpotify, show, rows, chosen, offered, note, pick, pickable, label };
}
