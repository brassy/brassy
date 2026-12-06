<script setup lang="ts">
import { AudioLines, Disc3, Heart, ListMusic, Play, User } from '@lucide/vue';
import { useInfiniteQuery, useQuery } from '@tanstack/vue-query';
import { computed } from 'vue';
import { api } from '@/api/client';
import type { SpotifyAlbumSummary, SpotifyBrowseTarget } from '@/api/types';
import LoadingSpinner from '@/components/common/LoadingSpinner.vue';
import SpotifyAlbumCard from '@/components/spotify/SpotifyAlbumCard.vue';
import { formatDuration } from '@/lib/format';
import { findPlaying } from '@/lib/spotifyTrack';
import { useSpotifyStore } from '@/stores/spotify';
import { useSpotifyPlayback } from '@/composables/useSpotifyPlayback';
import { useSpotifyBrowse } from '@/composables/useSpotifyBrowse';
import { useToastsStore } from '@/stores/toasts';
import SpotifyAllowAccess from '@/components/spotify/SpotifyAllowAccess.vue';
import SpotifyArtists from '@/components/spotify/SpotifyArtists.vue';

// The tracks of an album, playlist or Liked Songs, or an artist's albums, opened from a Spotify
// search result or the home. A track row plays inside its list; Play starts the list or the artist
// from its start. Spotify lists no tracks of an artist, so an artist shows its albums. The Back
// button is in the search row above.
const props = defineProps<{ target: SpotifyBrowseTarget }>();
const { openAlbum } = useSpotifyBrowse();

const spotify = useSpotifyStore();
const toasts = useToastsStore();
const playback = useSpotifyPlayback();
const connected = computed(() => !!spotify.account?.connected);
const isList = computed(() => props.target.type !== 'artist');
const isAlbum = computed(() => props.target.type === 'album');
const kindLabels = {
  album: 'Album',
  playlist: 'Playlist',
  collection: 'Liked Songs',
  artist: 'Artist',
};

// An artist opened from a name carries no image; its context answers with one.
const needsCover = computed(() => !isList.value && !props.target.coverUrl);
const list = useQuery({
  queryKey: computed(() => ['spotify-context', props.target.uri]),
  queryFn: () => api.spotifyContext(props.target.uri),
  enabled: computed(() => (isList.value || needsCover.value) && connected.value),
  staleTime: 5 * 60_000,
});
const artistId = computed(() => props.target.uri.split(':').pop() ?? '');
const albums = useInfiniteQuery({
  queryKey: computed(() => ['spotify-artist-albums', props.target.uri]),
  queryFn: ({ pageParam }) => api.spotifyArtistAlbums(artistId.value, pageParam),
  initialPageParam: 0,
  getNextPageParam: (last) => (last.hasMore ? last.next : undefined),
  enabled: computed(() => !isList.value && connected.value),
  staleTime: 5 * 60_000,
});

const tracks = computed(() =>
  (list.data.value?.tracks ?? []).map((t) => ({ ...t, artists: t.artists ?? [] })),
);
const playingIndex = computed(() => findPlaying(tracks.value, spotify.nowPlaying?.track));
const albumList = computed(() =>
  (albums.data.value?.pages ?? [])
    .flatMap((p) => p.items)
    .map((a) => ({ ...a, artists: a.artists ?? [] })),
);
const query = computed(() => (isList.value ? list : albums));
// An artist opened from a name carries a stand-in name; its context has the real one.
const name = computed(() => (isList.value ? '' : list.data.value?.name) || props.target.name);
const coverUrl = computed(() => props.target.coverUrl || list.data.value?.coverUrl || '');
const unavailable = computed(() => list.data.value?.unavailable ?? '');
const failure = computed(() => {
  // A failed next page keeps the albums already listed and toasts instead.
  const e = connected.value && !albumList.value.length ? query.value.error.value : null;
  if (!e) return '';
  return (
    e.message ||
    (isList.value ? "Spotify didn't send the tracks." : "Spotify didn't send the albums.")
  );
});
const pending = computed(() => connected.value && query.value.isPending.value);

// Plays through the account, on a device that takes commands: with no account playback, the
// start device, which is the Soloist unless another was picked.
const playable = computed(
  () =>
    connected.value &&
    !(spotify.accountIdle && !spotify.startDevice) &&
    !spotify.nowPlaying?.restricted,
);

const fail = (e: unknown) => toasts.push(e instanceof Error ? e.message : String(e), 'error');
function playRow(trackUri: string) {
  if (!playable.value) return;
  void playback.playInContext(props.target.uri, trackUri);
}
function playContext(uri: string) {
  if (!playable.value) return;
  void playback.playContext(uri);
}
const playAll = () => playContext(props.target.uri);

async function showMore() {
  const r = await albums.fetchNextPage();
  if (r.isError) fail(r.error);
}

const albumLabels: Record<string, string> = { single: 'Single', compilation: 'Compilation' };
const albumSubtitle = (a: SpotifyAlbumSummary) =>
  [a.year, albumLabels[a.type]].filter(Boolean).join(' · ');
