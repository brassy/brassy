<script setup lang="ts">
import { ArrowLeft, Disc3, Play, User } from '@lucide/vue';
import { useInfiniteQuery, useQuery } from '@tanstack/vue-query';
import { computed } from 'vue';
import { api } from '@/api/client';
import type { SpotifyAlbumSummary, SpotifyBrowseTarget } from '@/api/types';
import LoadingSpinner from '@/components/common/LoadingSpinner.vue';
import { formatDuration } from '@/lib/format';
import { useSpotifyStore } from '@/stores/spotify';
import { useToastsStore } from '@/stores/toasts';

// An album's tracks or an artist's albums, opened from a Spotify search result. An album's row
// plays inside the album; Play starts the album or the artist from its start. Spotify lists no
// tracks of an artist, so an artist shows its albums.
const props = defineProps<{ target: SpotifyBrowseTarget }>();
const emit = defineEmits<{ back: []; open: [target: SpotifyBrowseTarget] }>();

const spotify = useSpotifyStore();
const toasts = useToastsStore();
const connected = computed(() => !!spotify.account?.connected);
const isAlbum = computed(() => props.target.type === 'album');

const album = useQuery({
  queryKey: computed(() => ['spotify-context', props.target.uri]),
  queryFn: () => api.spotifyContext(props.target.uri),
  enabled: computed(() => isAlbum.value && connected.value),
  staleTime: 5 * 60_000,
});
const artistId = computed(() => props.target.uri.split(':').pop() ?? '');
const albums = useInfiniteQuery({
  queryKey: computed(() => ['spotify-artist-albums', props.target.uri]),
  queryFn: ({ pageParam }) => api.spotifyArtistAlbums(artistId.value, pageParam),
  initialPageParam: 0,
  getNextPageParam: (last) => (last.hasMore ? last.next : undefined),
  enabled: computed(() => !isAlbum.value && connected.value),
  staleTime: 5 * 60_000,
});

const tracks = computed(() =>
  (album.data.value?.tracks ?? []).map((t) => ({ ...t, artists: t.artists ?? [] })),
);
const albumList = computed(() =>
  (albums.data.value?.pages ?? [])
    .flatMap((p) => p.items)
    .map((a) => ({ ...a, artists: a.artists ?? [] })),
);
const query = computed(() => (isAlbum.value ? album : albums));
const failure = computed(() => {
  // A failed next page keeps the albums already listed and toasts instead.
  const e = connected.value && !albumList.value.length ? query.value.error.value : null;
  if (!e) return '';
  return (
    e.message ||
    (isAlbum.value ? "Spotify didn't send the album." : "Spotify didn't send the albums.")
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
  spotify.playInContext(props.target.uri, trackUri).catch(fail);
}
function playAll() {
  if (!playable.value) return;
  spotify.playContext(props.target.uri).catch(fail);
}

function openAlbum(a: SpotifyAlbumSummary) {
  emit('open', {
    type: 'album',
    uri: a.uri,
    name: a.name,
    coverUrl: a.coverUrl,
    artists: a.artists ?? [],
  });
}

async function showMore() {
  const r = await albums.fetchNextPage();
  if (r.isError) fail(r.error);
}

const albumLabels: Record<string, string> = { single: 'Single', compilation: 'Compilation' };
</script>

<template>
  <section :aria-label="target.name" data-testid="spotify-browse">
    <button type="button" class="btn" data-testid="spotify-browse-back" @click="emit('back')">
      <ArrowLeft class="h-4 w-4" aria-hidden="true" /> Back
    </button>

    <header class="mt-4 flex items-center gap-4">
      <div
        class="flex h-24 w-24 shrink-0 items-center justify-center overflow-hidden bg-zinc-200 text-zinc-400 dark:bg-zinc-800"
        :class="isAlbum ? 'rounded-lg' : 'rounded-full'"
      >
        <img
          v-if="target.coverUrl"
          :src="target.coverUrl"
          alt=""
          class="h-full w-full object-cover"
          referrerpolicy="no-referrer"
        />
        <Disc3 v-else-if="isAlbum" class="h-1/3 w-1/3" aria-hidden="true" />
        <User v-else class="h-1/3 w-1/3" aria-hidden="true" />
      </div>
      <div class="min-w-0">
        <p class="text-xs font-semibold tracking-wider text-zinc-500 uppercase">
          {{ isAlbum ? 'Album' : 'Artist' }}
        </p>
        <h2 class="truncate text-xl font-bold" :title="target.name">{{ target.name }}</h2>
        <p v-if="target.artists?.length" class="truncate text-sm text-zinc-500">
          {{ target.artists.join(', ') }}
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
      <template v-else-if="isAlbum">
        <p v-if="!tracks.length" class="text-sm text-zinc-500">
          Spotify lists no tracks for this album.
        </p>
        <ol v-else>
          <li
            v-for="(t, i) in tracks"
            :key="`${i}-${t.uri}`"
            class="flex items-center gap-3 rounded-lg px-2 py-1.5"
            :class="{ 'cursor-pointer hover:bg-zinc-500/10': playable }"
            :role="playable ? 'button' : undefined"
            :tabindex="playable ? 0 : undefined"
            :aria-label="playable ? `Play ${t.name}` : undefined"
            data-testid="spotify-browse-track"
            @click="playRow(t.linkedFrom || t.uri)"
            @keydown.enter="playRow(t.linkedFrom || t.uri)"
          >
            <span class="w-8 shrink-0 text-right text-sm text-zinc-500 tabular-nums">{{
              i + 1
            }}</span>
            <div class="min-w-0 flex-1">
              <p class="truncate text-sm">{{ t.name }}</p>
              <p class="truncate text-xs text-zinc-500">{{ t.artists.join(', ') }}</p>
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
        <ul v-else class="grid grid-cols-[repeat(auto-fill,minmax(9rem,1fr))] gap-4">
          <li
            v-for="(a, i) in albumList"
            :key="`${i}-${a.uri}`"
            class="cursor-pointer"
            role="button"
            tabindex="0"
            :aria-label="`Open ${a.name}`"
            data-testid="spotify-browse-album"
            @click="openAlbum(a)"
            @keydown.enter="openAlbum(a)"
          >
            <div class="aspect-square overflow-hidden rounded-lg bg-zinc-200 dark:bg-zinc-800">
              <img
                v-if="a.coverUrl"
                :src="a.coverUrl"
                alt=""
                class="h-full w-full object-cover"
                referrerpolicy="no-referrer"
              />
              <div v-else class="flex h-full w-full items-center justify-center text-zinc-400">
                <Disc3 class="h-1/3 w-1/3" aria-hidden="true" />
              </div>
            </div>
            <p class="mt-2 truncate text-sm font-medium" :title="a.name">{{ a.name }}</p>
            <p class="truncate text-xs text-zinc-500">
              {{ a.year
              }}<template v-if="albumLabels[a.type]"
                ><template v-if="a.year"> · </template>{{ albumLabels[a.type] }}</template
              >
            </p>
          </li>
        </ul>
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
