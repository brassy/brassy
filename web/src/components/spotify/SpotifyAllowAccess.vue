<script setup lang="ts">
import { KeyRound } from '@lucide/vue';
import { ref } from 'vue';
import { api } from '@/api/client';
import { desktopNavigate } from '@/lib/desktop';
import { useToastsStore } from '@/stores/toasts';

// A sign-in made before the app asked for all its scopes: a button that starts Spotify's consent
// page at once. A new sign-in grants them all; it comes back to Settings.

const toasts = useToastsStore();
const busy = ref(false);

async function allow() {
  busy.value = true;
  try {
    desktopNavigate((await api.spotifyAuthorize()).url);
  } catch (e) {
    toasts.push(e instanceof Error ? e.message : String(e), 'error');
    busy.value = false;
  }
}
</script>

<template>
  <div
    class="flex flex-wrap items-center gap-x-4 gap-y-3 rounded-lg border border-accent/40 bg-accent/5 p-4"
    role="status"
    data-testid="spotify-allow-access"
  >
    <KeyRound class="h-5 w-5 shrink-0 text-accent" aria-hidden="true" />
    <div class="min-w-0 flex-1">
      <p class="font-medium">Spotify needs your permission</p>
      <p class="text-sm text-zinc-500">
        Allow access again to use everything the app does with Spotify.
      </p>
    </div>
    <button type="button" class="btn" :disabled="busy" @click="allow">Allow access</button>
  </div>
</template>

<style scoped>
@reference '../../styles/main.css';
.btn {
  @apply inline-flex items-center gap-1.5 rounded-full border border-zinc-300 px-4 py-1.5 text-sm hover:bg-zinc-500/10 disabled:opacity-50 dark:border-zinc-700;
}
</style>
