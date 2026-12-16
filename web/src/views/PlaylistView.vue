<script setup lang="ts">
import {
  AudioLines,
  Download,
  FileMusic,
  GripVertical,
  ListMusic,
  Pencil,
  Play,
  Shuffle,
  Trash2,
  X,
} from '@lucide/vue';
import { useQuery } from '@tanstack/vue-query';
import { computed, ref } from 'vue';
import { useRouter } from 'vue-router';
import { api } from '@/api/client';
import CoverArt from '@/components/common/CoverArt.vue';
import EmptyState from '@/components/common/EmptyState.vue';
import LoadingSpinner from '@/components/common/LoadingSpinner.vue';
import ModalDialog from '@/components/common/ModalDialog.vue';
import PlayMenu from '@/components/common/PlayMenu.vue';
import PlaylistNameDialog from '@/components/playlists/PlaylistNameDialog.vue';
import { usePlayback } from '@/composables/usePlayback';
import { usePlaylists } from '@/composables/usePlaylists';
import { inArchive } from '@/lib/archive';
import { formatDuration, formatLongDuration } from '@/lib/format';
import { usePlayerStore } from '@/stores/player';
import { useToastsStore } from '@/stores/toasts';

const props = defineProps<{ id: string }>();
const playlistId = computed(() => Number(props.id));
const q = useQuery({
  queryKey: computed(() => ['playlist', playlistId.value]),
  queryFn: () => api.playlist(playlistId.value),
});
const playlist = computed(() => q.data.value);
const editable = computed(() => !!playlist.value && !playlist.value.readOnly);
const router = useRouter();
const pb = usePlayback();
const player = usePlayerStore();
const playlists = usePlaylists();
const toasts = useToastsStore();
const renaming = ref(false);
const deleting = ref(false);

function playFrom(index: number) {
  void pb.enqueue({ playlistId: playlistId.value }, 'replace', true, index);
}
async function shuffle() {
  const ids = playlist.value?.tracks.map((t) => t.id) ?? [];
  for (let i = ids.length - 1; i > 0; i--) {
    const j = Math.floor(Math.random() * (i + 1));
    [ids[i], ids[j]] = [ids[j]!, ids[i]!];
  }
  await pb.enqueue({ trackIds: ids });
}
// Exports leave out tracks stored in zip archives, which other players cannot open.
const archived = computed(
  () => playlist.value?.tracks.filter((t) => inArchive(t.relPath)).length ?? 0,
);
function noteArchived() {
  const n = archived.value;
  if (n === 0) return;
  toasts.push(
    n === 1
      ? '1 track is inside a zip archive and was left out of the export'
      : `${n} tracks are inside zip archives and were left out of the export`,
  );
}
async function rename(name: string) {
  renaming.value = false;
  await playlists.rename(playlistId.value, name);
}
async function remove() {
  deleting.value = false;
  if (await playlists.destroy(playlistId.value, playlist.value?.name ?? '')) {
    void router.push({ name: 'playlists' });
  }
}

// Drag and drop reordering, as in the queue.
const dragFrom = ref<number | null>(null);
const dragOver = ref<number | null>(null);
function drop(to: number) {
  const from = dragFrom.value;
  dragFrom.value = dragOver.value = null;
  if (from === null || from === to) return;
  void playlists.move(playlistId.value, from, to);
}
</script>

