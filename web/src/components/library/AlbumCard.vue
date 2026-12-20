<script setup lang="ts">
import { computed } from 'vue';
import type { AlbumSummary } from '@/api/types';
import CardPlayButton from '@/components/common/CardPlayButton.vue';
import CoverArt from '@/components/common/CoverArt.vue';
import FormatBadge from '@/components/common/FormatBadge.vue';
import ZipBadge from '@/components/common/ZipBadge.vue';
import { usePlayback } from '@/composables/usePlayback';
import { usePlayerStore } from '@/stores/player';

const props = defineProps<{ album: AlbumSummary }>();
const pb = usePlayback();
const player = usePlayerStore();

// Whether this album is the one the selected player has loaded: its Play button then pauses and
// resumes it instead of starting it again.
const state = computed<'idle' | 'playing' | 'paused'>(() => {
  if (player.external || player.track?.albumId !== props.album.id) return 'idle';
  const st = player.session?.state;
  return st === 'playing' || st === 'loading' ? 'playing' : st === 'paused' ? 'paused' : 'idle';
});

function onPlay() {
  if (state.value === 'playing') void pb.pause();
  else if (state.value === 'paused') void pb.toggle();
  else void pb.enqueue({ albumId: props.album.id });
}
</script>

<template>
  <div class="group relative isolate min-w-0">
    <!-- The hover background reaches past the card, so the cover keeps its size and place. -->
    <div
      class="pointer-events-none absolute -inset-2 -z-10 rounded-lg transition-colors group-hover:bg-zinc-500/10"
      aria-hidden="true"
    />
    <!-- The Play button sits on the cover, whatever height the text and badges below take. -->
    <div class="relative">
      <RouterLink :to="{ name: 'album', params: { id: album.id } }" class="block rounded-md">
        <CoverArt
          :artwork-id="album.artwork?.id"
          :artwork-version="album.artwork?.version"
          :alt="`Cover of ${album.title}`"
          class="shadow-sm"
        />
      </RouterLink>
      <CardPlayButton class="right-2 bottom-2" :name="album.title" :state="state" @click="onPlay" />
    </div>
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
