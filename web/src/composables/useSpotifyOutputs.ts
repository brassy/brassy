import { computed } from 'vue';
import { ApiError } from '@/api/client';
import type { SpotifyDevice } from '@/api/types';
import { spotifyDeviceName, spotifyDeviceTitle } from '@/lib/deviceIcon';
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
    // With no account playback the track is the Soloist's: its own row stands for it when listed,
    // and the picked device's row while it holds the track.
    if (idle.value && (spotify.held || list.some((d) => d.soloist))) return list;
    const here: SpotifyDevice = {
      id: '',
      name: np.deviceName || 'Spotify',
      type: np.deviceType,
      active: true,
      volume: np.volume,
      restricted: np.restricted,
      soloist: np.source === 'soloist',
    };
    return [here, ...list];
  });

  // With no account playback there is nothing to move: a pick chooses where the next play
  // starts, and takes the Soloist's paused track, shown then, along to resume there.
  const idle = computed(() => spotify.accountIdle);
  const isStart = (d: SpotifyDevice) => idle.value && d.id === spotify.startDevice?.id;
  // The device a paused track waits on while the account has no playback: the Soloist, or the
  // device a pick moved the track to.
  const holds = (d: SpotifyDevice) =>
    idle.value &&
    spotify.followSoloist &&
    !!spotify.nowPlaying?.track &&
    (spotify.held ? isStart(d) : d.soloist);

  /**
   * The Spotify output marked as chosen: the device the bar shows Spotify on, or with no playback
   * the one a play starts on.
   */
  const chosen = (d: SpotifyDevice) => (onSpotify.value && (d.active || holds(d))) || isStart(d);

  /**
   * The one option of the picker's listbox that is selected: the device the bar shows Spotify on,
   * else, with no Soloist track to show, the start device. Brassy's own player is selected while
   * the bar shows Brassy; the start device then only says "Starts here".
   */
  const selected = (d: SpotifyDevice) =>
    onSpotify.value && (d.active || holds(d) || (isStart(d) && !rows.value.some(holds)));

  /** The row's name, or the label of its type while the name is still a bare id. */
  const shownName = (d: SpotifyDevice) => spotifyDeviceName(d.name, d.type);
  const labelled = (d: SpotifyDevice) => shownName(d) !== d.name;

  // The active device is the one Spotify plays on, or paused on: it stays active, and keeps a
  // WiiM on its Spotify input, until another device takes the playback. A Soloist that waits to
  // be picked says it's ready. With no playback, the start device says a play starts there.
  function note(d: SpotifyDevice) {
    // A row shown as its type's label leaves the type out: the label already says it.
    const kind = [labelled(d) ? '' : d.type, d.soloist && 'Soloist'].filter(Boolean).join(' · ');
    let state: string | false =
      ((!idle.value && d.active) || holds(d)) &&
      (spotify.nowPlaying?.playing ? 'Playing' : 'Paused');
    if (!state && !d.active && d.soloist && spotify.state?.soloist.state === 'ready') {
      state = 'Ready';
    }
    const notes = [
      isStart(d) && !(spotify.held && holds(d)) && 'Starts here',
      state,
      d.restricted ? "Can't be controlled from here" : kind,
    ];
    return notes.filter(Boolean).join(' · ');
  }

  // The device Spotify plays on only takes the bar, as picking Brassy's selected player does; even
  // a restricted one, whose playback the bar can still show. Another one takes the playback, which
  // keeps playing or paused as it was: picking an output never starts anything, for Brassy or
  // Spotify. Spotify's own "keep the state" pauses a moved playback, so play is sent as it was.
  // When Spotify plays, Brassy pauses once the transfer went through. With no playback, a pick
  // only makes the device the start device; a paused track the Soloist holds moves there and
  // takes the bar. A paused playback Spotify won't transfer waits on the device for Play.
  async function pick(d: SpotifyDevice) {
    if (idle.value) {
      spotify.setStart(d.id);
      if (holds(d)) source.select('spotify');
      return;
    }
    if (d.active) return source.select('spotify');
    const playing = !!spotify.nowPlaying?.playing;
    if (spotify.held && !playing) {
      spotify.holdOn(d.id);
      return source.select('spotify');
    }
    try {
      await spotify.transfer(d.id, playing);
    } catch (e) {
      // The app answers 502 for Spotify's server error.
      if (!playing && e instanceof ApiError && e.status === 502 && spotify.holdOn(d.id)) {
        return source.select('spotify');
      }
      toasts.push(e instanceof Error ? e.message : String(e), 'error');
      return;
    }
    if (playing && source.brassyPlaying) void pb.pause();
    source.select('spotify');
  }

  /**
   * Whether picking a row would do anything: not for the chosen one, unless it is the Soloist
   * whose paused track the bar doesn't show yet.
   */
  const offered = (d: SpotifyDevice) => !chosen(d) || (holds(d) && !onSpotify.value);

  /**
   * Whether a row can be picked: a restricted device only when it already plays, and never as
   * the start device, since a play can't be started on it.
   */
  const pickable = (d: SpotifyDevice) => !d.restricted || (!idle.value && d.active);

  function label(d: SpotifyDevice) {
    const name = shownName(d);
    if (holds(d) && !onSpotify.value) return `Show Spotify on ${name} in the player bar`;
    if (idle.value) return `Start Spotify on ${name}`;
    return d.active ? `Show Spotify on ${name} in the player bar` : `Move Spotify to ${name}`;
  }

  return {
    onSpotify,
    show,
    rows,
    chosen,
    selected,
    offered,
    note,
    pick,
    pickable,
    label,
    shownName,
    nameTitle: (d: SpotifyDevice) => spotifyDeviceTitle(d.name),
  };
}
