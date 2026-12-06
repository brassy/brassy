<script setup lang="ts">
import { useInfiniteQuery, useQueries, useQuery } from '@tanstack/vue-query';
import { computed } from 'vue';
import { api } from '@/api/client';
import type { SpotifyRecentEntry } from '@/api/types';
import LoadingSpinner from '@/components/common/LoadingSpinner.vue';
import SpotifyAlbumCard from '@/components/spotify/SpotifyAlbumCard.vue';
import SpotifyHomeSection from '@/components/spotify/SpotifyHomeSection.vue';
import { useSpotifyBrowse } from '@/composables/useSpotifyBrowse';
import { useSpotifyPlayback } from '@/composables/useSpotifyPlayback';
import { useSpotifyStore } from '@/stores/spotify';
import { useToastsStore } from '@/stores/toasts';

// What the Spotify page offers when nothing plays: what played last, the account's playlists,
// saved albums and top artists. Each row is its own query, so a failure or a missing scope hides
// that row's cards and nothing else. A card opens in the page as a search result does; its Play
// button starts it. "Made for you" lists the playlists Spotify owns, when the account's playlists
// hold any (to verify what Spotify still shares with apps).
const spotify = useSpotifyStore();
const toasts = useToastsStore();
const playback = useSpotifyPlayback();
const { openAlbum, openArtist, openContext, openArtistByUri } = useSpotifyBrowse();
const connected = computed(() => !!spotify.account?.connected);
const staleTime = 5 * 60_000;

const recent = useQuery({
  queryKey: ['spotify-recent'],
  queryFn: () => api.spotifyRecent(),
  enabled: connected,
  staleTime,
  // What played last changes while the home is away, and nothing else tells it.
  refetchOnMount: 'always',
});
const playlists = useInfiniteQuery({
  queryKey: ['spotify-playlists'],
  queryFn: ({ pageParam }) => api.spotifyPlaylists(pageParam),
  initialPageParam: 0,
  getNextPageParam: (last) => (last.hasMore ? last.next : undefined),
  enabled: connected,
  staleTime,
});
const savedAlbums = useInfiniteQuery({
  queryKey: ['spotify-saved-albums'],
  queryFn: ({ pageParam }) => api.spotifySavedAlbums(pageParam),
  initialPageParam: 0,
  getNextPageParam: (last) => (last.hasMore ? last.next : undefined),
  enabled: connected,
  staleTime,
});
const topArtists = useQuery({
  queryKey: ['spotify-top-artists'],
  queryFn: () => api.spotifyTopArtists(),
  enabled: connected,
  staleTime,
});

