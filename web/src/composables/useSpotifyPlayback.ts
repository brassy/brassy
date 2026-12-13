import { usePlayback } from '@/composables/usePlayback';
import { useSourceStore } from '@/stores/nowPlayingSource';
import { useSpotifyStore } from '@/stores/spotify';
import { useToastsStore } from '@/stores/toasts';

/**
 * Starts Spotify playback from this app. Every start pauses a Brassy player that plays first, not
 * waiting for it, as the player bar's play does; a failure is a toast, not a rejection. Pages
 * start Spotify through this, never through the store's play functions directly.
 */
export function useSpotifyPlayback() {
  const spotify = useSpotifyStore();
  const source = useSourceStore();
  const toasts = useToastsStore();
  const pb = usePlayback();

  async function start(run: () => Promise<void>) {
    if (source.brassyPlaying) void pb.pause();
    try {
      await run();
    } catch (e) {
      toasts.push(e instanceof Error ? e.message : String(e), 'error');
    }
  }

  return {
    /** Plays a track alone. */
    playTrack: (trackUri: string) => start(() => spotify.playTrack(trackUri)),
    /** Plays an album, playlist or artist from its start. */
    playContext: (contextUri: string) => start(() => spotify.playContext(contextUri)),
    /** Plays a track within its album or playlist. */
    playInContext: (contextUri: string, trackUri: string) =>
      start(() => spotify.playInContext(contextUri, trackUri)),
    /** Resumes what Spotify has paused. */
    resume: () => start(() => spotify.play()),
  };
}
