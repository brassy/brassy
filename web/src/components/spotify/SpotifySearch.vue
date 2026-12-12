<script setup lang="ts">
import { ArrowLeft, House, Search, X } from '@lucide/vue';
import { computed, inject, onBeforeUnmount, ref, useId, watch } from 'vue';
import { routerKey } from 'vue-router';
import SpotifyDetail from '@/components/spotify/SpotifyDetail.vue';
import SpotifySearchResults from '@/components/spotify/SpotifySearchResults.vue';
import { useRecentSearches } from '@/composables/useRecentSearches';
import { useSpotifyBrowse } from '@/composables/useSpotifyBrowse';
import { useSpotifySearch } from '@/composables/useSpotifySearch';

// Searches Spotify for songs, albums and artists. A song plays alone on the output the page plays
// on; each section fetches its next page on its own; an album or artist opens in place of the
// results, and Back returns to them. While they show, the page hides what plays; the player bar's
// track closes them, and typing or focusing the box shows them again.
const debounceMs = 300;
const search = useSpotifySearch();
const { text, term, open } = search;
// Albums and artists opened from the results, or from a name anywhere on the page, show in place
// of the results; Back returns to them.
const { current, back, clear, reset: resetBrowse } = useSpotifyBrowse();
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

    <!-- Cached, so the songs "Show more" fetched stay while an album opens or the player bar closes
         the results. -->
    <KeepAlive include="SpotifySearchResults">
      <SpotifyDetail v-if="open && current" :key="current.uri" class="mt-6" :target="current" />
      <SpotifySearchResults v-else-if="open && term" class="mt-6" :term="term" />
    </KeepAlive>
  </section>
</template>
