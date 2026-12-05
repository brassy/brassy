<script setup lang="ts">
import { useQuery } from '@tanstack/vue-query';
import { computed } from 'vue';
import { api } from '@/api/client';
import type { SoloistStatus } from '@/api/types';

const props = defineProps<{ status: SoloistStatus; listed: boolean }>();

// The address a connect-mode Soloist doesn't answer at is in the settings, not the state.
const unreachable = computed(() => props.status.state === 'unreachable');
const settings = useQuery({
  queryKey: ['spotify-settings'],
  queryFn: api.spotifySettings,
  staleTime: Infinity,
  enabled: unreachable,
});

const name = computed(() => props.status.deviceName);
const message = computed(() => {
  const s = props.status;
  switch (s.state) {
    case 'off':
      return 'Soloist is off. Turn it on in Settings to make this Mac a Spotify speaker.';
    case 'not_installed':
      return "Soloist isn't installed at the path in Settings. Install it, then set its path.";
    case 'unsupported':
      return 'Soloist has no build for this Mac. Connect to one on another computer in Settings.';
    case 'starting':
      return s.mode === 'connect' ? 'Connecting to Soloist…' : 'Starting Soloist…';
    case 'unreachable': {
      const addr = settings.data.value?.soloist.addr;
      return addr ? `Soloist isn't answering at ${addr}.` : "Soloist isn't answering.";
    }
    case 'not_paired':
      return `Pick '${name.value}' in the Spotify app to play on it.`;
    case 'ready':
      return `'${name.value}' is ready. Pick it in the Spotify app to play on it.`;
    case 'playing':
      return `'${name.value}' is playing.`;
    case 'expired':
      return 'This Soloist build has expired. Download a new Soloist build, then save the Spotify settings to restart it.';
    case 'error':
      return s.message ? `Soloist failed: ${s.message}` : 'Soloist failed.';
  }
  return '';
});
const showsSettings = computed(() =>
  ['off', 'not_installed', 'unsupported', 'unreachable', 'expired', 'error'].includes(
    props.status.state,
  ),
);
// A Soloist on a device row says its state there; the notice is for what needs doing,
// or for a Soloist the account doesn't list.
// A Soloist without a logged-in account can't be on the account's list; if a row shows anyway,
// the notice is what says to pick it.
const showsNotice = computed(
  () => showsSettings.value || props.status.state === 'not_paired' || !props.listed,
);
</script>

<template>
  <section
    v-if="showsNotice || status.remote"
    :aria-labelledby="showsNotice ? 'soloist-heading' : undefined"
  >
    <template v-if="showsNotice">
      <h2 id="soloist-heading" class="mb-2 text-lg font-semibold">Soloist</h2>
      <p class="text-sm" role="status" data-testid="soloist-message">{{ message }}</p>
    </template>
    <p v-if="showsNotice" class="mt-1 flex flex-wrap gap-3 text-xs text-zinc-500">
      <RouterLink
        v-if="showsSettings"
        :to="{ name: 'settings', hash: '#spotify' }"
        class="underline"
        >Spotify settings</RouterLink
      >
      <a
        v-if="status.state === 'expired' || status.state === 'not_installed'"
        href="https://github.com/spotify/soloist"
        target="_blank"
        rel="noopener noreferrer"
        class="underline"
        >Get Soloist</a
      >
    </p>
    <p v-if="status.remote" class="mt-1 text-xs text-amber-600 dark:text-amber-400">
      This Soloist runs on another computer, and anyone on its network can control it.
    </p>
  </section>
</template>
