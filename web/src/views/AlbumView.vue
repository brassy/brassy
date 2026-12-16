<script setup lang="ts">
import { Play, Shuffle } from '@lucide/vue';
import { useQuery } from '@tanstack/vue-query';
import { computed } from 'vue';
import { api } from '@/api/client';
import CoverArt from '@/components/common/CoverArt.vue';
import EmptyState from '@/components/common/EmptyState.vue';
import FormatBadge from '@/components/common/FormatBadge.vue';
import LoadingSpinner from '@/components/common/LoadingSpinner.vue';
import PlayMenu from '@/components/common/PlayMenu.vue';
import RatingStars from '@/components/common/RatingStars.vue';
import StarButton from '@/components/common/StarButton.vue';
import ZipBadge from '@/components/common/ZipBadge.vue';
import AlbumLocation from '@/components/library/AlbumLocation.vue';
import TrackList from '@/components/library/TrackList.vue';
import { usePlayback } from '@/composables/usePlayback';
import { archiveName } from '@/lib/archive';
import { formatLongDuration, headingSize } from '@/lib/format';

const props = defineProps<{ id: string }>();
const albumId = computed(() => Number(props.id));
const q = useQuery({
  queryKey: computed(() => ['album', albumId.value]),
  queryFn: () => api.album(albumId.value),
});
const album = computed(() => q.data.value);
const pb = usePlayback();
const multiDisc = computed(() => (album.value?.discs.length ?? 0) > 1);
/** The zip archive the album is played from, if it is stored in one. */
const archive = computed(() => archiveName(album.value?.discs[0]?.tracks[0]?.relPath));

function offset(discIndex: number): number {
  return album.value?.discs.slice(0, discIndex).reduce((n, d) => n + d.tracks.length, 0) ?? 0;
}
function playFrom(index: number) {
  void pb.enqueue({ albumId: albumId.value }, 'replace', true, index);
}
async function shuffle() {
  const ids = album.value?.discs.flatMap((d) => d.tracks.map((t) => t.id)) ?? [];
  for (let i = ids.length - 1; i > 0; i--) {
    const j = Math.floor(Math.random() * (i + 1));
    [ids[i], ids[j]] = [ids[j]!, ids[i]!];
  }
  await pb.enqueue({ trackIds: ids });
}
</script>

<template>
  <LoadingSpinner v-if="q.isPending.value" />
  <EmptyState v-else-if="q.isError.value" title="Album not found" />
  <article v-else-if="album" class="p-4 md:p-8">
    <header class="flex flex-col gap-6 sm:flex-row sm:items-start">
      <CoverArt
        :artwork-id="album.artwork?.id"
        :artwork-version="album.artwork?.version"
        :size="600"
        :alt="`Cover of ${album.title}`"
        class="w-48 shrink-0 shadow-2xl sm:w-56"
        rounded="rounded-lg"
      />
      <div class="min-w-0">
        <p class="text-xs font-semibold tracking-wider text-zinc-500 uppercase">
          {{ album.compilation ? 'Compilation' : 'Album' }}
        </p>
        <h1
          class="mt-1 font-bold tracking-tight break-words"
          :class="headingSize(album.title)"
          :title="album.title"
        >
          {{ album.title }}
        </h1>
        <p class="mt-2 text-sm text-zinc-500">
          <template v-for="(a, i) in album.artists" :key="a.id">
            <span v-if="i > 0">, </span>
            <RouterLink
              :to="{ name: 'artist', params: { id: a.id } }"
              class="font-medium text-zinc-800 hover:underline dark:text-zinc-200"
              >{{ a.name }}</RouterLink
            >
          </template>
          <span v-if="album.artists.length === 0">{{ album.albumArtist }}</span>
          <span v-if="album.year"> · {{ album.year }}</span>
          · {{ album.trackCount }} tracks · {{ formatLongDuration(album.durationMs) }}
        </p>
        <div class="mt-2 flex flex-wrap items-center gap-2">
          <FormatBadge :label="album.bestFormat" />
          <ZipBadge v-if="archive" :archive="archive" />
          <RouterLink
            v-for="g in album.genres"
            :key="g.id"
            :to="{ name: 'genre', params: { id: g.id } }"
            class="rounded-full bg-zinc-500/10 px-2 py-0.5 text-xs hover:bg-zinc-500/20"
            >{{ g.name }}</RouterLink
          >
        </div>
        <AlbumLocation
          :folders="album.folders"
          :size-bytes="album.sizeBytes"
          :file-count="album.fileCount"
          class="mt-3"
        />
        <div class="mt-5 flex items-center gap-3">
          <button
            type="button"
            class="inline-flex items-center gap-2 rounded-full bg-accent px-5 py-2 text-sm font-semibold text-zinc-950 hover:brightness-110"
            @click="playFrom(0)"
          >
            <Play class="h-4 w-4 fill-current" aria-hidden="true" /> Play
          </button>
          <button
            type="button"
            class="inline-flex items-center gap-2 rounded-full border border-zinc-300 px-4 py-2 text-sm font-medium hover:bg-zinc-500/10 dark:border-zinc-700"
            @click="shuffle"
          >
            <Shuffle class="h-4 w-4" aria-hidden="true" /> Shuffle
          </button>
          <StarButton
            kind="album"
            :id="album.id"
            :starred="!!album.starredAt"
            :label="album.title"
          />
          <PlayMenu :source="{ albumId: album.id }" :label="album.title" />
        </div>
        <RatingStars
          kind="album"
          :id="album.id"
          :rating="album.rating ?? 0"
          :label="album.title"
          class="mt-3"
        />
      </div>
    </header>
    <section v-for="(disc, di) in album.discs" :key="disc.number" class="mt-8">
      <h2 v-if="multiDisc" class="mb-2 text-sm font-semibold text-zinc-500">
        Disc {{ disc.number }}
      </h2>
      <TrackList
        :tracks="disc.tracks"
        :show-artist="album.compilation || disc.tracks.some((t) => t.artist !== album!.albumArtist)"
        @play="playFrom(offset(di) + $event)"
      />
    </section>
  </article>
</template>
