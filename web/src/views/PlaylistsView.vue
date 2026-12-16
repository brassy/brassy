<script setup lang="ts">
import { FileMusic, ListMusic, Plus } from '@lucide/vue';
import { computed, ref } from 'vue';
import { useRouter } from 'vue-router';
import CoverArt from '@/components/common/CoverArt.vue';
import EmptyState from '@/components/common/EmptyState.vue';
import LoadingSpinner from '@/components/common/LoadingSpinner.vue';
import PlayMenu from '@/components/common/PlayMenu.vue';
import PlaylistNameDialog from '@/components/playlists/PlaylistNameDialog.vue';
import { usePlaylists } from '@/composables/usePlaylists';
import { formatLongDuration } from '@/lib/format';

const router = useRouter();
const playlists = usePlaylists();
const items = computed(() => playlists.list.data.value?.items ?? []);
const creating = ref(false);

async function create(name: string) {
  creating.value = false;
  const p = await playlists.create(name);
  if (p) void router.push({ name: 'playlist', params: { id: p.id } });
}
</script>

<template>
  <div class="p-4 md:p-8">
    <header class="mb-6 flex items-end gap-3">
      <div class="mr-auto">
        <h1 class="text-2xl font-semibold tracking-tight">Playlists</h1>
        <p class="text-sm text-zinc-500">{{ items.length }} playlists</p>
      </div>
      <button
        type="button"
        class="inline-flex items-center gap-2 rounded-full bg-accent px-4 py-1.5 text-sm font-semibold text-zinc-950 hover:brightness-110"
        @click="creating = true"
      >
        <Plus class="h-4 w-4" aria-hidden="true" /> New playlist
      </button>
    </header>
    <LoadingSpinner v-if="playlists.list.isPending.value" />
    <EmptyState
      v-else-if="items.length === 0"
      title="No playlists yet"
      message="Create one here, or use Add to playlist on any album, artist, folder or track. Playlist files (.m3u, .m3u8) in your music folders appear here too."
    >
      <template #icon><ListMusic class="h-10 w-10" aria-hidden="true" /></template>
    </EmptyState>
    <ul v-else class="grid grid-cols-2 gap-4 sm:grid-cols-3 lg:grid-cols-5 xl:grid-cols-6">
      <li v-for="p in items" :key="p.id" class="group relative">
        <RouterLink :to="{ name: 'playlist', params: { id: p.id } }" class="block">
          <CoverArt
            v-if="p.artwork"
            :artwork-id="p.artwork.id"
            :artwork-version="p.artwork.version"
            :size="300"
            alt=""
            rounded="rounded-lg"
          />
          <div
            v-else
            class="flex aspect-square items-center justify-center rounded-lg bg-zinc-200 text-zinc-400 dark:bg-zinc-800"
          >
            <ListMusic class="h-12 w-12" aria-hidden="true" />
          </div>
          <p class="mt-2 flex items-center gap-1 truncate text-sm font-medium">
            <FileMusic
              v-if="p.readOnly"
              class="h-3.5 w-3.5 shrink-0 text-zinc-500"
              aria-label="Imported playlist file"
            />
            <span class="truncate">{{ p.name }}</span>
          </p>
          <p class="text-xs text-zinc-500">
            {{ p.trackCount }} tracks<template v-if="p.durationMs">
              · {{ formatLongDuration(p.durationMs) }}</template
            >
          </p>
        </RouterLink>
        <div
          v-if="p.trackCount"
          class="absolute top-1 right-1 rounded-full bg-white/80 opacity-0 group-hover:opacity-100 focus-within:opacity-100 dark:bg-zinc-900/80"
        >
          <PlayMenu :source="{ playlistId: p.id }" :label="p.name" />
        </div>
      </li>
    </ul>
    <PlaylistNameDialog
      v-if="creating"
      title="New playlist"
      confirm="Create"
      @submit="create"
      @close="creating = false"
    />
  </div>
</template>
