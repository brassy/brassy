import type { InfiniteData } from '@tanstack/vue-query';
import { useInfiniteQuery, useQueries, useQueryClient } from '@tanstack/vue-query';
import { computed } from 'vue';
import { api } from '@/api/client';
import type { SpotifyRecent, SpotifyRecentEntry } from '@/api/types';
import { useSpotifyBrowse } from '@/composables/useSpotifyBrowse';
import { useSpotifyPlayback } from '@/composables/useSpotifyPlayback';
import { useSpotifyPlayable } from '@/composables/useSpotifyRows';
import { useSpotifyStore } from '@/stores/spotify';

const staleTime = 5 * 60_000;
const message = (e: Error | null, fallback: string) => (e ? e.message || fallback : '');

export const recentKindLabels = {
  album: 'Album',
  playlist: 'Playlist',
  artist: 'Artist',
  collection: 'Liked Songs',
};

/**
 * What played last on the account, as the Spotify page's home and the main Home list it: one query
 * key, so they share a cache. Each entry is a context (album, playlist, artist, Liked Songs) or a
 * bare track; `card` names and covers it, `artists` names an album's or a track's artists, `open`
 * shows it on the Spotify page and `play` starts it.
 */
export function useSpotifyRecent() {
  const spotify = useSpotifyStore();
  const playback = useSpotifyPlayback();
  const { openAlbum, openContext, openArtistByUri } = useSpotifyBrowse();
  const connected = computed(() => !!spotify.account?.connected);
  const playable = useSpotifyPlayable();

  // Coming back refetches what played last, and a refetch of an infinite query reads every loaded
  // page again, so the older pages are dropped first: "Show more" reads them anew.
  const queryClient = useQueryClient();
  queryClient.setQueryData<InfiniteData<SpotifyRecent, string>>(
    ['spotify-recent'],
    (d) => d && { pages: d.pages.slice(0, 1), pageParams: d.pageParams.slice(0, 1) },
  );
  // Older plays come by the cursor each answer carries (`before`), empty when Spotify has no more.
  const query = useInfiniteQuery({
    queryKey: ['spotify-recent'],
    queryFn: ({ pageParam }) => api.spotifyRecent(pageParam),
    initialPageParam: '',
    getNextPageParam: (last) => last.before || undefined,
    enabled: connected,
    staleTime,
    // What played last changes while the page is away, and nothing else tells it.
    refetchOnMount: 'always',
  });

  // A page of older plays can repeat a context an earlier page shows, so the later one is dropped.
  // A track played from no context is never dropped.
  const entries = computed(() => {
    const seen = new Set<string>();
    return (query.data.value?.pages ?? [])
      .flatMap((p) => p.entries)
      .filter((e) => {
        if (!e.context) return true;
        if (seen.has(e.context.uri)) return false;
        seen.add(e.context.uri);
        return true;
      });
  });

  // A recently played artist comes with no image or name of its own (the context's cover is the
  // track's album), so each one's context is fetched, under the key the opened page uses.
  const artistUris = computed(() => [
    ...new Set(
      entries.value.filter((e) => e.context?.type === 'artist').map((e) => e.context!.uri),
    ),
  ]);
  const artistContexts = useQueries({
    queries: computed(() =>
      artistUris.value.map((uri) => ({
        queryKey: ['spotify-context', uri],
        queryFn: () => api.spotifyContext(uri),
        enabled: connected.value,
        staleTime,
      })),
    ),
  });
  const artistInfo = computed(
    () => new Map(artistUris.value.map((uri, i) => [uri, artistContexts.value[i]?.data] as const)),
  );

  // A refetch that fails keeps the cards the row already has, as the other rows do.
  const error = computed(() =>
    entries.value.length ? '' : message(query.error.value, "Spotify didn't send what played last."),
  );
  const reconnect = computed(() => query.data.value?.pages[0]?.unavailable === 'reconnect');

  const names = (e: SpotifyRecentEntry) => e.track.artists?.join(', ') ?? '';
  // A context Spotify didn't name shows as its kind; a track from none shows as itself.
  const card = (e: SpotifyRecentEntry) => {
    const c = e.context;
    if (!c) return { name: e.track.name, coverUrl: e.track.coverUrl };
    // The cover of an artist context is the track's album, which isn't the artist's.
    if (c.type === 'artist') {
      const info = artistInfo.value.get(c.uri);
      return {
        name: info?.name || c.name || recentKindLabels.artist,
        coverUrl: info?.coverUrl ?? '',
      };
    }
    return { name: c.name || recentKindLabels[c.type], coverUrl: c.coverUrl || e.track.coverUrl };
  };
  // An album or a bare track shows its artists in place of a subtitle.
  const subtitle = (e: SpotifyRecentEntry) =>
    artists(e)?.names.length ? '' : e.context ? recentKindLabels[e.context.type] : names(e);
  // An album or a bare track names its artists, as links, in place of its kind; an album its own,
  // or the track's when Spotify sent none.
  const artists = (e: SpotifyRecentEntry) => {
    const c = e.context;
    if (c?.artists?.length) return { names: c.artists, uris: c.artistUris };
    return !c || c.type === 'album'
      ? { names: e.track.artists ?? [], uris: e.track.artistUris }
      : undefined;
  };

  function open(e: SpotifyRecentEntry) {
    const c = e.context;
    if (!c) return;
    const { name, coverUrl } = card(e);
    if (c.type === 'album') {
      const by = artists(e);
      openAlbum({
        uri: c.uri,
        name,
        artists: by?.names ?? [],
        artistUris: by?.uris ?? [],
        coverUrl,
        year: '',
        type: 'album',
        url: c.url,
      });
    } else if (c.type === 'artist') openArtistByUri(c.uri, name);
    else openContext(c.uri, c.type, name, coverUrl);
  }
  function play(e: SpotifyRecentEntry) {
    if (!playable.value) return;
    void (e.context ? playback.playContext(e.context.uri) : playback.playTrack(e.track.uri));
  }

  return { query, entries, error, reconnect, card, subtitle, artists, open, play };
}
