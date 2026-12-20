<script setup lang="ts">
import { computed } from 'vue';
import type { SpotifyBrowseTarget } from '@/api/types';
import LoadingSpinner from '@/components/common/LoadingSpinner.vue';
import SpotifyAlbumCard from '@/components/spotify/SpotifyAlbumCard.vue';
import SpotifyDetail from '@/components/spotify/SpotifyDetail.vue';
import SpotifyHomeSection from '@/components/spotify/SpotifyHomeSection.vue';
import { useSpotifyBrowse } from '@/composables/useSpotifyBrowse';
import { useSpotifyPlayback } from '@/composables/useSpotifyPlayback';
import {
  useShowMore,
  useSpotifyFollowedArtists,
  useSpotifyPlayable,
  useSpotifyPlaylists,
  useSpotifySavedAlbums,
  useSpotifySavedShows,
  useSpotifyTopArtists,
} from '@/composables/useSpotifyRows';
import type { SpotifySection } from '@/lib/spotifySections';
import { useSpotifyStore } from '@/stores/spotify';

// A section of the Spotify page other than the home: all the account's playlists, its saved
// albums, its top and followed artists, its saved shows, or Liked Songs. The grids read the home's queries, so a
// page the home already fetched shows at once; the followed artists have a query of their own,
// which only this page makes. A section is a destination, so an empty list says so rather than
// leaving the page blank. Only the queries of the shown section are made.
const props = defineProps<{ section: Exclude<SpotifySection, ''> }>();
const spotify = useSpotifyStore();
const playback = useSpotifyPlayback();
const { openAlbum, openArtist, openContext, openShow } = useSpotifyBrowse();
const playable = useSpotifyPlayable();
const more = useShowMore();

const playlists = props.section === 'playlists' ? useSpotifyPlaylists() : undefined;
const albums = props.section === 'albums' ? useSpotifySavedAlbums() : undefined;
const artists = props.section === 'artists' ? useSpotifyTopArtists() : undefined;
const following = props.section === 'artists' ? useSpotifyFollowedArtists() : undefined;
const shows = props.section === 'podcasts' ? useSpotifySavedShows() : undefined;

const madeForYou = computed(() => (playlists?.items.value ?? []).filter((p) => p.spotifyOwned));
const yourPlaylists = computed(() => (playlists?.items.value ?? []).filter((p) => !p.spotifyOwned));
const pending = computed(
  () =>
    !!(
      playlists?.query.isPending.value ||
      albums?.query.isPending.value ||
      artists?.query.isPending.value ||
      shows?.query.isPending.value
    ),
);

// The URI is the account's: until the state names the account, there is none to ask for.
const accountId = computed(() => spotify.account?.id ?? '');
const liked = computed<SpotifyBrowseTarget>(() => ({
  type: 'collection',
  uri: `spotify:user:${accountId.value}:collection`,
  name: 'Liked Songs',
  coverUrl: '',
}));

function playContext(uri: string) {
  if (!playable.value) return;
  void playback.playContext(uri);
}
</script>

<template>
  <div class="space-y-8" :data-testid="`spotify-section-${section}`">
    <template v-if="section === 'liked'">
      <LoadingSpinner v-if="!accountId" />
      <SpotifyDetail v-else :key="liked.uri" :target="liked" />
    </template>
    <LoadingSpinner v-else-if="pending" />
    <template v-else-if="playlists">
      <SpotifyHomeSection v-if="madeForYou.length" id="section-made" title="Made for you">
        <SpotifyAlbumCard
          v-for="p in madeForYou"
          :key="p.uri"
          :album="p"
          :subtitle="p.owner"
          :playable="playable"
          :uri="p.uri"
          data-testid="spotify-section-card"
          @open="openContext(p.uri, 'playlist', p.name, p.coverUrl)"
          @play="playContext(p.uri)"
        />
      </SpotifyHomeSection>
      <SpotifyHomeSection
        id="section-playlists"
        title="Playlists"
        :error="playlists.error.value"
        :empty="
          !yourPlaylists.length && !playlists.query.hasNextPage.value
            ? 'You have no playlists.'
            : ''
        "
        :has-more="playlists.query.hasNextPage.value"
        :loading-more="playlists.query.isFetchingNextPage.value"
        @more="more(playlists.query)"
      >
        <SpotifyAlbumCard
          v-for="p in yourPlaylists"
          :key="p.uri"
          :album="p"
          :subtitle="p.owner"
          :playable="playable"
          :uri="p.uri"
          data-testid="spotify-section-card"
          @open="openContext(p.uri, 'playlist', p.name, p.coverUrl)"
          @play="playContext(p.uri)"
        />
      </SpotifyHomeSection>
    </template>
    <SpotifyHomeSection
      v-else-if="albums"
      id="section-albums"
      title="Albums"
      :error="albums.error.value"
      :empty="albums.items.value.length ? '' : 'You have no saved albums.'"
      :has-more="albums.query.hasNextPage.value"
      :loading-more="albums.query.isFetchingNextPage.value"
      @more="more(albums.query)"
    >
      <SpotifyAlbumCard
        v-for="(a, i) in albums.items.value"
        :key="`${i}-${a.uri}`"
        :album="a"
        subtitle=""
        :artists="{ names: a.artists ?? [], uris: a.artistUris }"
        :library-artist="a.artists?.[0]"
        :playable="playable"
        :uri="a.uri"
        data-testid="spotify-section-card"
        @open="openAlbum(a)"
        @play="playContext(a.uri)"
      />
    </SpotifyHomeSection>
    <SpotifyHomeSection
      v-else-if="shows"
      id="section-podcasts"
      title="Podcasts"
      :error="shows.error.value"
      :empty="shows.items.value.length ? '' : 'You have no saved shows.'"
      :has-more="shows.query.hasNextPage.value"
      :loading-more="shows.query.isFetchingNextPage.value"
      @more="more(shows.query)"
    >
      <SpotifyAlbumCard
        v-for="(s, i) in shows.items.value"
        :key="`${i}-${s.uri}`"
        :album="s"
        subtitle="Show"
        :playable="false"
        data-testid="spotify-section-card"
        @open="openShow(s)"
      />
    </SpotifyHomeSection>
    <template v-else-if="artists && following">
      <SpotifyHomeSection
        id="section-artists"
        title="Top artists"
        :error="artists.error.value"
        :reconnect="artists.reconnect.value"
        :empty="artists.items.value.length ? '' : 'Spotify lists no top artists for you yet.'"
      >
        <SpotifyAlbumCard
          v-for="a in artists.items.value"
          :key="a.uri"
          :album="a"
          subtitle="Artist"
          round
          :playable="playable"
          :uri="a.uri"
          data-testid="spotify-section-card"
          @open="openArtist(a)"
          @play="playContext(a.uri)"
        />
      </SpotifyHomeSection>
      <LoadingSpinner v-if="following.query.isPending.value" />
      <SpotifyHomeSection
        v-else
        id="section-following"
        title="Following"
        :error="following.error.value"
        :reconnect="following.reconnect.value"
        :empty="following.items.value.length ? '' : 'You follow no artists.'"
        :has-more="following.query.hasNextPage.value"
        :loading-more="following.query.isFetchingNextPage.value"
        @more="more(following.query)"
      >
        <SpotifyAlbumCard
          v-for="a in following.items.value"
          :key="a.uri"
          :album="a"
          subtitle="Artist"
          round
          :playable="playable"
          :uri="a.uri"
          data-testid="spotify-section-card"
          @open="openArtist(a)"
          @play="playContext(a.uri)"
        />
      </SpotifyHomeSection>
    </template>
  </div>
</template>
