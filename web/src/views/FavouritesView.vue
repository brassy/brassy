<script setup lang="ts">
import { useQuery } from '@tanstack/vue-query';
import { computed } from 'vue';
import { api } from '@/api/client';
import EmptyState from '@/components/common/EmptyState.vue';
import LoadingSpinner from '@/components/common/LoadingSpinner.vue';
import PageHeader from '@/components/common/PageHeader.vue';
import AlbumGrid from '@/components/library/AlbumGrid.vue';
import ArtistChips from '@/components/library/ArtistChips.vue';
import TrackList from '@/components/library/TrackList.vue';
import { usePlayback } from '@/composables/usePlayback';

const q = useQuery({ queryKey: ['starred'], queryFn: api.starred });
const r = computed(() => q.data.value);
const empty = computed(
  () => r.value && !r.value.artists.length && !r.value.albums.length && !r.value.tracks.length,
);
const pb = usePlayback();
</script>

<template>
  <div class="space-y-8 p-4 md:p-8">
    <PageHeader title="Favourites" />
    <LoadingSpinner v-if="q.isPending.value" />
    <EmptyState
      v-else-if="empty"
      title="No favourites yet"
      message="Tap the heart on an album, artist or track to keep it here. Stars from Subsonic apps show up too."
    />
    <template v-else-if="r">
      <section v-if="r.tracks.length">
        <h2 class="mb-3 text-lg font-semibold">Tracks</h2>
        <TrackList
          :tracks="r.tracks"
          show-album
          :show-number="false"
          @play="pb.enqueue({ trackIds: r!.tracks.map((t) => t.id) }, 'replace', true, $event)"
        />
      </section>
      <section v-if="r.albums.length">
        <h2 class="mb-3 text-lg font-semibold">Albums</h2>
        <AlbumGrid :albums="r.albums" />
      </section>
      <section v-if="r.artists.length">
        <h2 class="mb-3 text-lg font-semibold">Artists</h2>
        <ArtistChips :artists="r.artists" />
      </section>
    </template>
  </div>
</template>
