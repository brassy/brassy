<script setup lang="ts">
import { computed, onBeforeUnmount, onMounted, watchEffect } from 'vue';
import { useRoute } from 'vue-router';
import AppSidebar from '@/components/layout/AppSidebar.vue';
import MobileNav from '@/components/layout/MobileNav.vue';
import NowPlayingBar from '@/components/layout/NowPlayingBar.vue';
import ToastHost from '@/components/layout/ToastHost.vue';
import TopBar from '@/components/layout/TopBar.vue';
import { useKeyboard } from '@/composables/useKeyboard';
import { accentFrom } from '@/lib/color';
import { usePlayerStore } from '@/stores/player';
import { useSpotifyStore } from '@/stores/spotify';

useKeyboard();
const spotify = useSpotifyStore();
let unwatch: (() => void) | undefined;
onMounted(() => (unwatch = spotify.watch('background')));
onBeforeUnmount(() => unwatch?.());
const route = useRoute();
const player = usePlayerStore();
const color = computed(() => player.track?.artwork?.color);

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
