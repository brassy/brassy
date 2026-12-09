<script setup lang="ts">
import { MonitorSpeaker } from '@lucide/vue';
import { computed, onBeforeUnmount, onMounted } from 'vue';
import { isNavigationFailure, NavigationFailureType, useRoute, useRouter } from 'vue-router';
import LoadingSpinner from '@/components/common/LoadingSpinner.vue';
import SpotifyDetail from '@/components/spotify/SpotifyDetail.vue';
import SpotifyHome from '@/components/spotify/SpotifyHome.vue';
import SpotifyNowPlaying from '@/components/spotify/SpotifyNowPlaying.vue';
import SpotifySearch from '@/components/spotify/SpotifySearch.vue';
import SpotifySectionPage from '@/components/spotify/SpotifySectionPage.vue';
import { useSpotifyBrowse } from '@/composables/useSpotifyBrowse';
import { useSpotifySearch } from '@/composables/useSpotifySearch';
import { spotifySection, spotifySectionRoute, spotifySections } from '@/lib/spotifySections';
import { useSpotifyStore } from '@/stores/spotify';

// What plays on Spotify. Its devices, the Soloist among them, are outputs: they're on the Devices
// page and in the output picker.
const spotify = useSpotifyStore();
let unwatch: (() => void) | undefined;
onMounted(() => (unwatch = spotify.watch('page')));
onBeforeUnmount(() => unwatch?.());

// The page is the context the track plays from, when Spotify reports one the app can show.
const contextTypes = new Set(['album', 'playlist', 'collection', 'artist']);
const inContext = computed(() => contextTypes.has(spotify.nowPlaying?.context?.type ?? ''));
// The home shows unless the player bar opened what plays: Spotify keeps reporting the last track
// and context after a pause, so what plays is not a reason to show it.
const search = useSpotifySearch();
const home = computed(() => !!spotify.account?.connected && !browse.showPlaying.value);
// Search results or an opened album show in its place; the player bar shows what plays. Without
// an account there is no search, so a name opened from the player bar can't hide it.
const searching = computed(() => search.open.value && !!spotify.account?.connected);
const browse = useSpotifyBrowse();

// The section the URL names. A change of section, by a link or the browser's Back or Forward,
// lands on the section itself: the term, the opened pages and what plays are cleared. The view
// is remounted on every URL (App.vue keys it by the full path), so the instance leaving the old
// section clears them, before the new one renders. A link to the section already shown, which
// Vue Router ends as a duplicate navigation, clears them too. The player bar's link to what plays
// goes to /spotify too, and keeps what it opened.
const route = useRoute();
const section = computed(() => spotifySection(route.params.section));
const offNavigation = useRouter().afterEach((to, from, failure) => {
  if (browse.takeToPlaying()) return;
  if (to.name !== 'spotify' || from.name !== 'spotify') return;
  if (failure) {
    if (!isNavigationFailure(failure, NavigationFailureType.duplicated)) return;
  } else if (spotifySection(to.params.section) === spotifySection(from.params.section)) return;
  search.reset();
  browse.reset();
});
onBeforeUnmount(offNavigation);
</script>

<template>
  <div class="space-y-8 p-4 md:p-8">
    <h1 class="text-2xl font-semibold tracking-tight">Spotify</h1>
    <!-- Below md the sidebar is hidden: the sections it lists are tabs here. -->
    <nav aria-label="Spotify sections" class="-mx-4 overflow-x-auto px-4 md:hidden">
      <ul class="flex w-max gap-2">
        <li v-for="s in spotifySections" :key="s.section">
          <RouterLink
            :to="spotifySectionRoute(s.section)"
            class="tab"
            :class="{ 'tab-current': s.section === section }"
            :aria-current="s.section === section ? 'page' : undefined"
          >
            {{ s.label }}
          </RouterLink>
        </li>
      </ul>
    </nav>
    <p v-if="spotify.error" class="text-sm text-red-600 dark:text-red-400" role="alert">
      The app's Spotify service didn't answer: {{ spotify.error }}
    </p>
    <LoadingSpinner v-if="!spotify.state && !spotify.error" />
    <template v-if="spotify.state">
      <SpotifySearch v-if="spotify.account?.connected" />
      <template v-if="!searching">
        <template v-if="home">
          <SpotifySectionPage v-if="section" :key="section" :section="section" />
          <SpotifyHome v-else />
        </template>
        <SpotifyDetail v-else-if="inContext" />
        <SpotifyNowPlaying v-else />
      </template>
      <p v-if="spotify.account?.error" class="text-sm text-red-600 dark:text-red-400">
        {{ spotify.account.error }}
      </p>
      <p class="flex items-center gap-2 text-sm text-zinc-500">
        <MonitorSpeaker class="h-4 w-4 shrink-0" aria-hidden="true" />
        <span>
          {{
            spotify.nowPlaying?.track
              ? 'Move it to another speaker in'
              : 'Start something in the Spotify app, or pick a speaker in'
          }}
          <RouterLink :to="{ name: 'devices', hash: '#spotify' }" class="underline"
            >Devices</RouterLink
          >.
        </span>
      </p>
      <section v-if="!spotify.account?.connected" aria-labelledby="spotify-account-heading">
        <h2 id="spotify-account-heading" class="mb-2 text-lg font-semibold">Spotify account</h2>
        <p class="text-sm text-zinc-500">
          Connect your Spotify account to see and control what plays on it, on any device such as
          the WiiM, and to move playback between them.
          <RouterLink :to="{ name: 'settings', hash: '#spotify' }" class="underline"
            >Spotify settings</RouterLink
          >
        </p>
      </section>
    </template>
  </div>
</template>

<style scoped>
@reference '../styles/main.css';
.tab {
  @apply block rounded-full border border-zinc-300 px-4 py-1.5 text-sm whitespace-nowrap text-zinc-600 hover:bg-zinc-500/10 dark:border-zinc-700 dark:text-zinc-300;
}
.tab-current {
  @apply border-transparent bg-zinc-500/15 text-zinc-900 dark:text-zinc-50;
}
</style>
