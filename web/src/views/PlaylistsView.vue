<script setup lang="ts">
import { FileMusic, ListMusic, Plus } from '@lucide/vue';
import { computed, ref } from 'vue';
import { useRouter } from 'vue-router';
import CoverArt from '@/components/common/CoverArt.vue';
import EmptyState from '@/components/common/EmptyState.vue';
import LoadingSpinner from '@/components/common/LoadingSpinner.vue';
import MediaCard from '@/components/common/MediaCard.vue';
import PlaylistNameDialog from '@/components/playlists/PlaylistNameDialog.vue';
import { usePlayback } from '@/composables/usePlayback';
import { usePlaylists } from '@/composables/usePlaylists';
import { formatLongDuration } from '@/lib/format';

const router = useRouter();
const pb = usePlayback();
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
      <li v-for="p in items" :key="p.id">
        <MediaCard
          :name="p.name"
          :state="p.trackCount ? 'idle' : undefined"
          @play="pb.enqueue({ playlistId: p.id })"
        >
          <template #cover>
            <RouterLink :to="{ name: 'playlist', params: { id: p.id } }" class="block rounded-lg">
              <CoverArt
                v-if="p.artwork"
                :artwork-id="p.artwork.id"
                :artwork-version="p.artwork.version"
                :size="300"
                :alt="`Cover of ${p.name}`"
                rounded="rounded-lg"
                class="shadow-sm"
              />
              <div
                v-else
                class="flex aspect-square items-center justify-center rounded-lg bg-zinc-200 text-zinc-400 shadow-sm dark:bg-zinc-800"
              >
                <ListMusic class="h-12 w-12" aria-hidden="true" />
              </div>
            </RouterLink>
          </template>
          <RouterLink
            :to="{ name: 'playlist', params: { id: p.id } }"
            class="flex items-center gap-1 truncate text-sm font-medium hover:underline"
            :title="p.name"
          >
            <FileMusic
              v-if="p.readOnly"
              class="h-3.5 w-3.5 shrink-0 text-zinc-500"
              aria-label="Imported playlist file"
            />
            <span class="truncate">{{ p.name }}</span>
          </RouterLink>
          <p class="text-xs text-zinc-500">
            {{ p.trackCount }} tracks<template v-if="p.durationMs">
              · {{ formatLongDuration(p.durationMs) }}</template
            >
          </p>
        </MediaCard>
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
