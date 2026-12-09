<script setup lang="ts">
import { ArrowLeft, AudioLines, House, Search, User, X } from '@lucide/vue';
import { useQuery } from '@tanstack/vue-query';
import { computed, inject, onBeforeUnmount, reactive, ref, useId, watch } from 'vue';
import { routerKey } from 'vue-router';
import { api } from '@/api/client';
import type {
  SpotifyAlbumSummary,
  SpotifyArtistSummary,
  SpotifySearchType,
  SpotifyTrack,
} from '@/api/types';
import LoadingSpinner from '@/components/common/LoadingSpinner.vue';
import SpotifyAlbumCard from '@/components/spotify/SpotifyAlbumCard.vue';
import SpotifyDetail from '@/components/spotify/SpotifyDetail.vue';
import { useSpotifyPlayback } from '@/composables/useSpotifyPlayback';
import { formatDuration } from '@/lib/format';
import { findPlaying } from '@/lib/spotifyTrack';
import { useSpotifyStore } from '@/stores/spotify';
import { useToastsStore } from '@/stores/toasts';
import SpotifyArtists from '@/components/spotify/SpotifyArtists.vue';
import SpotifyRowMenu from '@/components/spotify/SpotifyRowMenu.vue';
import SpotifyAlbumLink from '@/components/spotify/SpotifyAlbumLink.vue';
import { useSpotifyBrowse } from '@/composables/useSpotifyBrowse';
import { useRecentSearches } from '@/composables/useRecentSearches';
import { useSpotifySearch } from '@/composables/useSpotifySearch';

// Searches Spotify for songs, albums and artists. A song plays alone on the output the page plays
// on; each section fetches its next page on its own; an album or artist opens in place of the
// results, and Back returns to them. While they show, the page hides what plays; the player bar's
// track closes them, and typing or focusing the box shows them again.
const spotify = useSpotifyStore();
const toasts = useToastsStore();
const playback = useSpotifyPlayback();
const connected = computed(() => !!spotify.account?.connected);

const debounceMs = 300;
const search = useSpotifySearch();
const { text, term, open } = search;
// Albums and artists opened from the results, or from a name anywhere on the page, show in place
// of the results; Back returns to them.
const {
  current,
  back,
  clear,
  openAlbum: showAlbum,
  openArtist: showArtist,
  reset: resetBrowse,
} = useSpotifyBrowse();
// A term is remembered when Enter runs it or when one of its results is used, never while typing.
const recent = useRecentSearches();
const listId = useId();
const focused = ref(false);
const dismissed = ref(false);
// The option under the arrow keys: -1 for none, the terms in order, then "Clear recent searches".
const active = ref(-1);
const listOpen = computed(
  () => focused.value && !dismissed.value && !text.value && recent.items.value.length > 0,
);
const optionId = (i: number) => `${listId}-${i}`;
let timer: ReturnType<typeof setTimeout> | undefined;
watch(text, (v) => {
  clearTimeout(timer);
  timer = setTimeout(() => (term.value = v.trim()), debounceMs);
  // Escape closes the list, and the webview then empties a search box that holds text: only
  // typing opens it again.
  if (v) dismissed.value = false;
  active.value = -1;
  if (v.trim()) search.show();
  // Emptied before the term caught up: no results or opened page to show.
  else if (!term.value && !current.value) search.close();
});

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
  recent.add(term.value);
  void playback.playTrack(uri);
}

// A new term shows its results, not the album or artist opened from the last one; an empty one
// shows what plays. Typing showed them already, so a term arriving after the player bar closed
// them doesn't show them again.
watch(term, (t) => {
  clear();
  if (!t) search.close();
});
// The term, the opened pages and what shows stay when the page unmounts, so a return to the tab
// finds them. Text typed within the debounce becomes the term, so it doesn't return over the old
// term's results.
onBeforeUnmount(() => {
  clearTimeout(timer);
  const t = text.value.trim();
  if (t === term.value) return;
  term.value = t;
  if (!t && !current.value) search.close();
});

function onFocus() {
  focused.value = true;
  dismissed.value = false;
  active.value = -1;
  if (term.value || current.value) search.show();
}
function onBlur() {
  focused.value = false;
}