</script>

<template>
  <section :aria-label="name" data-testid="spotify-browse">
    <header class="flex items-center gap-4">
      <div
        class="flex h-24 w-24 shrink-0 items-center justify-center overflow-hidden bg-zinc-200 text-zinc-400 dark:bg-zinc-800"
        :class="isList ? 'rounded-lg' : 'rounded-full'"
      >
        <img
          v-if="coverUrl"
          :src="coverUrl"
          alt=""
          class="h-full w-full object-cover"
          referrerpolicy="no-referrer"
        />
        <Disc3 v-else-if="isAlbum" class="h-1/3 w-1/3" aria-hidden="true" />
        <Heart v-else-if="target.type === 'collection'" class="h-1/3 w-1/3" aria-hidden="true" />
        <ListMusic v-else-if="isList" class="h-1/3 w-1/3" aria-hidden="true" />
        <User v-else class="h-1/3 w-1/3" aria-hidden="true" />
      </div>
      <div class="min-w-0">
        <p class="text-xs font-semibold tracking-wider text-zinc-500 uppercase">
          {{ kindLabels[target.type] }}
        </p>
        <h2 class="truncate text-xl font-bold" :title="name">{{ name }}</h2>
        <p v-if="target.artists?.length" class="truncate text-sm text-zinc-500">
          <SpotifyArtists :names="target.artists" :uris="target.artistUris" />
        </p>
        <button
          v-if="playable"
          type="button"
          class="btn mt-2"
          data-testid="spotify-browse-play"
          @click="playAll"
        >
          <Play class="h-4 w-4" aria-hidden="true" /> Play
        </button>
      </div>
    </header>

    <div class="mt-6">
      <LoadingSpinner v-if="pending" />
      <p v-else-if="failure" class="text-sm text-red-500" role="alert">{{ failure }}</p>
      <template v-else-if="isList">
        <SpotifyAllowAccess v-if="unavailable === 'reconnect'" class="mb-3" />
        <p v-else-if="unavailable === 'restricted'" class="text-sm text-zinc-500">
          Spotify doesn't share this list's tracks with apps.
        </p>
        <p v-else-if="!tracks.length" class="text-sm text-zinc-500">
          Spotify lists no tracks for this {{ isAlbum ? 'album' : 'list' }}.
        </p>
        <ol v-else>
          <li
            v-for="(t, i) in tracks"
            :key="`${i}-${t.uri}`"
            class="flex items-center gap-3 rounded-lg px-2 py-1.5"
            :class="{
              'text-accent': i === playingIndex,
              'cursor-pointer hover:bg-zinc-500/10': playable,
            }"
            :aria-current="i === playingIndex ? 'true' : undefined"
            :role="playable ? 'button' : undefined"
            :tabindex="playable ? 0 : undefined"
            :aria-label="playable ? `Play ${t.name}` : undefined"
            data-testid="spotify-browse-track"
            @click="playRow(t.linkedFrom || t.uri)"
            @keydown.enter="playRow(t.linkedFrom || t.uri)"
          >
            <span class="w-8 shrink-0 text-right text-sm text-zinc-500 tabular-nums">
              <AudioLines
                v-if="i === playingIndex"
                class="ml-auto h-4 w-4 text-accent"
                aria-hidden="true"
              />
              <template v-else>{{ i + 1 }}</template>
            </span>
            <div class="min-w-0 flex-1">
              <p class="truncate text-sm">{{ t.name }}</p>
              <p class="truncate text-xs text-zinc-500">
                <SpotifyArtists :names="t.artists" :uris="t.artistUris" />
              </p>
            </div>
            <span class="text-sm text-zinc-500 tabular-nums">{{
              formatDuration(t.durationMs)
            }}</span>
          </li>
        </ol>
      </template>
      <template v-else>
        <p v-if="!albumList.length" class="text-sm text-zinc-500">
          Spotify lists no albums for this artist.
        </p>
        <div v-else class="grid grid-cols-[repeat(auto-fill,minmax(9rem,1fr))] gap-4">
          <SpotifyAlbumCard
            v-for="(a, i) in albumList"
            :key="`${i}-${a.uri}`"
            :album="a"
            :subtitle="albumSubtitle(a)"
            :playable="playable"
            :uri="a.uri"
            data-testid="spotify-browse-album"
            @open="openAlbum(a)"
            @play="playContext(a.uri)"
          />
        </div>
        <button
          v-if="albums.hasNextPage.value"
          type="button"
          class="btn mt-3"
          :disabled="albums.isFetchingNextPage.value"
          @click="showMore"
        >
          Show more albums
        </button>
      </template>
    </div>
  </section>
</template>

<style scoped>
@reference '../../styles/main.css';
.btn {
  @apply inline-flex items-center gap-1.5 rounded-full border border-zinc-300 px-4 py-1.5 text-sm hover:bg-zinc-500/10 disabled:opacity-50 dark:border-zinc-700;
}
</style>
