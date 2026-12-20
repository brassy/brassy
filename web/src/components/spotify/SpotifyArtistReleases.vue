<script setup lang="ts">
import { useInfiniteQuery } from '@tanstack/vue-query';
import { computed } from 'vue';
import { api } from '@/api/client';
import type { SpotifyAlbumSummary, SpotifyReleaseGroup } from '@/api/types';
import LoadingSpinner from '@/components/common/LoadingSpinner.vue';
import SpotifyAlbumCard from '@/components/spotify/SpotifyAlbumCard.vue';
import { useSpotifyBrowse } from '@/composables/useSpotifyBrowse';
import { useSpotifyPlayback } from '@/composables/useSpotifyPlayback';
import { contextUri } from '@/stores/spotify';
import { useToastsStore } from '@/stores/toasts';

// An artist's releases on SpotifyDetail, a grid per group: albums, singles and EPs, compilations,
// and the releases it appears on. uri is the artist's, name its name.
const props = defineProps<{ uri: string; name: string; canPlay: boolean }>();
const toasts = useToastsStore();
const playback = useSpotifyPlayback();
const { openAlbum } = useSpotifyBrowse();
const fail = (e: unknown) => toasts.push(e instanceof Error ? e.message : String(e), 'error');

const artistId = computed(() => contextUri(props.uri).split(':').pop() ?? '');
// Each group has its own pages: Spotify sends a group only after the whole group before it, so
// one list would bury the singles behind the albums.
function releases(group: SpotifyReleaseGroup) {
  const query = useInfiniteQuery({
    queryKey: computed(() => ['spotify-artist-albums', contextUri(props.uri), group]),
    queryFn: ({ pageParam }) => api.spotifyArtistAlbums(artistId.value, group, pageParam),
    initialPageParam: 0,
    getNextPageParam: (last) => (last.hasMore ? last.next : undefined),
    enabled: computed(() => !!artistId.value),
    staleTime: 5 * 60_000,
  });
  const list = computed(() =>
    (query.data.value?.pages ?? [])
      .flatMap((p) => p.items)
      .map((a) => ({ ...a, artists: a.artists ?? [] })),
  );
  async function more() {
    const r = await query.fetchNextPage();
    if (r.isError) fail(r.error);
  }
  return { group, query, list, more };
}
const releaseLists = [
  { title: 'Albums', moreLabel: 'Show more albums', ...releases('album') },
  { title: 'Singles and EPs', moreLabel: 'Show more singles', ...releases('single') },
  { title: 'Compilations', moreLabel: 'Show more compilations', ...releases('compilation') },
  { title: 'Appears on', moreLabel: 'Show more appearances', ...releases('appears_on') },
];
const pending = computed(() => releaseLists.some((r) => r.query.isPending.value));
const empty = computed(() => releaseLists.every((r) => !r.list.value.length));
const failure = computed(() => {
  // A failed next page keeps the albums already listed and toasts instead.
  if (!empty.value) return '';
  const e = releaseLists.find((r) => r.query.error.value)?.query.error.value;
  return e ? e.message || "Spotify didn't send the albums." : '';
});

// Spotify types an EP as a single, so the singles list labels neither.
const subtitle = (a: SpotifyAlbumSummary, group: SpotifyReleaseGroup) =>
  [a.year, a.type === 'compilation' && group !== 'compilation' ? 'Compilation' : '']
    .filter(Boolean)
    .join(' · ');
// A release the artist appears on is someone else's, so its card names whose.
const artists = (a: SpotifyAlbumSummary, group: SpotifyReleaseGroup) =>
  group === 'appears_on' ? { names: a.artists ?? [], uris: a.artistUris } : undefined;

function play(uri: string) {
  if (props.canPlay) void playback.playContext(uri);
}
</script>

<template>
  <div data-testid="spotify-detail-albums">
    <LoadingSpinner v-if="pending" />
    <p v-else-if="failure" class="text-sm text-red-500" role="alert">{{ failure }}</p>
    <p v-else-if="empty" class="text-sm text-zinc-500">Spotify lists no albums for this artist.</p>
    <template v-for="r in releaseLists" v-else :key="r.group">
      <section
        v-if="r.list.value.length"
        class="mt-8 first:mt-0"
        :aria-label="r.title"
        :data-testid="`spotify-detail-group-${r.group}`"
      >
        <h3 class="mb-3 text-lg font-semibold">{{ r.title }}</h3>
        <div class="grid grid-cols-[repeat(auto-fill,minmax(9rem,1fr))] gap-4">
          <SpotifyAlbumCard
            v-for="(a, i) in r.list.value"
            :key="`${i}-${a.uri}`"
            :album="a"
            :subtitle="subtitle(a, r.group)"
            :artists="artists(a, r.group)"
            :library-artist="a.artists?.[0] ?? name"
            :playable="canPlay"
            :uri="a.uri"
            data-testid="spotify-detail-album"
            @open="openAlbum(a)"
            @play="play(a.uri)"
          />
        </div>
        <button
          v-if="r.query.hasNextPage.value"
          type="button"
          class="btn-outline mt-3"
          data-testid="spotify-detail-more"
          :disabled="r.query.isFetchingNextPage.value"
          @click="r.more"
        >
          {{ r.moreLabel }}
        </button>
      </section>
    </template>
  </div>
</template>
