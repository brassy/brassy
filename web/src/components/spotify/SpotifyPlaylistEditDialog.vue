<script setup lang="ts">
import { computed, ref } from 'vue';
import ModalDialog from '@/components/common/ModalDialog.vue';
import { useSpotifyLibrary } from '@/composables/useSpotifyLibrary';

// Edits the name, description and visibility of a playlist the account owns, starting from the
// current values and sending only what changed. A failure keeps the dialog open, with the error
// toasted.
const props = defineProps<{ uri: string; name: string; description: string }>();
const emit = defineEmits<{ close: [] }>();
const library = useSpotifyLibrary();

const maxName = 100;
const name = ref(props.name);
const description = ref(props.description);
const busy = ref(false);

// Spotify counts characters, not UTF-16 units.
const nameLength = computed(() => [...name.value.trim()].length);
const nameValid = computed(() => nameLength.value >= 1 && nameLength.value <= maxName);
const changes = computed(() => {
  const c: { name?: string; description?: string } = {};
  if (name.value.trim() !== props.name) c.name = name.value.trim();
  if (description.value !== props.description) c.description = description.value;
  return c;
});
const canSave = computed(() => nameValid.value && Object.keys(changes.value).length > 0);

async function save() {
  if (!canSave.value || busy.value) return;
  busy.value = true;
  const ok = await library.updatePlaylist(props.uri, changes.value);
  busy.value = false;
  if (ok) emit('close');
}
</script>

<template>
  <Teleport to="body">
    <ModalDialog title="Edit playlist details" @close="emit('close')">
      <form class="flex flex-col gap-4" @submit.prevent="save">
        <label class="flex flex-col gap-1 text-sm">
          <span class="text-zinc-500">Name</span>
          <input
            v-model="name"
            type="text"
            autofocus
            class="rounded-lg border border-zinc-300 bg-transparent px-3 py-2 dark:border-zinc-700"
            :aria-invalid="!nameValid"
            data-testid="spotify-playlist-name"
          />
          <span v-if="nameLength > maxName" class="text-xs text-red-500" role="alert">
            The name takes at most {{ maxName }} characters.
          </span>
        </label>
        <label class="flex flex-col gap-1 text-sm">
          <span class="text-zinc-500">Description</span>
          <textarea
            v-model="description"
            rows="3"
            class="rounded-lg border border-zinc-300 bg-transparent px-3 py-2 dark:border-zinc-700"
            data-testid="spotify-playlist-description"
          />
        </label>
        <!-- Spotify's update call does not apply the public flag for this app (a 200 that changes
             nothing), so visibility is set in the Spotify app. -->
        <p class="text-xs text-zinc-500">Set who can see this playlist in the Spotify app.</p>
        <div class="flex justify-end gap-2">
          <button type="button" class="dialog-button hover:bg-zinc-500/10" @click="emit('close')">
            Cancel
          </button>
          <button
            type="submit"
            class="dialog-button bg-accent font-semibold text-zinc-950 hover:brightness-110 disabled:opacity-50"
            :disabled="!canSave || busy"
            data-testid="spotify-playlist-save"
          >
            Save
          </button>
        </div>
      </form>
    </ModalDialog>
  </Teleport>
</template>

<style scoped>
@reference '../../styles/main.css';
.dialog-button {
  @apply rounded-full px-4 py-1.5 text-sm;
}
</style>