// A recently played artist comes with no image or name of its own (the context's cover is the
// track's album), so each one's context is fetched, under the key the opened page uses.
const artistUris = computed(() => [
  ...new Set(
    (recent.data.value?.entries ?? [])
      .filter((e) => e.context?.type === 'artist')
      .map((e) => e.context!.uri),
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

// Plays through the account, on a device that takes commands: with no account playback, the
// start device, which is the Soloist unless another was picked.
const playable = computed(
  () =>
    connected.value &&
    !(spotify.accountIdle && !spotify.startDevice) &&
    !spotify.nowPlaying?.restricted,
);

const message = (e: Error | null, fallback: string) => (e ? e.message || fallback : '');
const recentEntries = computed(() => recent.data.value?.entries ?? []);
const allPlaylists = computed(() => (playlists.data.value?.pages ?? []).flatMap((p) => p.items));
const madeForYou = computed(() => allPlaylists.value.filter((p) => p.spotifyOwned));
const yourPlaylists = computed(() => allPlaylists.value.filter((p) => !p.spotifyOwned));
const albums = computed(() => (savedAlbums.data.value?.pages ?? []).flatMap((p) => p.items));
const artists = computed(() => topArtists.data.value?.page?.items ?? []);

// A refetch that fails keeps the cards the row already has, as the other rows do.
const recentError = computed(() =>
  recentEntries.value.length
    ? ''
    : message(recent.error.value, "Spotify didn't send what played last."),
);
const playlistsError = computed(() =>
  allPlaylists.value.length
    ? ''
    : message(playlists.error.value, "Spotify didn't send your playlists."),
);
const albumsError = computed(() =>
  albums.value.length
    ? ''
    : message(savedAlbums.error.value, "Spotify didn't send your saved albums."),
);
const artistsError = computed(() =>
  artists.value.length
    ? ''
    : message(topArtists.error.value, "Spotify didn't send your top artists."),
);
const recentReconnect = computed(() => recent.data.value?.unavailable === 'reconnect');
const artistsReconnect = computed(() => topArtists.data.value?.unavailable === 'reconnect');

// A row shows with cards, a failure or the reconnect notice; with none of them it is left out.
const showRecent = computed(
  () => recentEntries.value.length > 0 || !!recentError.value || recentReconnect.value,
);
const showMade = computed(() => madeForYou.value.length > 0);
// A page of only Spotify's own playlists still shows the row, for its Show more.
const showPlaylists = computed(
  () => yourPlaylists.value.length > 0 || !!playlistsError.value || playlists.hasNextPage.value,
);
const showAlbums = computed(() => albums.value.length > 0 || !!albumsError.value);
const showArtists = computed(
  () => artists.value.length > 0 || !!artistsError.value || artistsReconnect.value,
);
const pending = computed(
  () =>
    connected.value &&
    (recent.isPending.value ||
      playlists.isPending.value ||
      savedAlbums.isPending.value ||
      topArtists.isPending.value),
);
const empty = computed(
  () =>
    !pending.value &&
    !showRecent.value &&
    !showMade.value &&
    !showPlaylists.value &&
    !showAlbums.value &&
    !showArtists.value,
);

const kindLabels = {
  album: 'Album',
  playlist: 'Playlist',
  artist: 'Artist',
  collection: 'Liked Songs',
};
const names = (e: SpotifyRecentEntry) => e.track.artists?.join(', ') ?? '';
// A context Spotify didn't name shows as its kind; a track from none shows as itself.
const recentCard = (e: SpotifyRecentEntry) => {
  const c = e.context;
  if (!c) return { name: e.track.name, coverUrl: e.track.coverUrl };
  // The cover of an artist context is the track's album, which isn't the artist's.
  if (c.type === 'artist') {
    const info = artistInfo.value.get(c.uri);
    return { name: info?.name || c.name || kindLabels.artist, coverUrl: info?.coverUrl ?? '' };
  }
  return { name: c.name || kindLabels[c.type], coverUrl: c.coverUrl || e.track.coverUrl };
};

function openRecent(e: SpotifyRecentEntry) {
  const c = e.context;
  if (!c) return;
  const card = recentCard(e);
  if (c.type === 'album')
    openAlbum({
      uri: c.uri,
      name: card.name,
      artists: e.track.artists ?? [],
      artistUris: e.track.artistUris ?? [],
      coverUrl: card.coverUrl,
      year: '',
      type: 'album',
      url: c.url,
    });
  else if (c.type === 'artist') openArtistByUri(c.uri, card.name);
  else openContext(c.uri, c.type, card.name, card.coverUrl);
}
function playRecent(e: SpotifyRecentEntry) {
  if (!playable.value) return;
  void (e.context ? playback.playContext(e.context.uri) : playback.playTrack(e.track.uri));
}
function playContext(uri: string) {
  if (!playable.value) return;
  void playback.playContext(uri);
}
async function more(q: typeof playlists | typeof savedAlbums) {
  const r = await q.fetchNextPage();
  if (r.isError) toasts.push(r.error instanceof Error ? r.error.message : String(r.error), 'error');
}
</script>

<template>
  <div class="space-y-8" data-testid="spotify-home">
    <LoadingSpinner v-if="pending" />
    <SpotifyHomeSection
      v-if="showRecent"
      id="recent"
      title="Recently played"
      :error="recentError"
      :reconnect="recentReconnect"
    >
      <SpotifyAlbumCard
        v-for="(e, i) in recentEntries"
        :key="`${i}-${e.context?.uri ?? e.track.uri}`"
        :album="recentCard(e)"
        :subtitle="e.context ? kindLabels[e.context.type] : names(e)"
        :playable="playable"
        :uri="e.context?.uri"
        :openable="!!e.context"
        :round="e.context?.type === 'artist'"
        data-testid="spotify-home-card"
        @open="openRecent(e)"
        @play="playRecent(e)"
      />
    </SpotifyHomeSection>
    <SpotifyHomeSection v-if="showMade" id="made" title="Made for you">
      <SpotifyAlbumCard
        v-for="p in madeForYou"
        :key="p.uri"
        :album="p"
        :subtitle="p.owner"
        :playable="playable"
        :uri="p.uri"
        data-testid="spotify-home-card"
        @open="openContext(p.uri, 'playlist', p.name, p.coverUrl)"
        @play="playContext(p.uri)"
      />
    </SpotifyHomeSection>
    <SpotifyHomeSection
      v-if="showPlaylists"
      id="playlists"
      title="Your playlists"
      :error="playlistsError"
      :has-more="playlists.hasNextPage.value"
      :loading-more="playlists.isFetchingNextPage.value"
      @more="more(playlists)"
    >
      <SpotifyAlbumCard
        v-for="p in yourPlaylists"
        :key="p.uri"
        :album="p"
        :subtitle="p.owner"
        :playable="playable"
        :uri="p.uri"
        data-testid="spotify-home-card"
        @open="openContext(p.uri, 'playlist', p.name, p.coverUrl)"
        @play="playContext(p.uri)"
      />
    </SpotifyHomeSection>
    <SpotifyHomeSection
      v-if="showAlbums"
      id="albums"
      title="Saved albums"
      :error="albumsError"
      :has-more="savedAlbums.hasNextPage.value"
      :loading-more="savedAlbums.isFetchingNextPage.value"
      @more="more(savedAlbums)"
    >
      <SpotifyAlbumCard
        v-for="(a, i) in albums"
        :key="`${i}-${a.uri}`"
        :album="a"
        :subtitle="(a.artists ?? []).join(', ')"
        :playable="playable"
        :uri="a.uri"
        data-testid="spotify-home-card"
        @open="openAlbum(a)"
        @play="playContext(a.uri)"
      />
    </SpotifyHomeSection>
    <SpotifyHomeSection
      v-if="showArtists"
      id="artists"
      title="Top artists"
      :error="artistsError"
      :reconnect="artistsReconnect"
    >
      <SpotifyAlbumCard
        v-for="a in artists"
        :key="a.uri"
        :album="a"
        subtitle="Artist"
        round
        :playable="playable"
        :uri="a.uri"
        data-testid="spotify-home-card"
        @open="openArtist(a)"
        @play="playContext(a.uri)"
      />
    </SpotifyHomeSection>
    <p v-if="empty" class="text-xl font-semibold">Nothing playing</p>
  </div>
</template>
