<script setup lang="ts">
import type { SoloistStatus, SpotifyDevice } from '@/api/types';
import LoadingSpinner from '@/components/common/LoadingSpinner.vue';
import { spotifyDeviceIcon } from '@/lib/deviceIcon';
import { useSpotifyStore } from '@/stores/spotify';
import { useToastsStore } from '@/stores/toasts';

// While loading, the list hasn't been fetched yet: a fetch that failed shows its error
// where the spinner would be, never "no devices" for a list that isn't there.
defineProps<{ devices: SpotifyDevice[]; loading?: boolean; error?: string }>();
const spotify = useSpotifyStore();
const toasts = useToastsStore();

// What the Soloist's own row says about it; "playing" is already "playing here". A starting
// Soloist has no row yet: only a connected one reports the name that marks it.
const soloistNote: Partial<Record<SoloistStatus['state'], string>> = {
  ready: 'ready',
};
function note(d: SpotifyDevice) {
  const state = spotify.state?.soloist.state;
  return d.soloist && state ? soloistNote[state] : undefined;
}

async function playHere(d: SpotifyDevice) {
  try {
    await spotify.transfer(d.id);
  } catch (e) {
    toasts.push(e instanceof Error ? e.message : String(e), 'error');
  }
}
</script>

<template>
  <section aria-labelledby="spotify-devices-heading">
    <h2 id="spotify-devices-heading" class="mb-2 text-lg font-semibold">Devices</h2>
    <template v-if="devices.length">
      <p class="mb-2 text-xs text-zinc-500">
        Set each device's audio quality, Lossless included, in the Spotify app.
      </p>
      <ul class="space-y-2">
        <li
          v-for="d in devices"
          :key="d.id"
          class="flex items-center gap-3 rounded-xl border border-zinc-200 p-3 dark:border-zinc-800"
          :class="{ 'ring-2 ring-accent': d.active, 'opacity-50': d.restricted }"
          :data-device="d.id"
        >
          <component :is="spotifyDeviceIcon(d.type)" class="h-5 w-5 shrink-0" aria-hidden="true" />
          <div class="min-w-0 flex-1">
            <p class="flex items-center gap-2 truncate text-sm font-medium">
              {{ d.name }}
              <span
                v-if="d.soloist"
                class="rounded-full bg-zinc-500/15 px-2 py-0.5 text-[11px] font-normal"
                >Soloist</span
              >
            </p>
            <p class="truncate text-xs text-zinc-500">
              {{ d.type }}<template v-if="d.active"> · playing here</template
              ><template v-if="note(d)"> · {{ note(d) }}</template
              ><template v-if="d.restricted"> · can't be controlled from here</template>
            </p>
          </div>
          <button
            v-if="!d.active"
            type="button"
            class="rounded-full border border-zinc-300 px-4 py-1.5 text-sm hover:bg-zinc-500/10 disabled:opacity-50 dark:border-zinc-700"
            :disabled="d.restricted"
            :aria-label="`Play on ${d.name}`"
            @click="playHere(d)"
          >
            Play here
          </button>
        </li>
      </ul>
    </template>
    <p v-else-if="loading && error" class="text-sm text-red-600 dark:text-red-400">
      {{ error }}
    </p>
    <LoadingSpinner v-else-if="loading" />
    <p v-else class="text-sm text-zinc-500">
      No Spotify Connect devices. Open Spotify on a device, or wake the speaker, to see it here.
    </p>
  </section>
</template>
