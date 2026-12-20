<script setup lang="ts">
import { computed } from 'vue';
import type { Track } from '@/api/types';
import FormatBadge from '@/components/common/FormatBadge.vue';
import PlayMenu from '@/components/common/PlayMenu.vue';
import StarButton from '@/components/common/StarButton.vue';
import TrackRow from '@/components/common/TrackRow.vue';
import { formatDuration, formatQuality, isHiRes } from '@/lib/format';
import { usePlayerStore } from '@/stores/player';

const props = withDefaults(
  defineProps<{
    tracks: Track[];
    showAlbum?: boolean;
    showArtist?: boolean;
    showNumber?: boolean;
    showQuality?: boolean;
  }>(),
  { showAlbum: false, showArtist: true, showNumber: true, showQuality: true },
);
const emit = defineEmits<{ play: [index: number] }>();
const player = usePlayerStore();
const currentId = computed(() => player.track?.id);
</script>

<template>
  <ol class="divide-y divide-zinc-200/60 dark:divide-zinc-800/60">
    <TrackRow
      v-for="(t, i) in props.tracks"
      :key="`${t.id}-${i}`"
      :title="t.title"
      :tooltip="t.relPath ? `${t.title}\n${t.relPath.split('/').pop()}` : t.title"
      :number="(showNumber && t.trackNo) || i + 1"
      :current="t.id === currentId"
      :duration-text="formatDuration(t.durationMs)"
      :play-label="`Play ${t.title}`"
      @play="emit('play', i)"
      @dblclick="emit('play', i)"
    >
      <template v-if="showArtist || showAlbum" #subtitle>
        <span v-if="showArtist">{{ t.artist }}</span>
        <span v-if="showArtist && showAlbum && t.album"> · </span>
        <RouterLink
          v-if="showAlbum && t.albumId"
          :to="{ name: 'album', params: { id: t.albumId } }"
          class="hover:underline"
          >{{ t.album }}</RouterLink
        >
      </template>
      <span v-if="showQuality" class="hidden shrink-0 sm:block">
        <FormatBadge :label="formatQuality(t)" :hires="isHiRes(t)" />
      </span>
      <StarButton
        kind="track"
        :id="t.id"
        :starred="!!t.starredAt"
        :label="t.title"
        size="sm"
        :class="
          t.starredAt ? '' : 'sm:opacity-0 sm:group-hover:opacity-100 sm:focus-visible:opacity-100'
        "
      />
      <template #actions>
        <PlayMenu :source="{ trackIds: [t.id] }" :label="t.title" :file-info="t.id" />
      </template>
    </TrackRow>
  </ol>
</template>
