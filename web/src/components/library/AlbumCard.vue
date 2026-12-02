<script setup lang="ts">
import { Play } from '@lucide/vue';
import type { AlbumSummary } from '@/api/types';
import CoverArt from '@/components/common/CoverArt.vue';
import FormatBadge from '@/components/common/FormatBadge.vue';
import ZipBadge from '@/components/common/ZipBadge.vue';
import { usePlayback } from '@/composables/usePlayback';

const props = defineProps<{ album: AlbumSummary }>();
const pb = usePlayback();
</script>

<template>
  <div class="group relative isolate min-w-0">
    <!-- The hover background reaches past the card, so the cover keeps its size and place. -->
    <div
      class="pointer-events-none absolute -inset-2 -z-10 rounded-lg transition-colors group-hover:bg-zinc-500/10"
      aria-hidden="true"
    />
    <RouterLink :to="{ name: 'album', params: { id: album.id } }" class="block rounded-md">
      <CoverArt
        :artwork-id="album.artwork?.id"
        :alt="`Cover of ${album.title}`"
        class="shadow-sm"
      />
    </RouterLink>
    <button
      type="button"
      class="absolute right-2 bottom-[4.25rem] flex h-10 w-10 translate-y-1 items-center justify-center rounded-full bg-accent text-zinc-950 opacity-0 shadow-lg transition group-hover:translate-y-0 group-hover:opacity-100 focus-visible:opacity-100"
      :aria-label="`Play ${album.title}`"
      @click="pb.enqueue({ albumId: props.album.id })"
    >
      <Play class="h-5 w-5 fill-current" aria-hidden="true" />
    </button>
    <div class="mt-2 min-w-0">
      <RouterLink
        :to="{ name: 'album', params: { id: album.id } }"
        class="block truncate text-sm font-medium hover:underline"
        :title="album.title"
        >{{ album.title }}</RouterLink
      >
      <p class="truncate text-xs text-zinc-500" :title="album.albumArtist">
        {{ album.albumArtist }}<span v-if="album.year"> · {{ album.year }}</span>
      </p>
      <div class="mt-1 flex flex-wrap gap-1">
        <FormatBadge :label="album.bestFormat" />
        <ZipBadge v-if="album.inArchive" />
      </div>
    </div>
  </div>
</template>
