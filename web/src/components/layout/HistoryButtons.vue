<script setup lang="ts">
import { ChevronLeft, ChevronRight } from '@lucide/vue';
import { computed, onBeforeUnmount, ref } from 'vue';
import { useRoute, useRouter } from 'vue-router';
import { useSpotifyBrowse } from '@/composables/useSpotifyBrowse';

// Back and Forward through the pages visited, for the desktop app, which has no browser
// toolbar; ⌘[ and ⌘] (Ctrl elsewhere) do the same. On the Spotify page Back first closes the
// albums and artists opened there, which change no URL.
const router = useRouter();
const route = useRoute();
const browse = useSpotifyBrowse();
const canBack = ref(false);
const canForward = ref(false);
function read() {
  const { back, forward } = router.options.history.state;
  canBack.value = !!back;
  canForward.value = !!forward;
}
read();
const off = router.afterEach(read);
onBeforeUnmount(off);

const spotifyOpened = computed(() => route.name === 'spotify' && !!browse.current.value);
function back() {
  if (spotifyOpened.value) browse.back();
  else router.back();
}
function onKey(e: KeyboardEvent) {
  if (!(e.metaKey || e.ctrlKey) || e.altKey || e.shiftKey) return;
  if (e.key === '[') back();
  else if (e.key === ']') router.forward();
  else return;
  e.preventDefault();
}
window.addEventListener('keydown', onKey);
onBeforeUnmount(() => window.removeEventListener('keydown', onKey));
</script>

<template>
  <div class="flex shrink-0 items-center gap-1">
    <button
      type="button"
      class="rounded-full p-1.5 hover:bg-zinc-500/10 disabled:opacity-40 disabled:hover:bg-transparent"
      aria-label="Back"
      title="Back (⌘[)"
      :disabled="!canBack && !spotifyOpened"
      data-testid="history-back"
      @click="back"
    >
      <ChevronLeft class="h-5 w-5" aria-hidden="true" />
    </button>
    <button
      type="button"
      class="rounded-full p-1.5 hover:bg-zinc-500/10 disabled:opacity-40 disabled:hover:bg-transparent"
      aria-label="Forward"
      title="Forward (⌘])"
      :disabled="!canForward"
      data-testid="history-forward"
      @click="router.forward()"
    >
      <ChevronRight class="h-5 w-5" aria-hidden="true" />
    </button>
  </div>
</template>
