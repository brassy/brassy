<script setup lang="ts">
import { Disc3, Search, User } from '@lucide/vue';
import { useQuery } from '@tanstack/vue-query';
import { computed, onBeforeUnmount, reactive, ref, watch } from 'vue';
import { api } from '@/api/client';
import type {
  SpotifyAlbumSummary,
  SpotifyBrowseTarget,
  SpotifyArtistSummary,
  SpotifySearchType,
  SpotifyTrack,
} from '@/api/types';
import LoadingSpinner from '@/components/common/LoadingSpinner.vue';
import SpotifyBrowse from '@/components/spotify/SpotifyBrowse.vue';
import { formatDuration } from '@/lib/format';
import { useSpotifyStore } from '@/stores/spotify';
import { useToastsStore } from '@/stores/toasts';

// Searches Spotify for songs, albums and artists. A song plays alone on the output the page plays
// on; each section fetches its next page on its own; an album or artist opens in place of the
// results, and Back returns to them.
const spotify = useSpotifyStore();
const toasts = useToastsStore();
const connected = computed(() => !!spotify.account?.connected);

const debounceMs = 300;
const text = ref('');
const term = ref('');
let timer: ReturnType<typeof setTimeout> | undefined;
watch(text, (v) => {
  clearTimeout(timer);
  timer = setTimeout(() => (term.value = v.trim()), debounceMs);
});
onBeforeUnmount(() => clearTimeout(timer));

const q = useQuery({
  queryKey: computed(() => ['spotify-search', term.value]),
  queryFn: () => api.spotifySearch(term.value),
  enabled: computed(() => !!term.value && connected.value),
  staleTime: 5 * 60_000,
  placeholderData: (prev) => prev,
});
const data = computed(() => (term.value && connected.value ? q.data.value : undefined));

type Section = 'tracks' | 'albums' | 'artists';
const sectionType: Record<Section, SpotifySearchType> = {
  tracks: 'track',
  albums: 'album',
  artists: 'artist',
};

/** The pages "Show more" fetched after the first, for the term they were fetched for. */
function emptyMore() {
  return {
    term: '',
    tracks: [] as SpotifyTrack[],
    albums: [] as SpotifyAlbumSummary[],
    artists: [] as SpotifyArtistSummary[],
    next: {} as Partial<Record<Section, number>>,
    hasMore: {} as Partial<Record<Section, boolean>>,
  };
}
const more = reactive(emptyMore());
const loadingMore = reactive<Record<Section, boolean>>({
  tracks: false,
  albums: false,
  artists: false,
});
const fetchedFor = computed(() => (more.term === term.value ? more : emptyMore()));

function list<S extends Section>(s: S) {
  const first = data.value?.[s]?.items ?? [];
  return [...first, ...fetchedFor.value[s]] as (typeof more)[S];
}
const tracks = computed(() => list('tracks').map((t) => ({ ...t, artists: t.artists ?? [] })));
const albums = computed(() => list('albums').map((a) => ({ ...a, artists: a.artists ?? [] })));
const artists = computed(() => list('artists'));
// The previous term's results, shown while the new term's load, offer no more.
const hasMore = (s: Section) =>
  !q.isPlaceholderData.value && (fetchedFor.value.hasMore[s] ?? !!data.value?.[s]?.hasMore);

async function showMore(s: Section) {
  const forTerm = term.value;
  const offset = fetchedFor.value.next[s] ?? data.value?.[s]?.next;
  if (offset === undefined) return;
  loadingMore[s] = true;
  try {
    const page = (await api.spotifySearch(forTerm, [sectionType[s]], offset))[s];
    if (term.value !== forTerm) return;
    if (more.term !== forTerm) Object.assign(more, emptyMore(), { term: forTerm });
    (more[s] as unknown[]).push(...(page?.items ?? []));
    more.next[s] = page?.next ?? offset;
    more.hasMore[s] = !!page?.hasMore;
  } catch (e) {
    toasts.push(e instanceof Error ? e.message : String(e), 'error');
  } finally {
    loadingMore[s] = false;
  }
}

const nothing = computed(
  () => !!data.value && !tracks.value.length && !albums.value.length && !artists.value.length,
);
const failure = computed(() => {
  const e = term.value && connected.value ? q.error.value : null;
  return e ? e.message || "Spotify didn't send the search results." : '';
});
const pending = computed(() => !!term.value && connected.value && q.isPending.value);

// A song plays through the account, on a device that takes commands: with no account playback,
// the start device, which is the Soloist unless another was picked.
const playable = computed(
  () =>
    connected.value &&
    !(spotify.accountIdle && !spotify.startDevice) &&
    !spotify.nowPlaying?.restricted,
);

function play(uri: string) {
  if (!playable.value) return;
  spotify
    .playTrack(uri)
    .catch((e) => toasts.push(e instanceof Error ? e.message : String(e), 'error'));
}

/** The albums and artists opened from the results, the last shown; Back pops one. */
const opened = ref<SpotifyBrowseTarget[]>([]);
const current = computed(() => opened.value.at(-1));
const open = (t: SpotifyBrowseTarget) => opened.value.push(t);
const openAlbum = (a: SpotifyAlbumSummary) =>
  open({ type: 'album', uri: a.uri, name: a.name, coverUrl: a.coverUrl, artists: a.artists ?? [] });
const openArtist = (a: SpotifyArtistSummary) =>
  open({ type: 'artist', uri: a.uri, name: a.name, coverUrl: a.coverUrl });
// A new term shows its results, not the album or artist opened from the last one.
watch(term, () => (opened.value = []));

const albumLabels: Record<string, string> = { single: 'Single', compilation: 'Compilation' };
</script>

