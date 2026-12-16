<script setup lang="ts">
import { AudioLines, GripVertical, ListPlus, Trash2, X } from '@lucide/vue';
import { useInfiniteQuery } from '@tanstack/vue-query';
import { computed, ref, watch } from 'vue';
import { api } from '@/api/client';
import CoverArt from '@/components/common/CoverArt.vue';
import EmptyState from '@/components/common/EmptyState.vue';
import SpotifyQueue from '@/components/spotify/SpotifyQueue.vue';
import PlaylistNameDialog from '@/components/playlists/PlaylistNameDialog.vue';
import { useNowPlayingSource } from '@/composables/useNowPlayingSource';
import { usePlayback } from '@/composables/usePlayback';
import { usePlaylists } from '@/composables/usePlaylists';
import { formatDuration } from '@/lib/format';
import { useDevicesStore } from '@/stores/devices';
import { usePlayerStore } from '@/stores/player';
import { useToastsStore } from '@/stores/toasts';

const devices = useDevicesStore();
const player = usePlayerStore();
const toasts = useToastsStore();
const pb = usePlayback();
// While the bar shows Spotify, the page lists Spotify's queue and Brassy's isn't fetched.
const source = useNowPlayingSource();
const onSpotify = computed(() => source.state.value.kind === 'spotify');
const q = useInfiniteQuery({
  queryKey: computed(() => ['queue', devices.activeId]),
  queryFn: ({ pageParam }) =>
    api.queue(devices.activeId, { limit: 500, cursor: pageParam || undefined }),
  initialPageParam: '',
  getNextPageParam: (last) => last.next ?? undefined,
  staleTime: 0,
  enabled: computed(() => !onSpotify.value),
});
const items = computed(() => q.data.value?.pages.flatMap((p) => p.items) ?? []);
const total = computed(() => q.data.value?.pages[0]?.total ?? 0);
const current = computed(() => player.session?.index ?? -1);

const dragFrom = ref<number | null>(null);
const dragOver = ref<number | null>(null);

async function guard(fn: () => Promise<unknown>) {
  try {
    await fn();
  } catch (e) {
    toasts.push(e instanceof Error ? e.message : String(e), 'error');
  }
}
const clearAll = () => guard(() => api.clearQueue(devices.activeId));
const remove = (pos: number) => guard(() => api.removeFromQueue(devices.activeId, [pos]));

// Saves the whole queue, not only the pages loaded so far.
const playlists = usePlaylists();
const saving = ref(false);
async function saveAsPlaylist(name: string) {
  saving.value = false;
  const ids: number[] = [];
  let cursor: string | undefined;
  try {
    do {
      const page = await api.queue(devices.activeId, { limit: 500, cursor });
      ids.push(...page.items.map((it) => it.track.id));
      cursor = page.next ?? undefined;
    } while (cursor);
  } catch (e) {
    toasts.push(e instanceof Error ? e.message : String(e), 'error');
    return;
  }
  await playlists.create(name, { trackIds: ids });
}

// The edit state belongs to the Brassy list: a swap to Spotify's list ends it.
watch(onSpotify, () => {
  saving.value = false;
  dragFrom.value = dragOver.value = null;
});

function drop(to: number) {
  const from = dragFrom.value;
  dragFrom.value = dragOver.value = null;
  if (from === null || from === to) return;
  void guard(() => api.moveInQueue(devices.activeId, from, to));
}
</script>

<template>
  <div class="p-4 md:p-8">
    <SpotifyQueue v-if="onSpotify" />
    <template v-else>
      <header class="mb-6 flex items-end gap-3">
        <div class="mr-auto">
          <h1 class="text-2xl font-semibold tracking-tight">Queue</h1>
          <p class="text-sm text-zinc-500">{{ total }} tracks</p>
        </div>
        <button
          v-if="total"
          type="button"
          class="inline-flex items-center gap-2 rounded-full border border-zinc-300 px-4 py-1.5 text-sm hover:bg-zinc-500/10 dark:border-zinc-700"
          @click="saving = true"
        >
          <ListPlus class="h-4 w-4" aria-hidden="true" /> Save as playlist
        </button>
        <button
          v-if="total"
          type="button"
          class="inline-flex items-center gap-2 rounded-full border border-zinc-300 px-4 py-1.5 text-sm hover:bg-zinc-500/10 dark:border-zinc-700"
          @click="clearAll"
        >
          <Trash2 class="h-4 w-4" aria-hidden="true" /> Clear
        </button>
      </header>
      <EmptyState
        v-if="!q.isPending.value && total === 0"
        title="The queue is empty"
        message="Use Play, Play next or Add to queue on any album, artist, folder or track."
      />
      <ol>
        <li
          v-for="it in items"
          :key="`${it.position}-${it.track.id}`"
          draggable="true"
          class="group flex items-center gap-3 rounded-lg px-2 py-1.5 hover:bg-zinc-500/10"
          :class="{
            'text-accent': it.position === current,
            'opacity-50': it.position < current,
            'border-t-2 border-accent':
              dragOver === it.position && dragFrom !== null && dragFrom > it.position,
            'border-b-2 border-accent':
              dragOver === it.position && dragFrom !== null && dragFrom < it.position,
          }"
          @dragstart="dragFrom = it.position"
          @dragover.prevent="dragOver = it.position"
          @drop.prevent="drop(it.position)"
          @dragend="dragFrom = dragOver = null"
          @dblclick="pb.playIndex(it.position)"
        >
          <GripVertical class="h-4 w-4 shrink-0 cursor-grab text-zinc-400" aria-hidden="true" />
          <button
            type="button"
            class="relative w-10 shrink-0"
            :aria-label="`Play ${it.track.title}`"
            @click="pb.playIndex(it.position)"
          >
            <CoverArt
              :artwork-id="it.track.artwork?.id"
              :artwork-version="it.track.artwork?.version"
              :size="64"
              alt=""
            />
            <AudioLines
              v-if="it.position === current"
              class="absolute inset-0 m-auto h-5 w-5 text-white drop-shadow"
              aria-hidden="true"
            />
          </button>
          <div class="min-w-0 flex-1">
            <p class="truncate text-sm">{{ it.track.title }}</p>
            <p class="truncate text-xs text-zinc-500">
              {{ it.track.artist }} · {{ it.track.album }}
            </p>
          </div>
          <span class="text-sm text-zinc-500 tabular-nums">{{
            formatDuration(it.track.durationMs)
          }}</span>
          <button
            type="button"
            class="inline-flex h-8 w-8 items-center justify-center rounded-full text-zinc-500 opacity-0 group-hover:opacity-100 hover:bg-zinc-500/15 focus-visible:opacity-100"
            :aria-label="`Remove ${it.track.title} from the queue`"
            @click="remove(it.position)"
          >
            <X class="h-4 w-4" aria-hidden="true" />
          </button>
        </li>
      </ol>
      <PlaylistNameDialog
        v-if="saving"
        title="Save queue as playlist"
        confirm="Save"
        @submit="saveAsPlaylist"
        @close="saving = false"
      />
      <div v-if="q.hasNextPage.value" class="mt-4 flex justify-center">
        <button
          class="rounded-full border border-zinc-300 px-4 py-2 text-sm dark:border-zinc-700"
          @click="q.fetchNextPage()"
        >
          Load more
        </button>
      </div>
    </template>
  </div>
</template>
