<script setup lang="ts">
import { useInfiniteQuery } from '@tanstack/vue-query';
import { ListMusic, Plus } from '@lucide/vue';
import { computed, ref } from 'vue';
import { api } from '@/api/client';
import type { SpotifyPlaylistRef, SpotifyPlaylistSummary } from '@/api/types';
import ModalDialog from '@/components/common/ModalDialog.vue';
import { useSpotifyLibrary } from '@/composables/useSpotifyLibrary';
import { useSpotifyStore } from '@/stores/spotify';
import { useToastsStore } from '@/stores/toasts';

// Adds one track or episode to a playlist of the account, or to a new private one. It lists the
// playlists Spotify takes adds to (owned or collaborative), from the pages the home fetches.
const props = defineProps<{ uri: string; label: string }>();
const emit = defineEmits<{ close: [] }>();
const spotify = useSpotifyStore();
const library = useSpotifyLibrary();
const toasts = useToastsStore();

const playlists = useInfiniteQuery({
  queryKey: ['spotify-playlists'],
  queryFn: ({ pageParam }) => api.spotifyPlaylists(pageParam),
  initialPageParam: 0,
  getNextPageParam: (last) => (last.hasMore ? last.next : undefined),
  staleTime: 5 * 60_000,
});
// A playlist made here whose add failed, listed first: the loaded pages may not hold it.
const made = ref<SpotifyPlaylistRef>();
const targets = computed(() => {
  const listed = (playlists.data.value?.pages ?? [])
    .flatMap((p) => p.items)
    .filter((p) => p.writable && p.uri !== made.value?.uri);
  if (!made.value) return listed;
  const own: SpotifyPlaylistSummary = {
    ...made.value,
    coverUrl: '',
    owner: spotify.account?.user ?? '',
    ownerId: spotify.account?.id ?? '',
    spotifyOwned: false,
    collaborative: false,
    writable: true,
    total: 0,
    url: '',
  };
  return [own, ...listed];
});
// Spotify lists the items of the account's own playlists only, so another's count is unknown.
const owned = (p: SpotifyPlaylistSummary) =>
  !!spotify.account?.id && p.ownerId === spotify.account.id;

const newName = ref('');
const busy = ref(false);

async function addTo(p: SpotifyPlaylistSummary) {
  busy.value = true;
  if (await library.addToPlaylist(p, props.uri)) emit('close');
  busy.value = false;
}
async function create() {
  const name = newName.value.trim();
  if (!name) return;
  busy.value = true;
  const outcome = await library.createPlaylistWith(name, props.uri);
  busy.value = false;
  if (outcome.added) emit('close');
  else if (outcome.made) {
    // Picked from the list from now on; another Create would make a second playlist.
    made.value = outcome.made;
    newName.value = '';
  }
}
async function more() {
  const r = await playlists.fetchNextPage();
  if (r.isError) toasts.push(r.error instanceof Error ? r.error.message : String(r.error), 'error');
}
</script>

<template>
  <Teleport to="body">
    <ModalDialog :title="`Add “${label}” to a playlist`" @close="emit('close')">
      <form class="mb-4 flex gap-2" @submit.prevent="create">
        <input
          v-model="newName"
          type="text"
          maxlength="100"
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
      <ul v-if="targets.length" class="-mx-2 max-h-72 overflow-y-auto">
        <li v-for="p in targets" :key="p.uri">
          <button
            type="button"
            class="flex w-full items-center gap-3 rounded-lg px-2 py-2 text-left text-sm hover:bg-zinc-500/10 disabled:opacity-50"
            :disabled="busy"
            @click="addTo(p)"
          >
            <img
              v-if="p.coverUrl"
              :src="p.coverUrl"
              alt=""
              class="h-8 w-8 shrink-0 rounded object-cover"
            />
            <ListMusic v-else class="h-8 w-8 shrink-0 p-1.5 text-zinc-500" aria-hidden="true" />
            <span class="flex-1 truncate">{{ p.name }}</span>
            <span v-if="owned(p)" class="text-xs text-zinc-500 tabular-nums">{{ p.total }}</span>
          </button>
        </li>
      </ul>
      <p v-else-if="playlists.isError.value" class="text-sm text-red-500">
        {{ playlists.error.value?.message }}
      </p>
      <p
        v-else-if="!playlists.isPending.value && !playlists.hasNextPage.value"
        class="text-sm text-zinc-500"
      >
        No playlists you can add to yet. Name a new one above.
      </p>
      <button
        v-if="playlists.hasNextPage.value"
        type="button"
        class="mt-2 text-sm font-medium text-zinc-500 hover:text-zinc-900 disabled:opacity-50 dark:hover:text-zinc-100"
        :disabled="playlists.isFetchingNextPage.value"
        data-testid="spotify-playlists-more"
        @click="more"
      >
        Show more
      </button>
    </ModalDialog>
  </Teleport>
</template>
