<script setup lang="ts">
import { useQuery } from '@tanstack/vue-query';
import { computed, ref, watch } from 'vue';
import { useRoute, useRouter } from 'vue-router';
import { api } from '@/api/client';
import EmptyState from '@/components/common/EmptyState.vue';
import AlbumGrid from '@/components/library/AlbumGrid.vue';
import ArtistChips from '@/components/library/ArtistChips.vue';
import TrackList from '@/components/library/TrackList.vue';
import SpotifySearchResults from '@/components/spotify/SpotifySearchResults.vue';
import { usePlayback } from '@/composables/usePlayback';
import { useRecentSearches } from '@/composables/useRecentSearches';
import { searchQuery, useSearchScope } from '@/composables/useSearchScope';
import { useSpotifySearch } from '@/composables/useSpotifySearch';
import { cutToBytes, type SearchScope, withScope } from '@/lib/searchScope';

const route = useRoute();
const router = useRouter();
const term = computed(() => (typeof route.query.q === 'string' ? route.query.q.trim() : ''));
// Where Spotify is available, the URL's `in` picks the library, Spotify, or both (All).
const { spotifyOn, scope } = useSearchScope();
const showLibrary = computed(() => scope.value !== 'spotify');
const showSpotify = computed(() => spotifyOn.value && scope.value !== 'library');

const q = useQuery({
  queryKey: computed(() => ['search', term.value]),
  queryFn: () => api.search(term.value, 24),
  enabled: computed(() => showLibrary.value && term.value.length > 0),
  placeholderData: (prev) => prev,
});
const r = computed(() => (showLibrary.value ? q.data.value : undefined));
const libraryEmpty = computed(
  () => !!r.value && !r.value.artists.length && !r.value.albums.length && !r.value.tracks.length,
);

const spotifySearch = useSpotifySearch();
watch(term, (t) => spotifySearch.follow(t), { immediate: true });
// The app's Spotify search takes at most 200 bytes; the box's limit counts characters, and a URL
// or a recent search may hold more.
const spotifyTerm = computed(() =>
  spotifySearch.settled.value === term.value ? cutToBytes(term.value, 200) : '',
);
const spotifyEmpty = ref(false);
// "No results" only when every group shown found nothing; one that did shows alone.
const nothing = computed(
  () =>
    (!showLibrary.value || libraryEmpty.value) &&
    (!showSpotify.value || (!!spotifyTerm.value && spotifyEmpty.value)),
);
const pb = usePlayback();

const chips: { scope: SearchScope; label: string }[] = [
  { scope: 'all', label: 'All' },
  { scope: 'library', label: 'Library' },
  { scope: 'spotify', label: 'Spotify' },
];
function pick(s: SearchScope) {
  const raw = typeof route.query.q === 'string' ? route.query.q : '';
  void router.replace({ name: 'search', query: searchQuery(raw, s) });
}

// A result used, a library link followed or an album or track started, remembers the search with
// its scope; a library row's star or menu, or a card's pause or resume, does not.
const recent = useRecentSearches();
function remember() {
  if (spotifyOn.value && term.value) recent.add(withScope(scope.value, term.value));
}
function onLibraryClick(e: MouseEvent) {
  if ((e.target as Element).closest('a, [data-card-start]')) remember();
}
function playTrack(index: number) {
  remember();
  pb.enqueue({ trackIds: r.value!.tracks.map((t) => t.id) }, 'replace', true, index);
}
</script>

<template>
  <div class="space-y-8 p-4 md:p-8">
    <div class="space-y-3">
      <h1 class="text-2xl font-semibold tracking-tight">
        <template v-if="term">Results for “{{ term }}”</template>
        <template v-else>Search</template>
      </h1>
      <div
        v-if="spotifyOn"
        role="group"
        aria-label="Search in"
        class="flex flex-wrap gap-2"
        data-testid="search-scope"
      >
        <button
          v-for="c in chips"
          :key="c.scope"
          type="button"
          class="chip"
          :class="{ 'chip-on': c.scope === scope }"
          :aria-pressed="c.scope === scope"
          @click="pick(c.scope)"
        >
          {{ c.label }}
        </button>
      </div>
    </div>
    <EmptyState
      v-if="!term"
      title="Type to search"
      :message="
        spotifyOn
          ? 'Search the library and Spotify. Start with spotify: or lib: to search one of them. Press / to focus the search box.'
          : 'Search artists, albums and tracks. Press / to focus the search box.'
      "
    />
    <template v-else>
      <EmptyState v-if="nothing" title="No results" />
      <div
        v-if="r && !libraryEmpty"
        class="space-y-8"
        data-testid="search-library"
        @click.capture="onLibraryClick"
      >
        <section v-if="r.artists.length">
          <h2 class="mb-3 text-lg font-semibold">Artists</h2>
          <ArtistChips :artists="r.artists" />
        </section>
        <section v-if="r.albums.length">
          <h2 class="mb-3 text-lg font-semibold">Albums</h2>
          <AlbumGrid :albums="r.albums" />
        </section>
        <section v-if="r.tracks.length">
          <h2 class="mb-3 text-lg font-semibold">Tracks</h2>
          <TrackList :tracks="r.tracks" show-album :show-number="false" @play="playTrack" />
        </section>
      </div>
      <!-- Kept mounted while empty, so it tells when its term finds something. -->
      <template v-if="showSpotify && spotifyTerm">
        <section
          v-if="showLibrary"
          v-show="!nothing"
          aria-labelledby="search-spotify"
          data-testid="search-spotify"
        >
          <h2 id="search-spotify" class="mb-3 text-lg font-semibold">Spotify</h2>
          <SpotifySearchResults
            :term="spotifyTerm"
            :level="3"
            @used="remember"
            @empty="spotifyEmpty = $event"
          />
        </section>
        <SpotifySearchResults
          v-else
          v-show="!nothing"
          :term="spotifyTerm"
          data-testid="search-spotify"
          @used="remember"
          @empty="spotifyEmpty = $event"
        />
      </template>
    </template>
  </div>
</template>

<style scoped>
@reference '../styles/main.css';
.chip {
  @apply rounded-full border border-zinc-300 px-4 py-1.5 text-sm whitespace-nowrap text-zinc-600 hover:bg-zinc-500/10 dark:border-zinc-700 dark:text-zinc-300;
}
.chip-on {
  @apply border-transparent bg-zinc-500/15 text-zinc-900 dark:text-zinc-50;
}
</style>
