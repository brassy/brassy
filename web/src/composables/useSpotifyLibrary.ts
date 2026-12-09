import { useQuery, useQueryClient } from '@tanstack/vue-query';
import { computed, type Ref } from 'vue';
import { api } from '@/api/client';
import { contextType, contextUri, useSpotifyStore } from '@/stores/spotify';
import { useToastsStore } from '@/stores/toasts';

/**
 * The URI the library calls take for an opened item: a Soloist artist list stands for the artist,
 * and a legacy "spotify:user:<id>:playlist:<id>" for the playlist.
 */
export function libraryUri(uri: string): string {
  const parts = contextUri(uri).split(':');
  if (parts.length === 5 && parts[1] === 'user' && parts[3] === 'playlist') {
    return `spotify:playlist:${parts[4]}`;
  }
  return parts.join(':');
}

/**
 * Whether the account keeps the item (an album it saved, an artist or playlist it follows): one
 * call when uri is not empty, undefined until it answers or when it fails.
 */
export function useLibraryState(uri: Ref<string>) {
  return useQuery({
    queryKey: computed(() => ['spotify-library', uri.value]),
    queryFn: async () => !!(await api.spotifyLibraryContains([uri.value])).saved[0],
    enabled: computed(() => !!uri.value),
    staleTime: 5 * 60_000,
  });
}

const kept = {
  album: { on: 'Album saved', off: 'Album removed from library' },
  artist: { on: 'Following', off: 'Unfollowed' },
  playlist: { on: 'Following', off: 'Unfollowed' },
} as const;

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
    /**
     * Saves or removes an album, follows or unfollows an artist or playlist, shown at once and put
     * back, with the error toasted, when Spotify refuses.
     */
    setItemSaved: async (uri: string, kind: keyof typeof kept, saved: boolean) => {
      const key = ['spotify-library', uri];
      queryClient.setQueryData(key, saved);
      const ok = await run(
        () => (saved ? api.spotifyLibrarySave([uri]) : api.spotifyLibraryRemove([uri])),
        saved ? kept[kind].on : kept[kind].off,
        () => {
          if (kind === 'artist') return;
          void queryClient.invalidateQueries({
            queryKey: kind === 'album' ? ['spotify-saved-albums'] : ['spotify-playlists'],
          });
        },
      );
      if (!ok) queryClient.setQueryData(key, !saved);
      return ok;
    },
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
