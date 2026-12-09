<script setup lang="ts">
import { computed, ref } from 'vue';
import ModalDialog from '@/components/common/ModalDialog.vue';
import { useSpotifyLibrary } from '@/composables/useSpotifyLibrary';
import { shrinkToJpegBase64 } from '@/lib/playlistCover';

// Edits the name, description and cover of a playlist the account owns, starting from the current
// values and sending only what changed. A failed details call keeps the dialog open, with the error
// toasted; a failed cover keeps it open with the error shown, and a retry sends only the cover
// when the details were saved.
const props = defineProps<{ uri: string; name: string; description: string }>();
const emit = defineEmits<{ close: [] }>();
const library = useSpotifyLibrary();

const maxName = 100;
const name = ref(props.name);
const description = ref(props.description);
const busy = ref(false);
// What the playlist holds now: the props, until the details are saved ahead of a failed cover.
const savedName = ref(props.name);
const savedDescription = ref(props.description);
const cover = ref('');
const coverError = ref('');
const picking = ref(false);

// Spotify counts characters, not UTF-16 units.
const nameLength = computed(() => [...name.value.trim()].length);
const nameValid = computed(() => nameLength.value >= 1 && nameLength.value <= maxName);
const changes = computed(() => {
  const c: { name?: string; description?: string } = {};
  if (name.value.trim() !== savedName.value) c.name = name.value.trim();
  if (description.value !== savedDescription.value) c.description = description.value;
  return c;
});
const canSave = computed(
  () => nameValid.value && (Object.keys(changes.value).length > 0 || cover.value !== ''),
);

async function pickCover(e: Event) {
  const input = e.target as HTMLInputElement;
  const file = input.files?.[0];
  // Cancelling the picker keeps the cover picked before, if any.
  if (!file) return;
  picking.value = true;
  coverError.value = '';
  try {
    cover.value = await shrinkToJpegBase64(file);
  } catch (err) {
    cover.value = '';
    coverError.value = err instanceof Error ? err.message : String(err);
  } finally {
    picking.value = false;
    // So that picking the same file again fires a change.
    input.value = '';
  }
}

async function save() {
  if (!canSave.value || busy.value || picking.value) return;
  busy.value = true;
  coverError.value = '';
  const result = await library.updatePlaylist(props.uri, changes.value, cover.value || undefined);
  busy.value = false;
  if (result.textSaved) {
    savedName.value = name.value.trim();
    savedDescription.value = description.value;
  }
  if (result.coverError) coverError.value = result.coverError;
  if (result.ok) emit('close');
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
        <div class="flex flex-col gap-2 text-sm">
          <span class="text-zinc-500">Cover</span>
          <div class="flex items-center gap-3">
            <img
              v-if="cover"
              :src="'data:image/jpeg;base64,' + cover"
              alt="New cover preview"
              class="size-16 rounded-md object-cover"
              data-testid="spotify-playlist-cover-preview"
            />
            <label
              class="dialog-button cursor-pointer border border-zinc-300 hover:bg-zinc-500/10 dark:border-zinc-700"
            >
              Change cover
              <input
                type="file"
                accept="image/*"
                class="sr-only"
                data-testid="spotify-playlist-cover"
                @change="pickCover"
              />
            </label>
          </div>
          <span v-if="coverError" class="text-xs text-red-500" role="alert">{{ coverError }}</span>
        </div>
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
            :disabled="!canSave || busy || picking"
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
