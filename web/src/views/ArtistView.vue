<script setup lang="ts">
import { Play } from '@lucide/vue';
import { useQuery } from '@tanstack/vue-query';
import { computed } from 'vue';
import { api } from '@/api/client';
import EmptyState from '@/components/common/EmptyState.vue';
import LoadingSpinner from '@/components/common/LoadingSpinner.vue';
import PlayMenu from '@/components/common/PlayMenu.vue';
import RatingStars from '@/components/common/RatingStars.vue';
import StarButton from '@/components/common/StarButton.vue';
import AlbumGrid from '@/components/library/AlbumGrid.vue';
import { usePlayback } from '@/composables/usePlayback';
import { headingSize } from '@/lib/format';

const props = defineProps<{ id: string }>();
const artistId = computed(() => Number(props.id));
const q = useQuery({
  queryKey: computed(() => ['artist', artistId.value]),
  queryFn: () => api.artist(artistId.value),
});
const artist = computed(() => q.data.value);
const pb = usePlayback();
</script>

<template>
  <LoadingSpinner v-if="q.isPending.value" />
  <EmptyState v-else-if="q.isError.value" title="Artist not found" />
  <div v-else-if="artist" class="space-y-10 p-4 md:p-8">
    <header class="flex flex-wrap items-end gap-4">
      <div class="mr-auto">
        <p class="text-xs font-semibold tracking-wider text-zinc-500 uppercase">Artist</p>
        <h1
          class="font-bold tracking-tight break-words"
          :class="headingSize(artist.name)"
          :title="artist.name"
        >
          {{ artist.name }}
        </h1>
        <p class="mt-1 text-sm text-zinc-500">
          {{ artist.albumCount }} albums · {{ artist.trackCount }} tracks
        </p>
        <RatingStars
          kind="artist"
          :id="artist.id"
          :rating="artist.rating ?? 0"
          :label="artist.name"
          class="mt-2"
        />
      </div>
      <button
        type="button"
        class="inline-flex items-center gap-2 rounded-full bg-accent px-5 py-2 text-sm font-semibold text-zinc-950"
        @click="pb.enqueue({ artistId: artist.id })"
      >
        <Play class="h-4 w-4 fill-current" aria-hidden="true" /> Play all
      </button>
      <StarButton
        kind="artist"
        :id="artist.id"
        :starred="!!artist.starredAt"
        :label="artist.name"
      />
      <PlayMenu :source="{ artistId: artist.id }" :label="artist.name" />
    </header>
    <section v-if="artist.albums.length">
      <h2 class="mb-3 text-lg font-semibold">Albums</h2>
      <AlbumGrid :albums="artist.albums" />
    </section>
    <section v-if="artist.compilations.length">
      <h2 class="mb-3 text-lg font-semibold">Compilations</h2>
      <AlbumGrid :albums="artist.compilations" />
    </section>
    <section v-if="artist.appearsOn.length">
      <h2 class="mb-3 text-lg font-semibold">Appears on</h2>
      <AlbumGrid :albums="artist.appearsOn" />
    </section>
  </div>
</template>