<template>
  <LoadingSpinner v-if="q.isPending.value" />
  <EmptyState v-else-if="q.isError.value" title="Playlist not found" />
  <article v-else-if="playlist" class="p-4 md:p-8">
    <header class="flex flex-col gap-6 sm:flex-row sm:items-start">
      <CoverArt
        v-if="playlist.artwork"
        :artwork-id="playlist.artwork.id"
        :artwork-version="playlist.artwork.version"
        :size="600"
        alt=""
        class="w-48 shrink-0 shadow-2xl sm:w-56"
        rounded="rounded-lg"
      />
      <div
        v-else
        class="flex aspect-square w-48 shrink-0 items-center justify-center rounded-lg bg-zinc-200 text-zinc-400 sm:w-56 dark:bg-zinc-800"
      >
        <ListMusic class="h-16 w-16" aria-hidden="true" />
      </div>
      <div class="min-w-0">
        <p
          class="flex items-center gap-1 text-xs font-semibold tracking-wider text-zinc-500 uppercase"
        >
          <template v-if="playlist.readOnly">
            <FileMusic class="h-3.5 w-3.5" aria-hidden="true" /> Playlist file · read-only
          </template>
          <template v-else>Playlist</template>
        </p>
        <h1 class="mt-1 text-3xl font-bold tracking-tight break-words md:text-4xl">
          {{ playlist.name }}
        </h1>
        <p v-if="playlist.comment" class="mt-1 text-sm text-zinc-500">{{ playlist.comment }}</p>
        <p class="mt-2 text-sm text-zinc-500">
          {{ playlist.trackCount }} tracks
          <template v-if="playlist.durationMs">
            · {{ formatLongDuration(playlist.durationMs) }}</template
          >
        </p>
        <div class="mt-5 flex flex-wrap items-center gap-3">
          <button
            type="button"
            class="inline-flex items-center gap-2 rounded-full bg-accent px-5 py-2 text-sm font-semibold text-zinc-950 hover:brightness-110 disabled:opacity-50"
            :disabled="playlist.trackCount === 0"
            @click="playFrom(0)"
          >
            <Play class="h-4 w-4 fill-current" aria-hidden="true" /> Play
          </button>
          <button
            type="button"
            class="action disabled:opacity-50"
            :disabled="playlist.trackCount === 0"
            @click="shuffle"
          >
            <Shuffle class="h-4 w-4" aria-hidden="true" /> Shuffle
          </button>
          <PlayMenu
            v-if="playlist.trackCount"
            :source="{ playlistId: playlist.id }"
            :label="playlist.name"
          />
          <button
            v-if="editable"
            type="button"
            class="icon-action"
            aria-label="Rename"
            @click="renaming = true"
          >
            <Pencil class="h-4 w-4" aria-hidden="true" />
          </button>
          <a
            :href="api.playlistExportUrl(playlist.id)"
            class="icon-action"
            aria-label="Export as .m3u8"
            title="Export as .m3u8"
            @click="noteArchived"
          >
            <Download class="h-4 w-4" aria-hidden="true" />
          </a>
          <button
            v-if="editable"
            type="button"
            class="icon-action hover:text-red-500"
            aria-label="Delete playlist"
            @click="deleting = true"
          >
            <Trash2 class="h-4 w-4" aria-hidden="true" />
          </button>
        </div>
      </div>
    </header>

    <EmptyState
      v-if="playlist.tracks.length === 0"
      title="This playlist is empty"
      message="Use Add to playlist on any album, artist, folder or track."
    />
    <ol class="mt-8">
      <li
        v-for="(t, i) in playlist.tracks"
        :key="`${i}-${t.id}`"
        :draggable="editable"
        class="group flex items-center gap-3 rounded-lg px-2 py-1.5 hover:bg-zinc-500/10"
        :class="{
          'text-accent': t.id === player.track?.id,
          'border-t-2 border-accent': dragOver === i && dragFrom !== null && dragFrom > i,
          'border-b-2 border-accent': dragOver === i && dragFrom !== null && dragFrom < i,
        }"
        @dragstart="dragFrom = i"
        @dragover.prevent="dragOver = i"
        @drop.prevent="drop(i)"
        @dragend="dragFrom = dragOver = null"
        @dblclick="playFrom(i)"
      >
        <GripVertical
          v-if="editable"
          class="h-4 w-4 shrink-0 cursor-grab text-zinc-400"
          aria-hidden="true"
        />
        <button
          type="button"
          class="relative w-10 shrink-0"
          :aria-label="`Play ${t.title}`"
          @click="playFrom(i)"
        >
          <CoverArt
            :artwork-id="t.artwork?.id"
            :artwork-version="t.artwork?.version"
            :size="64"
            alt=""
          />
          <AudioLines
            v-if="t.id === player.track?.id"
            class="absolute inset-0 m-auto h-5 w-5 text-white drop-shadow"
            aria-hidden="true"
          />
        </button>
        <div class="min-w-0 flex-1">
          <p class="truncate text-sm">{{ t.title }}</p>
          <p class="truncate text-xs text-zinc-500">
            {{ t.artist }}
            <template v-if="t.albumId">
              ·
              <RouterLink
                :to="{ name: 'album', params: { id: t.albumId } }"
                class="hover:underline"
                >{{ t.album }}</RouterLink
              ></template
            >
          </p>
        </div>
        <span class="text-sm text-zinc-500 tabular-nums">{{ formatDuration(t.durationMs) }}</span>
        <PlayMenu :source="{ trackIds: [t.id] }" :label="t.title" />
        <button
          v-if="editable"
          type="button"
          class="inline-flex h-8 w-8 items-center justify-center rounded-full text-zinc-500 opacity-0 group-hover:opacity-100 hover:bg-zinc-500/15 focus-visible:opacity-100"
          :aria-label="`Remove ${t.title} from the playlist`"
          @click="playlists.remove(playlist.id, [i])"
        >
          <X class="h-4 w-4" aria-hidden="true" />
        </button>
      </li>
    </ol>

    <PlaylistNameDialog
      v-if="renaming"
      title="Rename playlist"
      :initial="playlist.name"
      confirm="Rename"
      @submit="rename"
      @close="renaming = false"
    />
    <ModalDialog v-if="deleting" title="Delete playlist?" @close="deleting = false">
      <p class="text-sm text-zinc-500">
        “{{ playlist.name }}” will be deleted. The tracks stay in your library.
      </p>
      <div class="mt-5 flex justify-end gap-2">
        <button
          type="button"
          class="rounded-full px-4 py-1.5 text-sm hover:bg-zinc-500/10"
          @click="deleting = false"
        >
          Cancel
        </button>
        <button
          type="button"
          class="rounded-full bg-red-600 px-4 py-1.5 text-sm font-semibold text-white hover:bg-red-500"
          @click="remove"
        >
          Delete
        </button>
      </div>
    </ModalDialog>
  </article>
</template>

<style scoped>
@reference '../styles/main.css';
.action {
  @apply inline-flex items-center gap-2 rounded-full border border-zinc-300 px-4 py-2 text-sm font-medium hover:bg-zinc-500/10 dark:border-zinc-700;
}
.icon-action {
  @apply inline-flex h-9 w-9 items-center justify-center rounded-full text-zinc-500 hover:bg-zinc-500/15;
}
</style>
