import { useQueryClient } from '@tanstack/vue-query';
import { api } from '@/api/client';
import { contextType, useSpotifyStore } from '@/stores/spotify';
import { useToastsStore } from '@/stores/toasts';

/**
 * Changes what the connected Spotify account keeps: its queue and its Liked Songs. Each change
 * toasts its outcome, and on success refreshes the views that show it; a failure toasts the
 * error text and changes nothing.
 */
export function useSpotifyLibrary() {
  const queryClient = useQueryClient();
  const toasts = useToastsStore();
  const spotify = useSpotifyStore();

  async function run(fn: () => Promise<void>, done: string, refresh: () => void) {
    try {
      await fn();
    } catch (e) {
      toasts.push(e instanceof Error ? e.message : String(e), 'error');
      return false;
    }
    toasts.push(done);
    refresh();
    return true;
  }

  /** Liked Songs is keyed by the URI as opened, which carries the account's id: match its kind. */
  const refreshLikedSongs = () =>
    void queryClient.invalidateQueries({
      predicate: (q) =>
        q.queryKey[0] === 'spotify-context' && contextType(String(q.queryKey[1])) === 'collection',
    });

  return {
    /** Whether the track is in Liked Songs, asked of Spotify now; null, toasted, when it fails. */
    isSaved: (uri: string) =>
      queryClient
        .fetchQuery({
          queryKey: ['spotify-library', uri],
          queryFn: async () => !!(await api.spotifyLibraryContains([uri])).saved[0],
          staleTime: 0,
        })
        .catch((e: unknown) => {
          toasts.push(e instanceof Error ? e.message : String(e), 'error');
          return null;
        }),
    addToQueue: (uri: string) =>
      run(
        () => spotify.addToQueue(uri),
        'Added to queue',
        () => void queryClient.invalidateQueries({ queryKey: ['spotify-queue'] }),
      ),
    setTrackSaved: (uri: string, saved: boolean) =>
      run(
        () => (saved ? api.spotifyLibrarySave([uri]) : api.spotifyLibraryRemove([uri])),
        saved ? 'Saved to Liked Songs' : 'Removed from Liked Songs',
        () => {
          refreshLikedSongs();
          void queryClient.invalidateQueries({ queryKey: ['spotify-library', uri] });
        },
      ),
  };
}