<template>
  <section aria-label="Search Spotify" data-testid="spotify-search">
    <label class="relative block max-w-md">
      <span class="sr-only">Search Spotify</span>
      <Search
        class="pointer-events-none absolute top-1/2 left-3 h-4 w-4 -translate-y-1/2 text-zinc-400"
        aria-hidden="true"
      />
      <input
        v-model="text"
        type="search"
        placeholder="Search Spotify"
        autocomplete="off"
        class="w-full rounded-full border border-zinc-300 bg-transparent py-1.5 pr-3 pl-9 text-sm placeholder:text-zinc-400 dark:border-zinc-700"
      />
    </label>

    <SpotifyBrowse
      v-if="current && term"
      :key="current.uri"
      class="mt-6"
      :target="current"
      @back="opened.pop()"
      @open="open"
    />
    <div v-else-if="term" class="mt-6 space-y-8">
      <LoadingSpinner v-if="pending" />
      <p v-else-if="failure" class="text-sm text-red-500" role="alert">{{ failure }}</p>
      <p v-else-if="nothing" class="text-sm text-zinc-500" data-testid="spotify-search-empty">
        Nothing on Spotify matches “{{ term }}”.
      </p>
      <template v-else-if="data">
        <section v-if="tracks.length" aria-labelledby="spotify-search-songs">
          <h2 id="spotify-search-songs" class="mb-3 text-lg font-semibold">Songs</h2>
          <ol>
            <li
              v-for="(t, i) in tracks"
              :key="`${i}-${t.uri}`"
              class="flex items-center gap-3 rounded-lg px-2 py-1.5"
              :class="{ 'cursor-pointer hover:bg-zinc-500/10': playable }"
              :role="playable ? 'button' : undefined"
              :tabindex="playable ? 0 : undefined"
              :aria-label="playable ? `Play ${t.name}` : undefined"
              data-testid="spotify-search-track"
              @click="play(t.uri)"
              @keydown.enter="play(t.uri)"
            >
              <div class="h-10 w-10 shrink-0 overflow-hidden rounded bg-zinc-200 dark:bg-zinc-800">
                <img
                  v-if="t.coverUrl"
                  :src="t.coverUrl"
                  alt=""
                  class="h-full w-full object-cover"
                  referrerpolicy="no-referrer"
                />
              </div>
              <div class="min-w-0 flex-1">
                <p class="truncate text-sm">{{ t.name }}</p>
                <p class="truncate text-xs text-zinc-500">
                  {{ t.artists.join(', ') }}<template v-if="t.album"> · {{ t.album }}</template>
                </p>
              </div>
              <span class="text-sm text-zinc-500 tabular-nums">{{
                formatDuration(t.durationMs)
              }}</span>
            </li>
          </ol>
          <button
            v-if="hasMore('tracks')"
            type="button"
            class="more"
            :disabled="loadingMore.tracks"
            @click="showMore('tracks')"
          >
            Show more songs
          </button>
        </section>

        <section v-if="albums.length" aria-labelledby="spotify-search-albums">
          <h2 id="spotify-search-albums" class="mb-3 text-lg font-semibold">Albums</h2>
          <ul class="grid grid-cols-[repeat(auto-fill,minmax(9rem,1fr))] gap-4">
            <li
              v-for="(a, i) in albums"
              :key="`${i}-${a.uri}`"
              class="cursor-pointer"
              role="button"
              tabindex="0"
              :aria-label="`Open ${a.name}`"
              data-testid="spotify-search-album"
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
                {{ a.artists.join(', ') }}<template v-if="a.year"> · {{ a.year }}</template
                ><template v-if="albumLabels[a.type]"> · {{ albumLabels[a.type] }}</template>
              </p>
            </li>
          </ul>
          <button
            v-if="hasMore('albums')"
            type="button"
            class="more"
            :disabled="loadingMore.albums"
            @click="showMore('albums')"
          >
            Show more albums
          </button>
        </section>

        <section v-if="artists.length" aria-labelledby="spotify-search-artists">
          <h2 id="spotify-search-artists" class="mb-3 text-lg font-semibold">Artists</h2>
          <ul>
            <li
              v-for="(a, i) in artists"
              :key="`${i}-${a.uri}`"
              class="flex cursor-pointer items-center gap-3 rounded-lg px-2 py-1.5 hover:bg-zinc-500/10"
              role="button"
              tabindex="0"
              :aria-label="`Open ${a.name}`"
              data-testid="spotify-search-artist"
              @click="openArtist(a)"
              @keydown.enter="openArtist(a)"
            >
              <div
                class="flex h-10 w-10 shrink-0 items-center justify-center overflow-hidden rounded-full bg-zinc-200 text-zinc-400 dark:bg-zinc-800"
              >
                <img
                  v-if="a.coverUrl"
                  :src="a.coverUrl"
                  alt=""
                  class="h-full w-full object-cover"
                  referrerpolicy="no-referrer"
                />
                <User v-else class="h-5 w-5" aria-hidden="true" />
              </div>
              <p class="min-w-0 flex-1 truncate text-sm">{{ a.name }}</p>
            </li>
          </ul>
          <button
            v-if="hasMore('artists')"
            type="button"
            class="more"
            :disabled="loadingMore.artists"
            @click="showMore('artists')"
          >
            Show more artists
          </button>
        </section>
      </template>
    </div>
  </section>
</template>

<style scoped>
@reference '../../styles/main.css';
.more {
  @apply mt-3 inline-flex items-center rounded-full border border-zinc-300 px-4 py-1.5 text-sm hover:bg-zinc-500/10 disabled:opacity-50 dark:border-zinc-700;
}
</style>