function pickTerm(t: string) {
  clearTimeout(timer);
  text.value = term.value = t;
  search.show();
  recent.add(t);
  dismissed.value = true;
}
function removeRecent(t: string) {
  recent.remove(t);
  active.value = -1;
}
function clearRecent() {
  recent.clear();
  active.value = -1;
}
function onEnter() {
  if (listOpen.value && active.value >= 0) {
    const t = recent.items.value[active.value];
    if (t === undefined) clearRecent();
    else pickTerm(t);
    return;
  }
  const t = text.value.trim();
  if (!t) return;
  clearTimeout(timer);
  term.value = t;
  recent.add(t);
}
function onArrow(step: 1 | -1, e: KeyboardEvent) {
  // With text in the box the list cannot open: leave the arrow to the caret.
  if (text.value || !recent.items.value.length) return;
  e.preventDefault();
  if (!listOpen.value) {
    dismissed.value = false;
    active.value = step === 1 ? 0 : recent.items.value.length - 1;
    return;
  }
  const n = recent.items.value.length + 1;
  active.value = (active.value + step + n) % n;
}
function onEscape() {
  dismissed.value = true;
  active.value = -1;
}
const router = inject(routerKey, null);
/** The home: no term, no opened album or artist, what plays hidden again, and no section. */
function goHome() {
  clearTimeout(timer);
  search.reset();
  resetBrowse();
  void router?.push({ name: 'spotify' });
}
function onBack() {
  back();
  if (!term.value && !current.value) search.close();
}

const playingIndex = computed(() => findPlaying(tracks.value, spotify.nowPlaying?.track));

const albumLabels: Record<string, string> = { single: 'Single', compilation: 'Compilation' };
const albumSubtitle = (a: SpotifyAlbumSummary) =>
  [(a.artists ?? []).join(', '), a.year, albumLabels[a.type]].filter(Boolean).join(' · ');

/** A click on the row outside its links, buttons and menu plays it; those act for themselves. */
function playRow(e: MouseEvent, uri: string) {
  if ((e.target as Element).closest('a, button, [data-row-menu]')) return;
  play(uri);
}

function playAlbum(uri: string) {
  if (!playable.value) return;
  recent.add(term.value);
  void playback.playContext(uri);
}

function openAlbum(a: Parameters<typeof showAlbum>[0]) {
  recent.add(term.value);
  showAlbum(a);
}
function openArtist(a: Parameters<typeof showArtist>[0]) {
  recent.add(term.value);
  showArtist(a);
}
</script>

