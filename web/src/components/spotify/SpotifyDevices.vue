<script setup lang="ts">
import { onBeforeUnmount, onMounted, ref, watch } from 'vue';
import { useRoute } from 'vue-router';
import LoadingSpinner from '@/components/common/LoadingSpinner.vue';
import SoloistStatus from '@/components/spotify/SoloistStatus.vue';
import { useSpotifyOutputs } from '@/composables/useSpotifyOutputs';
import { spotifyDeviceIcon } from '@/lib/deviceIcon';
import { useSpotifyStore } from '@/stores/spotify';

// The Devices page's Spotify section: the account's Connect devices as outputs, as the output
// picker lists them, and what the Soloist needs. Shown in the desktop app only.
const spotify = useSpotifyStore();
// Watched as by a page, so the devices are fresh, as in the output picker while it's open.
let unwatch: (() => void) | undefined;
onMounted(() => (unwatch = spotify.watch('page')));
onBeforeUnmount(() => unwatch?.());

// The Spotify page's "Devices" link lands on #spotify. The section shows once the Spotify state
// is in, which may be after the page opened, so it is scrolled to when it first appears.
const route = useRoute();
const section = ref<HTMLElement>();
const stop = watch(section, (el) => {
  if (!el || route.hash !== '#spotify') return;
  el.scrollIntoView({ block: 'start' });
  stop();
});
const { show, rows, selected, offered, note, pick, pickable, label, shownName, nameTitle } =
  useSpotifyOutputs();
</script>

<template>
  <section
    v-if="spotify.state"
    id="spotify"
    ref="section"
    class="scroll-mt-4 space-y-3"
    aria-labelledby="spotify-devices-heading"
  >
    <div>
      <h2 id="spotify-devices-heading" class="text-lg font-semibold">Spotify Connect</h2>
      <p v-if="show && rows.length" class="text-xs text-zinc-500">
        Set each device's audio quality, Lossless included, in the Spotify app.
      </p>
    </div>
    <template v-if="show">
      <!-- While loading, the list hasn't been fetched yet: a fetch that failed shows its error
           where the spinner would be, never "no devices" for a list that isn't there. Both come
           before the rows, as a row for the device that plays exists before the list does. -->
      <p
        v-if="spotify.devicesLoading && spotify.account?.error"
        class="text-sm text-red-600 dark:text-red-400"
      >
        {{ spotify.account.error }}
      </p>
      <LoadingSpinner v-else-if="spotify.devicesLoading" />
      <ul v-else-if="rows.length" class="space-y-2">
        <li
          v-for="d in rows"
          :key="d.id"
          class="flex items-center gap-4 rounded-xl bg-zinc-500/5 p-4"
          :class="{ 'ring-2 ring-accent': selected(d), 'opacity-60': !pickable(d) }"
          :data-device="d.id"
        >
          <component :is="spotifyDeviceIcon(d.type)" class="h-6 w-6 shrink-0" aria-hidden="true" />
          <div class="min-w-0 flex-1">
            <p class="truncate font-medium">
              <span :title="nameTitle(d)">{{ shownName(d) }}</span>
            </p>
            <p class="truncate text-xs text-zinc-500">{{ note(d) }}</p>
          </div>
          <button
            v-if="offered(d)"
            type="button"
            class="inline-flex items-center gap-1.5 rounded-full border border-zinc-300 px-3 py-1 text-sm hover:bg-zinc-500/10 disabled:opacity-50 disabled:hover:bg-transparent dark:border-zinc-700"
            :disabled="!pickable(d)"
            :aria-label="label(d)"
            @click="pick(d)"
          >
            Use
          </button>
        </li>
      </ul>
      <p v-else class="text-sm text-zinc-500">
        No Spotify Connect devices. Open Spotify on a device, or wake the speaker, to see it here.
      </p>
      <p
        v-if="spotify.account?.error && !spotify.devicesLoading"
        class="text-sm text-red-600 dark:text-red-400"
      >
        {{ spotify.account.error }}
      </p>
    </template>
    <p v-else class="text-sm text-zinc-500">
      Connect your Spotify account in
      <RouterLink :to="{ name: 'settings', hash: '#spotify' }" class="underline"
        >Spotify settings</RouterLink
      >
      to list its devices and move playback between them.
    </p>
    <SoloistStatus
      :status="spotify.state.soloist"
      :listed="show && spotify.devices.some((d) => d.soloist)"
    />
  </section>
</template>
