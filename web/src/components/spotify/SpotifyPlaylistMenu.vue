<script setup lang="ts">
import { EllipsisVertical, Pencil, Trash2 } from '@lucide/vue';
import { ref } from 'vue';
import ModalDialog from '@/components/common/ModalDialog.vue';
import SpotifyPlaylistEditDialog from '@/components/spotify/SpotifyPlaylistEditDialog.vue';
import { usePopup } from '@/composables/usePopup';
import { useSpotifyLibrary } from '@/composables/useSpotifyLibrary';

// The header menu of a playlist the account owns: Edit details and Delete playlist. deleted is
// emitted once Spotify has removed it from the library.
const props = defineProps<{ uri: string; name: string; description: string }>();
const emit = defineEmits<{ deleted: [] }>();
const library = useSpotifyLibrary();
const editing = ref(false);
const confirming = ref(false);
const busy = ref(false);
const root = ref<HTMLElement>();
const button = ref<HTMLButtonElement>();
const { open, close, toggle } = usePopup(root, button);

function edit() {
  close();
  editing.value = true;
}
function ask() {
  close();
  confirming.value = true;
}
async function remove() {
  busy.value = true;
  const ok = await library.deletePlaylist(props.uri);
  busy.value = false;
  if (!ok) return;
  confirming.value = false;
  emit('deleted');
}
</script>

<template>
  <div ref="root" class="relative">
    <button
      ref="button"
      type="button"
      class="inline-flex h-8 w-8 items-center justify-center rounded-full border border-zinc-300 text-zinc-500 hover:bg-zinc-500/10 dark:border-zinc-700"
      :aria-label="`More actions for ${name}`"
      aria-haspopup="menu"
      :aria-expanded="open"
      data-testid="spotify-playlist-menu"
      @click="toggle"
    >
      <EllipsisVertical class="h-4 w-4" aria-hidden="true" />
    </button>
    <div v-if="open" role="menu" class="menu-panel left-0 w-48">
      <button role="menuitem" class="menu-item" data-testid="spotify-playlist-edit" @click="edit">
        <Pencil class="h-4 w-4" aria-hidden="true" /> Edit details
      </button>
      <button role="menuitem" class="menu-item" data-testid="spotify-playlist-delete" @click="ask">
        <Trash2 class="h-4 w-4" aria-hidden="true" /> Delete playlist
      </button>
    </div>
    <SpotifyPlaylistEditDialog
      v-if="editing"
      :uri="uri"
      :name="name"
      :description="description"
      @close="editing = false"
    />
    <Teleport v-if="confirming" to="body">
      <ModalDialog title="Delete playlist" @close="confirming = false">
        <p class="mb-4 text-sm">Remove “{{ name }}” from your library?</p>
        <div class="flex justify-end gap-2">
          <button type="button" class="dialog-button" @click="confirming = false">Cancel</button>
          <button
            type="button"
            class="dialog-button bg-red-600 font-semibold text-white hover:brightness-110 disabled:opacity-50"
            :disabled="busy"
            data-testid="spotify-playlist-delete-confirm"
            @click="remove"
          >
            Delete
          </button>
        </div>
      </ModalDialog>
    </Teleport>
  </div>
</template>

<style scoped>
@reference '../../styles/main.css';
.dialog-button {
  @apply rounded-full px-4 py-1.5 text-sm hover:bg-zinc-500/10;
}
</style>
