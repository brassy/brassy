<script setup lang="ts">
import { ListMusic, Plus } from '@lucide/vue';
import { computed, ref } from 'vue';
import type { QueueSource } from '@/api/types';
import ModalDialog from '@/components/common/ModalDialog.vue';
import { usePlaylists } from '@/composables/usePlaylists';

const props = defineProps<{ source: QueueSource; label: string }>();
const emit = defineEmits<{ close: [] }>();
const playlists = usePlaylists();
// Imported playlists are read-only, and a playlist is not offered as its own target.
const targets = computed(() =>
  (playlists.list.data.value?.items ?? []).filter(
    (p) => !p.readOnly && !('playlistId' in props.source && props.source.playlistId === p.id),
  ),
);
const newName = ref('');
const busy = ref(false);

async function addTo(id: number) {
  busy.value = true;
  if (await playlists.add(id, props.source)) emit('close');
  busy.value = false;
}
async function create() {
  const name = newName.value.trim();
  if (!name) return;
  busy.value = true;
  if (await playlists.create(name, props.source)) emit('close');
  busy.value = false;
}
</script>

<template>
  <ModalDialog :title="`Add “${label}” to a playlist`" @close="emit('close')">
    <ul v-if="targets.length" class="-mx-2 mb-4 max-h-72 overflow-y-auto">
      <li v-for="p in targets" :key="p.id">
        <button
          type="button"
          class="flex w-full items-center gap-3 rounded-lg px-2 py-2 text-left text-sm hover:bg-zinc-500/10 disabled:opacity-50"
          :disabled="busy"
          @click="addTo(p.id)"
        >
          <ListMusic class="h-4 w-4 shrink-0 text-zinc-500" aria-hidden="true" />
          <span class="flex-1 truncate">{{ p.name }}</span>
          <span class="text-xs text-zinc-500 tabular-nums">{{ p.trackCount }}</span>
        </button>
      </li>
    </ul>
    <p v-else-if="!playlists.list.isPending.value" class="mb-4 text-sm text-zinc-500">
      No playlists yet. Name a new one below.
    </p>
    <form class="flex gap-2" @submit.prevent="create">
      <input
        v-model="newName"
        type="text"
        maxlength="200"
        placeholder="New playlist"
        aria-label="New playlist name"
        class="min-w-0 flex-1 rounded-lg border border-zinc-300 bg-transparent px-3 py-1.5 text-sm dark:border-zinc-700"
      />
      <button
        type="submit"
        class="inline-flex items-center gap-1 rounded-full bg-accent px-4 py-1.5 text-sm font-semibold text-zinc-950 hover:brightness-110 disabled:opacity-50"
        :disabled="busy || !newName.trim()"
      >
        <Plus class="h-4 w-4" aria-hidden="true" /> Create
      </button>
    </form>
  </ModalDialog>
</template>
