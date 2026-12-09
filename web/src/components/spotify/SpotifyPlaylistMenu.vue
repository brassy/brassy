<script setup lang="ts">
import { EllipsisVertical, Pencil, Trash2 } from '@lucide/vue';
import { onBeforeUnmount, ref, watch } from 'vue';
import ModalDialog from '@/components/common/ModalDialog.vue';
import SpotifyPlaylistEditDialog from '@/components/spotify/SpotifyPlaylistEditDialog.vue';
import { useSpotifyLibrary } from '@/composables/useSpotifyLibrary';

// The header menu of a playlist the account owns: Edit details and Delete playlist. deleted is
// emitted once Spotify has removed it from the library.
const props = defineProps<{ uri: string; name: string; description: string; isPublic: boolean }>();
const emit = defineEmits<{ deleted: [] }>();
const library = useSpotifyLibrary();
const open = ref(false);
const editing = ref(false);
const confirming = ref(false);
const busy = ref(false);
const root = ref<HTMLElement>();
const button = ref<HTMLButtonElement>();

function outside(e: MouseEvent) {
  if (root.value && !root.value.contains(e.target as Node)) open.value = false;
}
function escape(e: KeyboardEvent) {
  if (e.key !== 'Escape') return;
  open.value = false;
  button.value?.focus();
}
function unlisten() {
  document.removeEventListener('click', outside);
  document.removeEventListener('keydown', escape);
}
watch(open, (now) => {
  if (!now) return unlisten();
  document.addEventListener('click', outside);
  document.addEventListener('keydown', escape);
});
onBeforeUnmount(unlisten);

function edit() {
  open.value = false;
  editing.value = true;
}
function ask() {
  open.value = false;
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
      @click="open = !open"
    >
      <EllipsisVertical class="h-4 w-4" aria-hidden="true" />
    </button>
    <div
      v-if="open"
      role="menu"
      class="absolute left-0 z-30 mt-1 w-48 overflow-hidden rounded-lg border border-zinc-200 bg-white py-1 text-sm shadow-xl dark:border-zinc-700 dark:bg-zinc-900"
    >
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
      :is-public="isPublic"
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
.menu-item {
  @apply flex w-full items-center gap-3 px-3 py-2 text-left hover:bg-zinc-100 dark:hover:bg-zinc-800;
}
.dialog-button {
  @apply rounded-full px-4 py-1.5 text-sm hover:bg-zinc-500/10;
}
</style>
