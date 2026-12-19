<script setup lang="ts">
import { computed, onBeforeUnmount, onMounted, ref, watch, watchEffect } from 'vue';
import { useRoute } from 'vue-router';
import AppSidebar from '@/components/layout/AppSidebar.vue';
import MobileNav from '@/components/layout/MobileNav.vue';
import NowPlayingBar from '@/components/layout/NowPlayingBar.vue';
import ToastHost from '@/components/layout/ToastHost.vue';
import TopBar from '@/components/layout/TopBar.vue';
import { useDesktopNowPlaying } from '@/composables/useDesktopNowPlaying';
import { useKeyboard } from '@/composables/useKeyboard';
import { useNowPlayingSource } from '@/composables/useNowPlayingSource';
import { coverColor } from '@/lib/coverColor';
import { accentFrom } from '@/lib/color';
import { usePlayerStore } from '@/stores/player';
import { useSpotifyStore } from '@/stores/spotify';

useKeyboard();
useDesktopNowPlaying();
const spotify = useSpotifyStore();
let unwatch: (() => void) | undefined;
onMounted(() => (unwatch = spotify.watch('background')));
onBeforeUnmount(() => unwatch?.());
const route = useRoute();
const player = usePlayerStore();
const source = useNowPlayingSource();
// On Spotify the accent is sampled from the cover in the browser; Brassy's comes with its artwork.
const spotifyColor = ref<string | undefined>();
const coverUrl = computed(() =>
  source.state.value.kind === 'spotify' ? source.state.value.coverUrl : '',
);
watch(
  coverUrl,
  async (url) => {
    // Between two Spotify covers the previous accent stays until the new one is read. Coming from
    // Brassy the default shows briefly, as there is no Spotify colour yet.
    if (!url) return void (spotifyColor.value = undefined);
    const c = await coverColor(url);
    if (url === coverUrl.value) spotifyColor.value = c ?? undefined;
  },
  { immediate: true },
);
const color = computed(() =>
  source.state.value.kind === 'spotify' ? spotifyColor.value : player.track?.artwork?.color,
);

watchEffect(() => {
  const dark = document.documentElement.classList.contains('dark');
  const accent = accentFrom(color.value, dark);
  if (accent) document.documentElement.style.setProperty('--accent', accent);
  else document.documentElement.style.removeProperty('--accent');
});
</script>

<template>
  <template v-if="route.meta.bare">
    <RouterView />
    <ToastHost />
  </template>
  <div v-else class="flex h-dvh flex-col">
    <a href="#main-scroll" class="sr-only focus:not-sr-only focus:absolute focus:z-50 focus:p-2"
      >Skip to content</a
    >
    <TopBar />
    <div class="flex min-h-0 flex-1">
      <aside class="hidden w-56 shrink-0 border-r border-zinc-200 md:block dark:border-zinc-800">
        <AppSidebar />
      </aside>
      <main id="main-scroll" class="min-w-0 flex-1 overflow-y-auto" tabindex="-1">
        <RouterView v-slot="{ Component, route }">
          <component :is="Component" :key="route.fullPath" />
        </RouterView>
      </main>
    </div>
    <NowPlayingBar />
    <MobileNav />
    <ToastHost />
  </div>
</template>
