<script setup lang="ts">
import { EllipsisVertical, Info, ListEnd, ListMusic, ListPlus, Play } from '@lucide/vue';
import { onBeforeUnmount, ref } from 'vue';
import type { QueueSource } from '@/api/types';
import FileInfoDialog from '@/components/library/FileInfoDialog.vue';
import AddToPlaylistDialog from '@/components/playlists/AddToPlaylistDialog.vue';
import { usePlayback } from '@/composables/usePlayback';

/** fileInfo, a track id, adds a File info item for that track. */
const props = defineProps<{ source: QueueSource; label?: string; fileInfo?: number }>();
const pb = usePlayback();
const open = ref(false);
const picking = ref(false);
const showingInfo = ref(false);
const root = ref<HTMLElement>();

function close(e: MouseEvent) {
  if (root.value && !root.value.contains(e.target as Node)) open.value = false;
}
function toggle() {
  open.value = !open.value;
  if (open.value) setTimeout(() => document.addEventListener('click', close, { once: false }));
  else document.removeEventListener('click', close);
}
onBeforeUnmount(() => document.removeEventListener('click', close));

function act(mode: 'replace' | 'next' | 'append') {
  open.value = false;
  document.removeEventListener('click', close);
  void pb.enqueue(props.source, mode);
}
function openFileInfo() {
  open.value = false;
  document.removeEventListener('click', close);
  showingInfo.value = true;
}
function addToPlaylist() {
  open.value = false;
  document.removeEventListener('click', close);
  picking.value = true;
}
</script>

<template>
  <div ref="root" class="relative">
    <button
      type="button"
      class="inline-flex h-8 w-8 items-center justify-center rounded-full text-zinc-500 hover:bg-zinc-500/15"
      :aria-label="`More actions for ${label ?? 'item'}`"
      aria-haspopup="menu"
      :aria-expanded="open"
      @click.stop="toggle"
    >
      <EllipsisVertical class="h-4 w-4" aria-hidden="true" />
    </button>
    <div
      v-if="open"
      role="menu"
      class="absolute right-0 z-30 mt-1 w-48 overflow-hidden rounded-lg border border-zinc-200 bg-white py-1 text-sm shadow-xl dark:border-zinc-700 dark:bg-zinc-900"
    >
      <button role="menuitem" class="menu-item" @click="act('replace')">
        <Play class="h-4 w-4" aria-hidden="true" /> Play now
      </button>
      <button role="menuitem" class="menu-item" @click="act('next')">
        <ListPlus class="h-4 w-4" aria-hidden="true" /> Play next
      </button>
      <button role="menuitem" class="menu-item" @click="act('append')">
        <ListEnd class="h-4 w-4" aria-hidden="true" /> Add to queue
      </button>
      <button role="menuitem" class="menu-item" @click="addToPlaylist">
        <ListMusic class="h-4 w-4" aria-hidden="true" /> Add to playlist…
      </button>
      <button v-if="fileInfo" role="menuitem" class="menu-item" @click="openFileInfo">
        <Info class="h-4 w-4" aria-hidden="true" /> File info
      </button>
    </div>
    <AddToPlaylistDialog
      v-if="picking"
      :source="source"
      :label="label ?? 'tracks'"
      @close="picking = false"
    />
    <FileInfoDialog
      v-if="showingInfo && fileInfo"
      :track-id="fileInfo"
      :title="label ?? 'File info'"
      @close="showingInfo = false"
    />
  </div>
</template>

<style scoped>
@reference '../../styles/main.css';
.menu-item {
  @apply flex w-full items-center gap-3 px-3 py-2 text-left hover:bg-zinc-100 dark:hover:bg-zinc-800;
}
</style>
