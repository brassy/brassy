<script setup lang="ts">
import { useQuery } from '@tanstack/vue-query';
import { computed } from 'vue';
import { api } from '@/api/client';
import CoverArt from '@/components/common/CoverArt.vue';
import EmptyState from '@/components/common/EmptyState.vue';
import FormatBadge from '@/components/common/FormatBadge.vue';
import StarButton from '@/components/common/StarButton.vue';
import ZipBadge from '@/components/common/ZipBadge.vue';
import TrackDetails from '@/components/library/TrackDetails.vue';
import { archiveName } from '@/lib/archive';
import { formatQuality, isHiRes } from '@/lib/format';
import { useDevicesStore } from '@/stores/devices';
import { usePlayerStore } from '@/stores/player';

const player = usePlayerStore();
const devices = useDevicesStore();
const t = computed(() => player.track);
// The session's copy of the track is not refreshed when it is starred, so ask for it.
const trackId = computed(() => t.value?.id ?? 0);
const current = useQuery({
  queryKey: computed(() => ['track', trackId.value]),
  queryFn: () => api.track(trackId.value),
  enabled: computed(() => trackId.value > 0),
});
const starred = computed(() => !!(current.data.value ?? t.value)?.starredAt);
const deviceName = computed(() =>
  devices.isBrowserActive ? 'This browser' : (devices.active?.name ?? ''),
);
/** The full track, with its path, once loaded; the session's copy until then. */
const details = computed(() => current.data.value ?? t.value);
const archive = computed(() => archiveName(t.value?.relPath));
</script>

<template>
  <div class="p-4 md:p-8">
    <EmptyState v-if="!t" title="Nothing is playing" message="Pick an album and press play." />
    <div
      v-else
      class="mx-auto grid max-w-5xl items-center gap-8 md:grid-cols-[minmax(0,1fr)_minmax(0,1fr)]"
    >
      <CoverArt
        :artwork-id="t.artwork?.id"
        :size="1200"
        :alt="`Cover of ${t.album}`"
        class="w-full shadow-2xl"
        rounded="rounded-xl"
      />
      <div class="min-w-0">
        <p class="text-xs font-semibold tracking-wider text-zinc-500 uppercase">
          Playing on {{ deviceName }}
        </p>
        <div class="mt-2 flex items-start gap-2">
          <h1 class="text-3xl font-bold tracking-tight break-words">{{ t.title }}</h1>
          <StarButton kind="track" :id="t.id" :starred="starred" :label="t.title" class="mt-0.5" />
        </div>
        <p class="mt-1 text-lg text-zinc-500">
          <template v-if="details?.artists?.length">
            <template v-for="(a, i) in details.artists" :key="a.id">
              <span v-if="i > 0">, </span>
              <RouterLink
                :to="{ name: 'artist', params: { id: a.id } }"
                class="hover:text-zinc-800 hover:underline dark:hover:text-zinc-200"
                >{{ a.name }}</RouterLink
              >
            </template>
          </template>
          <template v-else>{{ t.artist }}</template>
        </p>
        <RouterLink
          v-if="t.albumId"
          :to="{ name: 'album', params: { id: t.albumId } }"
          class="text-sm hover:underline"
          >{{ t.album }}</RouterLink
        >
        <div class="mt-4 flex flex-wrap gap-2">
          <FormatBadge :label="formatQuality(t)" :hires="isHiRes(t)" />
          <span
            class="rounded bg-emerald-500/15 px-1.5 py-0.5 text-[10px] font-semibold tracking-wide text-emerald-600 uppercase ring-1 ring-emerald-500/30 dark:text-emerald-300"
            >bit-perfect</span
          >
          <ZipBadge v-if="archive" :archive="archive" />
          <span
            v-if="player.session?.gapless"
            class="rounded bg-sky-500/15 px-1.5 py-0.5 text-[10px] font-semibold tracking-wide text-sky-600 uppercase ring-1 ring-sky-500/30 dark:text-sky-300"
            >gapless</span
          >
        </div>
        <TrackDetails v-if="details" :track="details" class="mt-6" />
        <p v-if="player.session?.error" class="mt-4 text-sm text-red-500">
          {{ player.session.error }}
        </p>
      </div>
    </div>
  </div>
</template>
