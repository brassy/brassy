<script setup lang="ts">
import { AudioLines } from '@lucide/vue';
import { computed } from 'vue';
import type { Track } from '@/api/types';
import FormatBadge from '@/components/common/FormatBadge.vue';
import PlayMenu from '@/components/common/PlayMenu.vue';
import StarButton from '@/components/common/StarButton.vue';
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
    <li
      v-for="(t, i) in props.tracks"
      :key="`${t.id}-${i}`"
      class="group flex items-center gap-3 rounded px-2 py-2 hover:bg-zinc-500/10"
      :class="{ 'text-accent': t.id === currentId }"
      @dblclick="emit('play', i)"
    >
      <button
        type="button"
        class="w-8 shrink-0 text-right text-sm text-zinc-500 tabular-nums"
        :aria-label="`Play ${t.title}`"
        @click="emit('play', i)"
      >
        <AudioLines
          v-if="t.id === currentId"
          class="ml-auto h-4 w-4 text-accent"
          aria-hidden="true"
        />
        <span v-else-if="showNumber && t.trackNo" class="group-hover:hidden">{{ t.trackNo }}</span>
        <span v-else class="group-hover:hidden">{{ i + 1 }}</span>
        <span
          v-if="t.id !== currentId"
          class="hidden text-zinc-700 group-hover:inline dark:text-zinc-200"
          >▶</span
        >
      </button>
      <div class="min-w-0 flex-1">
        <p
          class="truncate text-sm"
          :title="t.relPath ? `${t.title}\n${t.relPath.split('/').pop()}` : t.title"
        >
          {{ t.title }}
        </p>
        <p v-if="showArtist || showAlbum" class="truncate text-xs text-zinc-500">
          <span v-if="showArtist">{{ t.artist }}</span>
          <span v-if="showArtist && showAlbum && t.album"> · </span>
          <RouterLink
            v-if="showAlbum && t.albumId"
            :to="{ name: 'album', params: { id: t.albumId } }"
            class="hover:underline"
            >{{ t.album }}</RouterLink
          >
        </p>
      </div>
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
      <span class="w-12 shrink-0 text-right text-sm text-zinc-500 tabular-nums">{{
        formatDuration(t.durationMs)
      }}</span>
      <PlayMenu :source="{ trackIds: [t.id] }" :label="t.title" :file-info="t.id" />
    </li>
  </ol>
</template>
