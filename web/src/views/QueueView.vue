<script setup lang="ts">
import { GripVertical, ListPlus, Trash2 } from '@lucide/vue';
import { useInfiniteQuery } from '@tanstack/vue-query';
import { computed, ref, watch } from 'vue';
import { api } from '@/api/client';
import EmptyState from '@/components/common/EmptyState.vue';
import RowRemoveButton from '@/components/common/RowRemoveButton.vue';
import TrackRow from '@/components/common/TrackRow.vue';
import SpotifyQueue from '@/components/spotify/SpotifyQueue.vue';
import PlaylistNameDialog from '@/components/playlists/PlaylistNameDialog.vue';
import { useNowPlayingSource } from '@/composables/useNowPlayingSource';
import { usePlayback } from '@/composables/usePlayback';
import { usePlaylists } from '@/composables/usePlaylists';
import { useRowDrag } from '@/composables/useRowDrag';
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

const drag = useRowDrag(
  (from, to) => void guard(() => api.moveInQueue(devices.activeId, from, to)),
);

// The edit state belongs to the Brassy list: a swap to Spotify's list ends it.
watch(onSpotify, () => {
  saving.value = false;
  drag.reset();
});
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
        <TrackRow
          v-for="it in items"
          :key="`${it.position}-${it.track.id}`"
          :title="it.track.title"
          :cover="{ artworkId: it.track.artwork?.id, artworkVersion: it.track.artwork?.version }"
          :current="it.position === current"
          :duration-text="formatDuration(it.track.durationMs)"
          :play-label="`Play ${it.track.title}`"
          draggable="true"
          :class="[{ 'opacity-50': it.position < current }, drag.line(it.position)]"
          @play="pb.playIndex(it.position)"
          @dragstart="drag.from.value = it.position"
          @dragover.prevent="drag.over.value = it.position"
          @drop.prevent="drag.drop(it.position)"
          @dragend="drag.reset()"
          @dblclick="pb.playIndex(it.position)"
        >
          <template #handle>
            <GripVertical class="h-4 w-4 shrink-0 cursor-grab text-zinc-400" aria-hidden="true" />
          </template>
          <template #subtitle>{{ it.track.artist }} · {{ it.track.album }}</template>
          <template #actions>
            <RowRemoveButton
              :label="`Remove ${it.track.title} from the queue`"
              @click="remove(it.position)"
            />
          </template>
        </TrackRow>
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
