import { useInfiniteQuery, useQuery } from '@tanstack/vue-query';
import { computed, type Ref } from 'vue';
import { api } from '@/api/client';
import { useSpotifyStore } from '@/stores/spotify';
import { useToastsStore } from '@/stores/toasts';

// The account's playlists, saved albums and top artists, which the Spotify home's rows and the
// sections of the page both list, and the artists it follows and the shows it saved, which only
// the Artists and Podcasts sections list:
// one query key each, so they share one cache and one invalidation. A refetch that fails keeps the
// cards a list already has; only an empty list shows the error.
const staleTime = 5 * 60_000;
const message = (e: Error | null, fallback: string) => (e ? e.message || fallback : '');

function useConnected() {
  const spotify = useSpotifyStore();
  return computed(() => !!spotify.account?.connected);
}

export function useSpotifyPlaylists() {
  const query = useInfiniteQuery({
    queryKey: ['spotify-playlists'],
    queryFn: ({ pageParam }) => api.spotifyPlaylists(pageParam),
    initialPageParam: 0,
    getNextPageParam: (last) => (last.hasMore ? last.next : undefined),
    enabled: useConnected(),
    staleTime,
  });
  const items = computed(() => (query.data.value?.pages ?? []).flatMap((p) => p.items));
  const error = computed(() =>
    items.value.length ? '' : message(query.error.value, "Spotify didn't send your playlists."),
  );
  return { query, items, error };
}

/**
 * The mixes from Spotify's private Home. It has no error of its own: the home falls back to the
 * account's playlists, and the settings, which pass their own enabled, say why there are none.
 */
export function useSpotifyMadeForYou(enabled: Ref<boolean> = useConnected()) {
  const query = useQuery({
    queryKey: ['spotify-made-for-you'],
    queryFn: () => api.spotifyMadeForYou(),
    enabled,
    staleTime,
  });
  const items = computed(() => query.data.value?.items ?? []);
  return { query, items };
}

export function useSpotifySavedAlbums() {
  const query = useInfiniteQuery({
    queryKey: ['spotify-saved-albums'],
    queryFn: ({ pageParam }) => api.spotifySavedAlbums(pageParam),
    initialPageParam: 0,
    getNextPageParam: (last) => (last.hasMore ? last.next : undefined),
    enabled: useConnected(),
    staleTime,
  });
  const items = computed(() => (query.data.value?.pages ?? []).flatMap((p) => p.items));
  const error = computed(() =>
    items.value.length ? '' : message(query.error.value, "Spotify didn't send your saved albums."),
  );
  return { query, items, error };
}

/** The shows the account saved, which only the Podcasts section lists. */
export function useSpotifySavedShows() {
  const query = useInfiniteQuery({
    queryKey: ['spotify-saved-shows'],
    queryFn: ({ pageParam }) => api.spotifySavedShows(pageParam),
    initialPageParam: 0,
    getNextPageParam: (last) => (last.hasMore ? last.next : undefined),
    enabled: useConnected(),
    staleTime,
  });
  const items = computed(() => (query.data.value?.pages ?? []).flatMap((p) => p.items));
  const error = computed(() =>
    items.value.length ? '' : message(query.error.value, "Spotify didn't send your saved shows."),
  );
  return { query, items, error };
}

export function useSpotifyTopArtists() {
  const query = useQuery({
    queryKey: ['spotify-top-artists'],
    queryFn: () => api.spotifyTopArtists(),
    enabled: useConnected(),
    staleTime,
  });
  const items = computed(() => query.data.value?.page?.items ?? []);
  const error = computed(() =>
    items.value.length ? '' : message(query.error.value, "Spotify didn't send your top artists."),
  );
  const reconnect = computed(() => query.data.value?.unavailable === 'reconnect');
  return { query, items, error, reconnect };
}

/** The artists the account follows, paged by the cursor Spotify answers rather than an offset. */
export function useSpotifyFollowedArtists() {
  const query = useInfiniteQuery({
    queryKey: ['spotify-followed-artists'],
    queryFn: ({ pageParam }) => api.spotifyFollowedArtists(pageParam),
    initialPageParam: '',
    getNextPageParam: (last) => (last.page.hasMore && last.page.nextCursor) || undefined,
    enabled: useConnected(),
    staleTime,
  });
  const items = computed(() => (query.data.value?.pages ?? []).flatMap((p) => p.page.items));
  const error = computed(() =>
    items.value.length
      ? ''
      : message(query.error.value, "Spotify didn't send the artists you follow."),
  );
  const reconnect = computed(() => query.data.value?.pages[0]?.unavailable === 'reconnect');
  return { query, items, error, reconnect };
}

/**
 * Whether a card's Play can start it: through the account, on a device that takes commands; with
 * no account playback, the start device, which is the Soloist unless another was picked.
 */
export function useSpotifyPlayable() {
  const spotify = useSpotifyStore();
  return computed(
    () =>
      !!spotify.account?.connected &&
      !(spotify.accountIdle && !spotify.startDevice) &&
      !spotify.nowPlaying?.restricted,
  );
}

/** Fetches a list's next page; a failure shows as a toast and the cards already shown stay. */
export function useShowMore() {
  const toasts = useToastsStore();
  return async (q: { fetchNextPage: () => Promise<{ isError: boolean; error: unknown }> }) => {
    const r = await q.fetchNextPage();
    if (r.isError) toasts.error(r.error);
  };
}
