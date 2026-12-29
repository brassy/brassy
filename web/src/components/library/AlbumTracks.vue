<script setup lang="ts">
import { computed } from 'vue';
import type { Album } from '@/api/types';
import TrackList from '@/components/library/TrackList.vue';
import { usePlayback } from '@/composables/usePlayback';

// An album's tracks, by disc when it has several. A click plays the album from that track.
const props = defineProps<{ album: Album }>();
const pb = usePlayback();
const multiDisc = computed(() => props.album.discs.length > 1);

function offset(discIndex: number): number {
  return props.album.discs.slice(0, discIndex).reduce((n, d) => n + d.tracks.length, 0);
}
function playFrom(index: number) {
  void pb.enqueue({ albumId: props.album.id }, 'replace', true, index);
}
</script>

<template>
  <div class="space-y-8">
    <section v-for="(disc, di) in album.discs" :key="disc.number">
      <h2 v-if="multiDisc" class="mb-2 text-sm font-semibold text-zinc-500">
        Disc {{ disc.number }}
      </h2>
      <TrackList
        :tracks="disc.tracks"
        :show-artist="album.compilation || disc.tracks.some((t) => t.artist !== album.albumArtist)"
        @play="playFrom(offset(di) + $event)"
      />
    </section>
  </div>
</template>
