<script setup lang="ts">
import { CircleUser, Search, Settings, X } from '@lucide/vue';
import { computed, ref, useId, watch } from 'vue';
import { useRoute, useRouter } from 'vue-router';
import { connected } from '@/composables/useEventsSocket';
import { useRecentSearches } from '@/composables/useRecentSearches';
import { searchQuery, useSearchScope } from '@/composables/useSearchScope';
import { useSpotifySearch } from '@/composables/useSpotifySearch';
import { parseScope, type SearchScope, withScope } from '@/lib/searchScope';
import { connectPage, spotifyOnly } from '@/lib/spotifyOnly';
import { useAuthStore } from '@/stores/auth';
import DevicePicker from './DevicePicker.vue';
import HistoryButtons from './HistoryButtons.vue';

const router = useRouter();
const auth = useAuthStore();
const route = useRoute();
const q = ref(typeof route.query.q === 'string' ? route.query.q : '');
let timer: ReturnType<typeof setTimeout> | undefined;

// Where Spotify is available, a prefix typed at the start of the box (`spotify:`, `lib:`) picks
// the scope and leaves the box; every navigation carries the scope as the URL's `in`. Elsewhere
// the box is the library's alone, as it always was.
const { spotifyOn, scope: routeScope } = useSearchScope();
const scope = ref<SearchScope>(routeScope.value);
// Off the search page the scope is All, so typing from another page starts there.
watch(routeScope, (s) => (scope.value = s));
const spotifySearch = useSpotifySearch();
const boxLabel = computed(() => {
  if (spotifyOnly.value) return 'Search Spotify';
  return spotifyOn.value ? 'Search the library and Spotify' : 'Search the library';
});
const placeholder = computed(() => {
  if (spotifyOnly.value) return 'Search Spotify…  ( / )';
  return spotifyOn.value ? 'Search library and Spotify…  ( / )' : 'Search…  ( / )';
});

/** Goes to the search page for the box's text and the scope; a blank text keeps only the scope. */
function go(mode: 'push' | 'replace', text: string) {
  const t = text.trim();
  if (t && spotifyOn.value) {
    if (mode === 'push') spotifySearch.run(t);
    else spotifySearch.typed(t);
  }
  void router[mode]({ name: 'search', query: searchQuery(t ? text : '', scope.value) });
}

// The text the code itself put in the box, which is neither typing nor read for a prefix.
let shown: string | undefined = q.value;
// A prefix was just taken from the box: its scope is searched even with no term after it.
let prefixed = false;
function setBox(text: string) {
  shown = text;
  q.value = text;
}

watch(q, (v) => {
  const typed = v !== shown;
  shown = undefined;
  if (typed) {
    dismissed.value = false;
    active.value = -1;
  }
  if (!typed && !prefixed) return;
  if (typed && spotifyOn.value) {
    const p = parseScope(v);
    if (p.scope !== 'all') {
      scope.value = p.scope;
      prefixed = true;
      return setBox(p.term);
    }
  }
  clearTimeout(timer);
  timer = setTimeout(() => {
    if (v.trim() || prefixed) go('replace', v);
    prefixed = false;
  }, 150);
});
watch(
  () => route.query.q,
  (v) => {
    if (route.name === 'search' && typeof v === 'string' && v !== q.value) setBox(v);
  },
);

// Recent searches, where Spotify is available: listed under the empty box while it has focus. A
// search is remembered on Enter, or when one of its results is used, with its scope's prefix.
const recent = useRecentSearches();
const listId = useId();
const focused = ref(false);
const dismissed = ref(false);
// The option under the arrow keys: -1 for none, the searches in order, then "Clear recent searches".
const active = ref(-1);
const listOpen = computed(
  () =>
    spotifyOn.value &&
    focused.value &&
    !dismissed.value &&
    !q.value &&
    recent.items.value.length > 0,
);
const optionId = (i: number) => `${listId}-${i}`;
const combobox = computed(() =>
  spotifyOn.value
    ? {
        role: 'combobox',
        'aria-autocomplete': 'list' as const,
        'aria-expanded': listOpen.value,
        'aria-controls': listId,
        'aria-activedescendant':
          listOpen.value && active.value >= 0 ? optionId(active.value) : undefined,
      }
    : {},
);