<template>
  <section aria-label="Search Spotify" data-testid="spotify-search">
    <div class="flex max-w-md items-center gap-2">
      <button
        type="button"
        class="flex h-8 w-8 shrink-0 items-center justify-center rounded-full border border-zinc-300 text-zinc-600 hover:bg-zinc-100 dark:border-zinc-700 dark:text-zinc-300 dark:hover:bg-zinc-800"
        aria-label="Spotify home"
        title="Home"
        data-testid="spotify-home-button"
        @click="goHome"
      >
        <House class="h-4 w-4" aria-hidden="true" />
      </button>
      <button
        v-if="open && current"
        type="button"
        class="inline-flex shrink-0 items-center gap-1.5 rounded-full border border-zinc-300 px-4 py-1.5 text-sm whitespace-nowrap hover:bg-zinc-500/10 dark:border-zinc-700"
        data-testid="spotify-detail-back"
        @click="onBack"
      >
        <ArrowLeft class="h-4 w-4" aria-hidden="true" /> Back
      </button>
      <div class="relative min-w-0 flex-1">
        <label class="relative block">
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
            role="combobox"
            aria-autocomplete="list"
            :aria-expanded="listOpen"
            :aria-controls="listId"
            :aria-activedescendant="listOpen && active >= 0 ? optionId(active) : undefined"
            data-testid="spotify-search-input"
            @focus="onFocus"
            @blur="onBlur"
            @keydown.enter="onEnter"
            @keydown.down="onArrow(1, $event)"
            @keydown.up="onArrow(-1, $event)"
            @keydown.esc="onEscape"
            class="w-full rounded-full border border-zinc-300 bg-transparent py-1.5 pr-3 pl-9 text-sm placeholder:text-zinc-400 dark:border-zinc-700"
          />
        </label>
        <ul
          v-show="listOpen"
          :id="listId"
          role="listbox"
          aria-label="Recent searches"
          class="absolute inset-x-0 top-full z-20 mt-1 max-h-72 overflow-auto rounded-lg border border-zinc-300 bg-white py-1 text-sm shadow-lg dark:border-zinc-700 dark:bg-zinc-900"
          data-testid="spotify-recent-searches"
        >
          <li
            v-for="(t, i) in recent.items.value"
            :id="optionId(i)"
            :key="t"
            role="option"
            :aria-selected="i === active"
            class="flex cursor-pointer items-center gap-2 px-3 py-1.5"
            :class="i === active ? 'bg-zinc-500/15' : 'hover:bg-zinc-500/10'"
            data-testid="spotify-recent-search"
            @mousedown.prevent
            @click="pickTerm(t)"
          >
            <span class="min-w-0 flex-1 truncate">{{ t }}</span>
            <button
              type="button"
              tabindex="-1"
              class="rounded-full p-0.5 text-zinc-400 hover:bg-zinc-500/20 hover:text-zinc-700 dark:hover:text-zinc-200"
              :aria-label="`Remove ${t}`"
              data-testid="spotify-recent-remove"
              @mousedown.prevent
              @click.stop="removeRecent(t)"
            >
              <X class="h-3.5 w-3.5" aria-hidden="true" />
            </button>
          </li>
          <li
            :id="optionId(recent.items.value.length)"
            role="option"
            :aria-selected="active === recent.items.value.length"
            class="cursor-pointer px-3 py-1.5 text-xs text-zinc-500"
            :class="
              active === recent.items.value.length ? 'bg-zinc-500/15' : 'hover:bg-zinc-500/10'
            "
            data-testid="spotify-recent-clear"
            @mousedown.prevent
            @click="clearRecent"
          >
            Clear recent searches
          </li>
        </ul>
      </div>
    </div>

    <SpotifyDetail v-if="open && current" :key="current.uri" class="mt-6" :target="current" />
    <div v-else-if="open && term" class="mt-6 space-y-8">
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
              class="group flex items-center gap-3 rounded-lg px-2 py-1.5"
              :class="{
                'text-accent': i === playingIndex,
                'cursor-pointer hover:bg-zinc-500/10': playable,
              }"
              :aria-current="i === playingIndex ? 'true' : undefined"
              data-testid="spotify-search-track"
              @click="playRow($event, t.uri)"
            >
              <div
                class="relative h-10 w-10 shrink-0 overflow-hidden rounded bg-zinc-200 dark:bg-zinc-800"
              >
                <img
                  v-if="t.coverUrl"
                  :src="t.coverUrl"
                  alt=""
                  class="h-full w-full object-cover"
                  referrerpolicy="no-referrer"
                />
                <div
                  v-if="i === playingIndex"
                  class="absolute inset-0 flex items-center justify-center bg-black/50"
                >
                  <AudioLines class="h-4 w-4 text-white" aria-hidden="true" />
                </div>
              </div>
              <div class="min-w-0 flex-1">
                <button
                  v-if="playable"
                  type="button"
                  class="block w-full truncate text-left text-sm"
                  :aria-label="`Play ${t.name}`"
                  @click="play(t.uri)"
                >
                  {{ t.name }}
                </button>
                <p v-else class="truncate text-sm">{{ t.name }}</p>
                <p class="truncate text-xs text-zinc-500" @click.capture="recent.add(term)">
                  <SpotifyArtists :names="t.artists" :uris="t.artistUris" /><template
                    v-if="t.album"
                  >
                    · <SpotifyAlbumLink :track="t"
                  /></template>
                </p>
              </div>
              <span class="text-sm text-zinc-500 tabular-nums">{{
                formatDuration(t.durationMs)
              }}</span>
              <div class="w-8 shrink-0">
                <SpotifyRowMenu :uri="t.uri" :label="t.name" />
              </div>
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
          <div class="grid grid-cols-[repeat(auto-fill,minmax(9rem,1fr))] gap-4">
            <SpotifyAlbumCard
              v-for="(a, i) in albums"
              :key="`${i}-${a.uri}`"
              :album="a"
              :subtitle="albumSubtitle(a)"
              :playable="playable"
              :uri="a.uri"
              data-testid="spotify-search-album"
              @open="openAlbum(a)"
              @play="playAlbum(a.uri)"
            />
          </div>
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
