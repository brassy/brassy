<script setup lang="ts">
import { AudioLines, User } from '@lucide/vue';
import { useQuery } from '@tanstack/vue-query';
import { computed, reactive, watch } from 'vue';
import { api } from '@/api/client';
import type {
  SpotifyAlbumSummary,
  SpotifyArtistSummary,
  SpotifySearchType,
  SpotifyTrack,
} from '@/api/types';
import ExplicitBadge from '@/components/common/ExplicitBadge.vue';
import LoadingSpinner from '@/components/common/LoadingSpinner.vue';
import SpotifyAlbumCard from '@/components/spotify/SpotifyAlbumCard.vue';
import SpotifyAlbumLink from '@/components/spotify/SpotifyAlbumLink.vue';
import SpotifyArtists from '@/components/spotify/SpotifyArtists.vue';
import SpotifyLogo from '@/components/spotify/SpotifyLogo.vue';
import SpotifyRowMenu from '@/components/spotify/SpotifyRowMenu.vue';
import { useSpotifyBrowse } from '@/composables/useSpotifyBrowse';
import { useSpotifyPlayback } from '@/composables/useSpotifyPlayback';
import { formatDuration } from '@/lib/format';
import { findPlaying } from '@/lib/spotifyTrack';
import { useSpotifyStore } from '@/stores/spotify';
import { useToastsStore } from '@/stores/toasts';

// The Spotify results for a term: songs, albums and artists. A song plays alone on the output the
// page plays on; each section fetches its next page on its own; an album or artist opens through
// the browse state. `used` tells when one of the results is played or opened, so the search page
// can remember the term, and `empty` whether Spotify found nothing for it. The section headings are
// `level`, h2 by default.
const props = withDefaults(defineProps<{ term: string; level?: 2 | 3 }>(), { level: 2 });
const emit = defineEmits<{ used: []; empty: [nothing: boolean] }>();
const heading = computed(() => `h${props.level}`);
const spotify = useSpotifyStore();
const toasts = useToastsStore();
const playback = useSpotifyPlayback();
const connected = computed(() => !!spotify.account?.connected);
const term = computed(() => props.term);
const { openAlbum: showAlbum, openArtist: showArtist } = useSpotifyBrowse();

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
    toasts.error(e);
  } finally {
    loadingMore[s] = false;
  }
}

const nothing = computed(
  () => !!data.value && !tracks.value.length && !albums.value.length && !artists.value.length,
);
watch(nothing, (v) => emit('empty', v), { immediate: true });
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
  emit('used');
  void playback.playTrack(uri);
}

const playingIndex = computed(() => findPlaying(tracks.value, spotify.nowPlaying?.track));

const albumLabels: Record<string, string> = { single: 'Single', compilation: 'Compilation' };
const albumSubtitle = (a: SpotifyAlbumSummary) =>
  [a.year, albumLabels[a.type]].filter(Boolean).join(' · ');

/** A click on the row outside its links, buttons and menu plays it; those act for themselves. */
function playRow(e: MouseEvent, uri: string) {
  if ((e.target as Element).closest('a, button, [data-row-menu]')) return;
  play(uri);
}

function playAlbum(uri: string) {
  if (!playable.value) return;
  emit('used');
  void playback.playContext(uri);
}

function openAlbum(a: Parameters<typeof showAlbum>[0]) {
  emit('used');
  showAlbum(a);
}
function openArtist(a: Parameters<typeof showArtist>[0]) {
  emit('used');
  showArtist(a);
}
</script>

<template>
  <div class="space-y-8">
    <LoadingSpinner v-if="pending" />
    <p v-else-if="failure" class="text-sm text-red-500" role="alert">{{ failure }}</p>
    <p v-else-if="nothing" class="text-sm text-zinc-500" data-testid="spotify-search-empty">
      Nothing on Spotify matches “{{ term }}”.
    </p>
    <template v-else-if="data">
      <!-- At level 3 the results are under a heading that shows the logo. -->
      <SpotifyLogo v-if="level === 2" />
      <section v-if="tracks.length" aria-labelledby="spotify-search-songs">
        <component :is="heading" id="spotify-search-songs" class="section-title"> Songs </component>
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
            @click="playRow($event, t.linkedFrom || t.uri)"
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
              <div class="flex items-center gap-1.5">
                <button
                  v-if="playable"
                  type="button"
                  class="block min-w-0 truncate text-left text-sm"
                  :aria-label="`Play ${t.name}`"
                  @click="play(t.linkedFrom || t.uri)"
                >
                  {{ t.name }}
                </button>
                <p v-else class="min-w-0 truncate text-sm">{{ t.name }}</p>
                <ExplicitBadge v-if="t.explicit" />
              </div>
              <p class="truncate text-xs text-zinc-500" @click.capture="emit('used')">
                <SpotifyArtists :names="t.artists" :uris="t.artistUris" /><template v-if="t.album">
                  · <SpotifyAlbumLink :track="t"
                /></template>
              </p>
            </div>
            <span class="text-sm text-zinc-500 tabular-nums">{{
              formatDuration(t.durationMs)
            }}</span>
            <div class="w-8 shrink-0">
              <SpotifyRowMenu :uri="t.linkedFrom || t.uri" :label="t.name" />
            </div>
          </li>
        </ol>
        <button
          v-if="hasMore('tracks')"
          type="button"
          class="btn-outline mt-3"
          data-testid="spotify-search-more"
          :disabled="loadingMore.tracks"
          @click="showMore('tracks')"
        >
          Show more songs
        </button>
      </section>

      <section v-if="albums.length" aria-labelledby="spotify-search-albums">
        <component :is="heading" id="spotify-search-albums" class="section-title">
          Albums
        </component>
        <div class="grid grid-cols-[repeat(auto-fill,minmax(9rem,1fr))] gap-4">
          <SpotifyAlbumCard
            v-for="(a, i) in albums"
            :key="`${i}-${a.uri}`"
            :album="a"
            :subtitle="albumSubtitle(a)"
            :artists="{ names: a.artists ?? [], uris: a.artistUris }"
            :library-artist="a.artists?.[0]"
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
          class="btn-outline mt-3"
          data-testid="spotify-search-more"
          :disabled="loadingMore.albums"
          @click="showMore('albums')"
        >
          Show more albums
        </button>
      </section>

      <section v-if="artists.length" aria-labelledby="spotify-search-artists">
        <component :is="heading" id="spotify-search-artists" class="section-title">
          Artists
        </component>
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
          class="btn-outline mt-3"
          data-testid="spotify-search-more"
          :disabled="loadingMore.artists"
          @click="showMore('artists')"
        >
          Show more artists
        </button>
      </section>
    </template>
  </div>
</template>