function onFocus() {
  focused.value = true;
  dismissed.value = false;
  active.value = -1;
}
function pickRecent(text: string) {
  const p = parseScope(text);
  clearTimeout(timer);
  prefixed = false;
  scope.value = p.scope;
  setBox(p.term);
  dismissed.value = true;
  recent.add(text);
  go('push', p.term);
}
function removeRecent(text: string) {
  recent.remove(text);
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
    else pickRecent(t);
    return;
  }
  const t = q.value.trim();
  if (!t && scope.value === 'all') return;
  clearTimeout(timer);
  prefixed = false;
  if (t && spotifyOn.value) recent.add(withScope(scope.value, t));
  go('push', q.value);
}
function onArrow(step: 1 | -1, e: KeyboardEvent) {
  // With text in the box the list cannot open: leave the arrow to the caret.
  if (!spotifyOn.value || q.value || !recent.items.value.length) return;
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
</script>

<template>
  <header class="flex h-14 items-center gap-3 border-b border-zinc-200 px-4 dark:border-zinc-800">
    <RouterLink to="/" class="mr-2 hidden font-semibold tracking-tight md:block">Brassy</RouterLink>
    <HistoryButtons />
    <div class="relative max-w-md flex-1">
      <label class="relative block">
        <span class="sr-only">{{ boxLabel }}</span>
        <Search
          class="pointer-events-none absolute top-1/2 left-3 h-4 w-4 -translate-y-1/2 text-zinc-400"
          aria-hidden="true"
        />
        <input
          id="global-search"
          v-model="q"
          type="search"
          :placeholder="placeholder"
          autocomplete="off"
          :maxlength="spotifyOn ? 200 : undefined"
          v-bind="combobox"
          class="w-full rounded-full border border-zinc-300 bg-transparent py-1.5 pr-3 pl-9 text-sm placeholder:text-zinc-400 dark:border-zinc-700"
          @focus="onFocus"
          @blur="focused = false"
          @keydown.enter="onEnter"
          @keydown.down="onArrow(1, $event)"
          @keydown.up="onArrow(-1, $event)"
          @keydown.esc="onEscape"
        />
      </label>
      <ul
        v-if="spotifyOn"
        v-show="listOpen"
        :id="listId"
        role="listbox"
        aria-label="Recent searches"
        class="absolute inset-x-0 top-full z-30 mt-1 max-h-72 overflow-auto rounded-lg border border-zinc-300 bg-white py-1 text-sm shadow-lg dark:border-zinc-700 dark:bg-zinc-900"
        data-testid="recent-searches"
      >
        <li
          v-for="(t, i) in recent.items.value"
          :id="optionId(i)"
          :key="t"
          role="option"
          :aria-selected="i === active"
          class="flex cursor-pointer items-center gap-2 px-3 py-1.5"
          :class="i === active ? 'bg-zinc-500/15' : 'hover:bg-zinc-500/10'"
          data-testid="recent-search"
          @mousedown.prevent
          @click="pickRecent(t)"
        >
          <span class="min-w-0 flex-1 truncate">{{ t }}</span>
          <button
            type="button"
            tabindex="-1"
            class="rounded-full p-0.5 text-zinc-400 hover:bg-zinc-500/20 hover:text-zinc-700 dark:hover:text-zinc-200"
            :aria-label="`Remove ${t}`"
            data-testid="recent-remove"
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
          :class="active === recent.items.value.length ? 'bg-zinc-500/15' : 'hover:bg-zinc-500/10'"
          data-testid="recent-clear"
          @mousedown.prevent
          @click="clearRecent"
        >
          Clear recent searches
        </li>
      </ul>
    </div>
    <a
      v-if="spotifyOnly"
      :href="connectPage"
      class="hidden rounded-full bg-amber-500/15 px-2 py-0.5 text-xs text-amber-600 hover:bg-amber-500/25 sm:inline dark:text-amber-300"
      title="Not connected to a Brassy server: connect to one"
      >Spotify only · Connect to Brassy</a
    >
    <span
      v-else-if="!connected"
      class="hidden rounded-full bg-amber-500/15 px-2 py-0.5 text-xs text-amber-600 sm:inline dark:text-amber-300"
      role="status"
      >Reconnecting…</span
    >
    <div class="ml-auto flex items-center gap-2">
      <DevicePicker />
      <RouterLink
        :to="{ name: 'settings' }"
        class="hidden h-9 w-9 items-center justify-center rounded-full hover:bg-zinc-500/10 sm:flex md:hidden"
        aria-label="Settings"
      >
        <Settings class="h-5 w-5" aria-hidden="true" />
      </RouterLink>
      <RouterLink
        v-if="auth.user"
        :to="{ name: 'account' }"
        class="hidden items-center gap-1.5 rounded-full px-2 py-1 text-sm text-zinc-600 hover:bg-zinc-500/10 sm:flex dark:text-zinc-400"
        :title="`Logged in as ${auth.user.username}`"
      >
        <CircleUser class="h-5 w-5" aria-hidden="true" />
        <span class="max-w-32 truncate">{{ auth.user.username }}</span>
      </RouterLink>
    </div>
  </header>
</template>
