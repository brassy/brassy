<script setup lang="ts">
import { useQuery } from '@tanstack/vue-query';
import { computed } from 'vue';
import { api } from '@/api/client';
import CoverArt from '@/components/common/CoverArt.vue';
import EmptyState from '@/components/common/EmptyState.vue';
import FormatBadge from '@/components/common/FormatBadge.vue';
import CopyButton from '@/components/common/CopyButton.vue';
import RatingStars from '@/components/common/RatingStars.vue';
import StarButton from '@/components/common/StarButton.vue';
import ZipBadge from '@/components/common/ZipBadge.vue';
import AlbumTracks from '@/components/library/AlbumTracks.vue';
import { archiveName } from '@/lib/archive';
import { formatBytes, formatQuality, headingSize, isHiRes } from '@/lib/format';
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
const albumId = computed(() => t.value?.albumId ?? 0);
const albumQuery = useQuery({
  queryKey: computed(() => ['album', albumId.value]),
  queryFn: () => api.album(albumId.value),
  enabled: computed(() => albumId.value > 0),
});
/** The playing track's album, when it has other tracks to list. */
const album = computed(() => {
  const a = albumId.value > 0 ? albumQuery.data.value : undefined;
  return a && a.discs.reduce((n, d) => n + d.tracks.length, 0) > 1 ? a : undefined;
});
const starred = computed(() => !!(current.data.value ?? t.value)?.starredAt);
const rating = computed(() => (current.data.value ?? t.value)?.rating ?? 0);
/** What the player is doing, for the line above the title. */
const status = computed(() => {
  if (player.external)
    return player.external.state === 'paused'
      ? 'Paused in another app on'
      : 'Playing from another app on';
  switch (player.session?.state) {
    case 'playing':
    case 'loading':
      return 'Playing on';
    case 'paused':
      return 'Paused on';
    default:
      return 'Stopped on';
  }
});
const deviceName = computed(() =>
  devices.isLocalActive ? devices.localLabel : (devices.active?.name ?? ''),
);
const archive = computed(() => archiveName(t.value?.relPath));
/** The full path on the server, once the track is loaded; the copy button copies it. */
const fullPath = computed(() => current.data.value?.path ?? t.value?.relPath ?? '');
const rows = computed(() => {
  const x = t.value;
  if (!x) return [];
  return [
    ['Codec', x.codec.toUpperCase()],
    ['Container', x.container],
    [
      'Sample rate',
      x.sampleRate ? `${(x.sampleRate / 1000).toFixed(x.sampleRate % 1000 ? 1 : 0)} kHz` : '—',
    ],
    ['Bit depth', x.bitDepth ? `${x.bitDepth} bit` : '—'],
    ['Channels', x.channels ? String(x.channels) : '—'],
    ['Bitrate', x.bitrate ? `${x.bitrate} kbps` : '—'],
    ['File size', formatBytes(x.size)],
    ['Path', x.relPath ?? ''],
  ] as const;
});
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
        :artwork-version="t.artwork?.version"
        :size="1200"
        :alt="`Cover of ${t.album}`"
        class="w-full shadow-2xl"
        rounded="rounded-xl"
      />
      <div class="min-w-0">
        <p class="text-xs font-semibold tracking-wider text-zinc-500 uppercase">
          {{ status }} {{ deviceName }}
        </p>
        <div class="mt-2 flex items-start gap-2">
          <h1
            class="min-w-0 font-bold tracking-tight break-words"
            :class="headingSize(t.title).replace('md:text-4xl', '')"
            :title="t.title"
          >
            {{ t.title }}
          </h1>
          <StarButton kind="track" :id="t.id" :starred="starred" :label="t.title" class="mt-0.5" />
        </div>
        <p class="mt-1 text-lg text-zinc-500">{{ t.artist }}</p>
        <RouterLink
          v-if="t.albumId"
          :to="{ name: 'album', params: { id: t.albumId } }"
          class="text-sm hover:underline"
          >{{ t.album }}</RouterLink
        >
        <div class="mt-2">
          <RatingStars kind="track" :id="t.id" :rating="rating" :label="t.title" />
        </div>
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
        <dl class="mt-6 grid grid-cols-[auto_1fr] gap-x-6 gap-y-1.5 text-sm">
          <template v-for="[k, v] in rows" :key="k">
            <dt class="text-zinc-500">{{ k }}</dt>
            <dd v-if="k === 'Path'" class="flex min-w-0 items-center gap-1">
              <span class="min-w-0 truncate" :title="fullPath">{{ v }}</span>
              <CopyButton v-if="fullPath" :text="fullPath" label="path" class="-my-1" />
            </dd>
            <dd v-else class="min-w-0 truncate" :title="v">{{ v }}</dd>
          </template>
        </dl>
        <p v-if="player.session?.error" class="mt-4 text-sm text-red-500">
          {{ player.session.error }}
        </p>
      </div>
    </div>
    <section v-if="t && album" class="mx-auto mt-10 max-w-5xl" data-testid="now-playing-album">
      <h2 class="mb-3 text-lg font-semibold">From this album</h2>
      <AlbumTracks :album="album" />
    </section>
  </div>
</template>
