<script setup lang="ts">
import { useQuery } from '@tanstack/vue-query';
import { computed } from 'vue';
import { api } from '@/api/client';
import LoadingSpinner from '@/components/common/LoadingSpinner.vue';
import SpotifyAlbumCard from '@/components/spotify/SpotifyAlbumCard.vue';
import SpotifyHomeSection from '@/components/spotify/SpotifyHomeSection.vue';
import { useSpotifyBrowse } from '@/composables/useSpotifyBrowse';
import { useSpotifyPlayback } from '@/composables/useSpotifyPlayback';
import { useSpotifyRecent } from '@/composables/useSpotifyRecent';
import {
  useShowMore,
  useSpotifyMadeForYou,
  useSpotifyPlayable,
  useSpotifyPlaylists,
  useSpotifySavedAlbums,
  useSpotifyTopArtists,
} from '@/composables/useSpotifyRows';
import { useSpotifyStore } from '@/stores/spotify';

// What the Spotify page offers when nothing plays: what played last, the account's playlists,
// saved albums and top artists. Each row is its own query, so a failure or a missing scope hides
// that row's cards and nothing else. A card opens in the page as a search result does; its Play
// button starts it. "Made for you" lists the mixes of Spotify's private Home, when its switch in
// the settings is on, else the playlists Spotify owns, when the account's playlists hold any (to
// verify what Spotify still shares with apps).
const spotify = useSpotifyStore();
const playback = useSpotifyPlayback();
const { openAlbum, openArtist, openContext } = useSpotifyBrowse();
const connected = computed(() => !!spotify.account?.connected);

const {
  query: recent,
  entries: recentEntries,
  error: recentError,
  reconnect: recentReconnect,
  card: recentCard,
  subtitle: recentSubtitle,
  artists: recentArtists,
  open: openRecent,
  play: playRecent,
} = useSpotifyRecent();
const { query: playlists, items: allPlaylists, error: playlistsError } = useSpotifyPlaylists();
const { query: mixes, items: privateMixes } = useSpotifyMadeForYou();
const settings = useQuery({
  queryKey: ['spotify-settings'],
  queryFn: api.spotifySettings,
  staleTime: Infinity,
});
const { query: savedAlbums, items: albums, error: albumsError } = useSpotifySavedAlbums();
const {
  query: topArtists,
  items: artists,
  error: artistsError,
  reconnect: artistsReconnect,
} = useSpotifyTopArtists();

const playable = useSpotifyPlayable();

const madeForYou = computed(() =>
  privateMixes.value.length ? privateMixes.value : allPlaylists.value.filter((p) => p.spotifyOwned),
);
const yourPlaylists = computed(() => allPlaylists.value.filter((p) => !p.spotifyOwned));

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
      topArtists.isPending.value ||
      (!!settings.data.value?.privateHome && mixes.isPending.value)),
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

function playContext(uri: string) {
  if (!playable.value) return;
  void playback.playContext(uri);
}
const more = useShowMore();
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
      :has-more="recent.hasNextPage.value"
      :loading-more="recent.isFetchingNextPage.value"
      @more="more(recent)"
    >
      <SpotifyAlbumCard
        v-for="(e, i) in recentEntries"
        :key="`${i}-${e.context?.uri ?? e.track.uri}`"
        :album="recentCard(e)"
        :subtitle="recentSubtitle(e)"
        :artists="recentArtists(e)"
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
        subtitle=""
        :artists="{ names: a.artists ?? [], uris: a.artistUris }"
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
