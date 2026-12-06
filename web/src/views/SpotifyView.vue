<script setup lang="ts">
import { MonitorSpeaker } from '@lucide/vue';
import { computed, onBeforeUnmount, onMounted } from 'vue';
import LoadingSpinner from '@/components/common/LoadingSpinner.vue';
import SpotifyContext from '@/components/spotify/SpotifyContext.vue';
import SpotifyHome from '@/components/spotify/SpotifyHome.vue';
import SpotifyNowPlaying from '@/components/spotify/SpotifyNowPlaying.vue';
import SpotifySearch from '@/components/spotify/SpotifySearch.vue';
import { useSpotifyBrowse } from '@/composables/useSpotifyBrowse';
import { useSpotifySearch } from '@/composables/useSpotifySearch';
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
onBeforeUnmount(() => {});
</script>

<template>
  <div class="space-y-8 p-4 md:p-8">
    <h1 class="text-2xl font-semibold tracking-tight">Spotify</h1>
    <p v-if="spotify.error" class="text-sm text-red-600 dark:text-red-400" role="alert">
      The app's Spotify service didn't answer: {{ spotify.error }}
    </p>
    <LoadingSpinner v-if="!spotify.state && !spotify.error" />
    <template v-if="spotify.state">
      <SpotifySearch v-if="spotify.account?.connected" />
      <template v-if="!searching">
        <SpotifyHome v-if="home" />
        <SpotifyContext v-else-if="inContext" />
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
