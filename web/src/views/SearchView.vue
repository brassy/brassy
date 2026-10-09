<script setup lang="ts">
import { useQuery } from '@tanstack/vue-query';
import { computed } from 'vue';
import { useRoute } from 'vue-router';
import { api } from '@/api/client';
import CoverArt from '@/components/common/CoverArt.vue';
import EmptyState from '@/components/common/EmptyState.vue';
import AlbumGrid from '@/components/library/AlbumGrid.vue';
import TrackList from '@/components/library/TrackList.vue';
import { usePlayback } from '@/composables/usePlayback';

const route = useRoute();
const term = computed(() => (typeof route.query.q === 'string' ? route.query.q.trim() : ''));
const q = useQuery({
  queryKey: computed(() => ['search', term.value]),
  queryFn: () => api.search(term.value, 24),
  enabled: computed(() => term.value.length > 0),
  placeholderData: (prev) => prev,
});
const r = computed(() => q.data.value);
const nothing = computed(
  () => r.value && !r.value.artists.length && !r.value.albums.length && !r.value.tracks.length,
);
const pb = usePlayback();
</script>

<template>
  <div class="space-y-8 p-4 md:p-8">
    <h1 class="text-2xl font-semibold tracking-tight">
      <template v-if="term">Results for “{{ term }}”</template>
      <template v-else>Search</template>
    </h1>
    <EmptyState
      v-if="!term"
      title="Type to search"
      message="Search artists, albums and tracks. Press / to focus the search box."
    />
    <EmptyState v-else-if="nothing" title="No results" />
    <template v-else-if="r">
      <section v-if="r.artists.length">
        <h2 class="mb-3 text-lg font-semibold">Artists</h2>
        <ul class="flex flex-wrap gap-2">
          <li v-for="a in r.artists" :key="a.id">
            <RouterLink
              :to="{ name: 'artist', params: { id: a.id } }"
              class="flex items-center gap-2 rounded-full bg-zinc-500/10 py-1 pr-4 pl-1 hover:bg-zinc-500/20"
            >
              <CoverArt
                :artwork-id="a.artwork?.id"
                :size="64"
                class="w-8"
                rounded="rounded-full"
                alt=""
              />
              <span class="text-sm">{{ a.name }}</span>
            </RouterLink>
          </li>
        </ul>
      </section>
      <section v-if="r.albums.length">
        <h2 class="mb-3 text-lg font-semibold">Albums</h2>
        <AlbumGrid :albums="r.albums" />
      </section>
      <section v-if="r.tracks.length">
        <h2 class="mb-3 text-lg font-semibold">Tracks</h2>
        <TrackList
          :tracks="r.tracks"
          show-album
          :show-number="false"
          @play="pb.enqueue({ trackIds: r!.tracks.map((t) => t.id) }, 'replace', true, $event)"
        />
      </section>
    </template>
  </div>
</template>
