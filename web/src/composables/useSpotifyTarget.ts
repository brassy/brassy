import { computed } from 'vue';
import { usePlayback } from '@/composables/usePlayback';
import { useSourceStore } from '@/stores/nowPlayingSource';
import { useSpotifyStore } from '@/stores/spotify';
import { useToastsStore } from '@/stores/toasts';

/**
 * The Spotify Connect device a track of the last-played view plays on: the start device, which
 * the output picker and the Devices page mark and let you change while Spotify has no playback.
 * It is the app's Soloist, this computer, unless another one was picked since the app loaded.
 */
export function useSpotifyTarget() {
  const spotify = useSpotifyStore();
  const source = useSourceStore();
  const toasts = useToastsStore();
  const pb = usePlayback();

  /** The device a click plays on, or null when none can be controlled. */
  const target = computed(() => spotify.startDevice);

  const hint = computed(() =>
    target.value || spotify.devicesLoading ? '' : 'Pick a Spotify speaker in Devices',
  );

  /**
   * Plays a track of a context on the target. Spotify then takes the bar, and musicd pauses, as
   * when picking a Spotify output moves a playback. A failure only shows a toast. Resolves to
   * whether Spotify took the play.
   */
  async function play(contextUri: string, trackUri: string): Promise<boolean> {
    const t = target.value;
    if (!t) return false;
    try {
      await spotify.playInContext(contextUri, trackUri, t.id);
    } catch (e) {
      toasts.push(e instanceof Error ? e.message : String(e), 'error');
      return false;
    }
    if (source.musicdPlaying) void pb.pause();
    source.select('spotify');
    return true;
  }

  return { target, hint, play };
}
