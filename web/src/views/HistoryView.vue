<script setup lang="ts">
import { useInfiniteQuery, useQuery } from '@tanstack/vue-query';
import { computed } from 'vue';
import { api } from '@/api/client';
import CoverArt from '@/components/common/CoverArt.vue';
import EmptyState from '@/components/common/EmptyState.vue';
import LoadingSpinner from '@/components/common/LoadingSpinner.vue';
import PlayMenu from '@/components/common/PlayMenu.vue';
import TrackList from '@/components/library/TrackList.vue';
import { usePlayback } from '@/composables/usePlayback';
import { formatPlayedAt } from '@/lib/format';

const top = useQuery({
  queryKey: ['most-played', 'tracks'],
  queryFn: () => api.mostPlayedTracks(10),
});
const history = useInfiniteQuery({
  queryKey: ['history'],
  queryFn: ({ pageParam }) => api.history(50, pageParam),
  initialPageParam: null as string | null,
  getNextPageParam: (last) => last.next,
});
const plays = computed(() => history.data.value?.pages.flatMap((p) => p.items) ?? []);
const topTracks = computed(() => top.data.value?.items ?? []);
const pb = usePlayback();

function deviceLabel(p: { deviceId?: string; device?: string }): string {
  if (p.device) return p.device;
  if (p.deviceId?.startsWith('subsonic:')) return p.deviceId.slice('subsonic:'.length);
  if (p.deviceId === 'subsonic') return 'Subsonic app';
  if (p.deviceId?.startsWith('browser:')) return 'Browser';
  return '';
}
</script>

<template>
  <div class="space-y-10 p-4 md:p-8">
    <h1 class="text-2xl font-semibold tracking-tight">History</h1>
    <LoadingSpinner v-if="history.isPending.value" />
    <EmptyState
      v-else-if="!plays.length"
      title="Nothing played yet"
      message="Tracks played on any player, or scrobbled by a Subsonic app, are listed here."
    />
    <template v-else>
      <section v-if="topTracks.length">
        <h2 class="mb-3 text-lg font-semibold">Most played</h2>
        <TrackList
          :tracks="topTracks"
          show-album
          :show-number="false"
          :show-quality="false"
          @play="pb.enqueue({ trackIds: topTracks.map((t) => t.id) }, 'replace', true, $event)"
        />
      </section>
      <section>
        <h2 class="mb-3 text-lg font-semibold">Recently played</h2>
        <ol class="divide-y divide-zinc-200/60 dark:divide-zinc-800/60" data-testid="plays">
          <li v-for="p in plays" :key="p.id" class="flex items-center gap-3 px-2 py-2">
            <button
              type="button"
              class="shrink-0"
              :aria-label="`Play ${p.track.title}`"
              @click="pb.enqueue({ trackIds: [p.track.id] }, 'replace', true)"
            >
              <CoverArt
                :artwork-id="p.track.artwork?.id"
                :artwork-version="p.track.artwork?.version"
                :size="64"
                class="w-10"
                alt=""
              />
            </button>
            <div class="min-w-0 flex-1">
              <p class="truncate text-sm" :title="p.track.title">{{ p.track.title }}</p>
              <p class="truncate text-xs text-zinc-500">
                {{ p.track.artist }}
                <template v-if="p.track.albumId">
                  ·
                  <RouterLink
                    :to="{ name: 'album', params: { id: p.track.albumId } }"
                    class="hover:underline"
                    >{{ p.track.album }}</RouterLink
                  >
                </template>
              </p>
            </div>
            <div class="hidden shrink-0 text-right text-xs text-zinc-500 sm:block">
              <p>{{ formatPlayedAt(p.playedAt) }}</p>
              <p v-if="deviceLabel(p)">{{ deviceLabel(p) }}</p>
            </div>
            <p class="shrink-0 text-xs text-zinc-500 sm:hidden">{{ formatPlayedAt(p.playedAt) }}</p>
            <PlayMenu
              :source="{ trackIds: [p.track.id] }"
              :label="p.track.title"
              :file-info="p.track.id"
            />
          </li>
        </ol>
        <div v-if="history.hasNextPage.value" class="mt-4 flex justify-center">
          <button
            type="button"
            class="rounded-full border border-zinc-300 px-4 py-2 text-sm font-medium hover:bg-zinc-500/10 disabled:opacity-50 dark:border-zinc-700"
            :disabled="history.isFetchingNextPage.value"
            @click="history.fetchNextPage()"
          >
            Show more
          </button>
        </div>
      </section>
    </template>
  </div>
</template>
