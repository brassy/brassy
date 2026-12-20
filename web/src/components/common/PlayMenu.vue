<script setup lang="ts">
import { EllipsisVertical, Info, ListEnd, ListMusic, ListPlus, Play } from '@lucide/vue';
import { ref } from 'vue';
import type { QueueSource } from '@/api/types';
import FileInfoDialog from '@/components/library/FileInfoDialog.vue';
import AddToPlaylistDialog from '@/components/playlists/AddToPlaylistDialog.vue';
import { usePlayback } from '@/composables/usePlayback';
import { usePopup } from '@/composables/usePopup';

/** fileInfo, a track id, adds a File info item for that track. */
const props = defineProps<{ source: QueueSource; label?: string; fileInfo?: number }>();
const pb = usePlayback();
const picking = ref(false);
const showingInfo = ref(false);
const root = ref<HTMLElement>();
const button = ref<HTMLButtonElement>();
const { open, close, toggle } = usePopup(root, button);

function act(mode: 'replace' | 'next' | 'append') {
  close();
  void pb.enqueue(props.source, mode);
}
function openFileInfo() {
  close();
  showingInfo.value = true;
}
function addToPlaylist() {
  close();
  picking.value = true;
}
</script>

<template>
  <div ref="root" class="relative">
    <button
      ref="button"
      type="button"
      class="inline-flex h-8 w-8 items-center justify-center rounded-full text-zinc-500 hover:bg-zinc-500/15"
      :aria-label="`More actions for ${label ?? 'item'}`"
      aria-haspopup="menu"
      :aria-expanded="open"
      @click.stop="toggle"
    >
      <EllipsisVertical class="h-4 w-4" aria-hidden="true" />
    </button>
    <div v-if="open" role="menu" class="menu-panel right-0 w-48">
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
