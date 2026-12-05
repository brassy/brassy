<script setup lang="ts">
import { Disc3, Heart, MonitorSpeaker } from '@lucide/vue';
import { useQuery } from '@tanstack/vue-query';
import { computed, ref } from 'vue';
import { api } from '@/api/client';
import type { SpotifyRecentEntry } from '@/api/types';
import LoadingSpinner from '@/components/common/LoadingSpinner.vue';
import SpotifyContext from '@/components/spotify/SpotifyContext.vue';
import SpotifyNowPlaying from '@/components/spotify/SpotifyNowPlaying.vue';
import { useSpotifyTarget } from '@/composables/useSpotifyTarget';
import { useSpotifyStore } from '@/stores/spotify';

// What played last once Spotify has dropped the playback session: the album or playlist of the
// last track, and the other recent ones to switch to. A click on a track plays it on the start
// device, which the output picker marks: the Soloist, unless another one was picked there.
const spotify = useSpotifyStore();
const target = useSpotifyTarget();

const q = useQuery({
  queryKey: ['spotify-recent'],
  queryFn: api.spotifyRecent,
  enabled: computed(() => !!spotify.account?.connected),
  staleTime: 60_000,
});
const entries = computed(() => q.data.value?.entries ?? []);
const reconnect = computed(() => q.data.value?.unavailable === 'reconnect');

// The shown entry is kept by its context, so a refetch that reorders the list keeps it; null is
// the last one.
const selected = ref<string | null>(null);
const entry = computed(
  () =>
    (selected.value && entries.value.find((e) => e.context?.uri === selected.value)) ||
    entries.value[0],
);

const contextLabels: Record<string, string> = { playlist: 'Playlist', collection: 'Liked Songs' };
const entryName = (e: SpotifyRecentEntry) =>
  e.context
    ? e.context.name ||
      contextLabels[e.context.type] ||
      (e.context.type === 'album' ? e.track.album : '') ||
      'Spotify'
    : e.track.name;
const entryCover = (e: SpotifyRecentEntry) => (e.context ? e.context.coverUrl : e.track.coverUrl);
const entryKey = (e: SpotifyRecentEntry) => e.context?.uri ?? '';

function show(e: SpotifyRecentEntry) {
  selected.value = e === entries.value[0] ? null : entryKey(e);
}

const shown = ref<InstanceType<typeof SpotifyContext> | null>(null);
// The line under the view: where a click on a listed track plays, or why it doesn't; nothing
// while the list or the devices load; else where to start, as with nothing playing.
const line = computed<'target' | 'hint' | 'start' | ''>(() => {
  if (entry.value?.context) {
    if (!shown.value || shown.value.pending) return '';
    if (shown.value.listed) {
      if (target.target.value) return 'target';
      return target.hint.value ? 'hint' : '';
    }
  }
  return 'start';
});

// A play that went through is the newest recent entry once Spotify lists it.
async function play(contextUri: string, trackUri: string) {
  if (await target.play(contextUri, trackUri)) await q.refetch();
}
</script>

<template>
  <LoadingSpinner v-if="q.isPending.value && !!spotify.account?.connected" />
  <div v-else class="space-y-8">
    <SpotifyContext
      v-if="entry"
      ref="shown"
      mode="last"
      :context="entry.context"
      :track="entry.track"
      :played-at="entry.playedAt"
      :playable="!!target.target.value"
      @play="play"
    />
    <template v-else>
      <SpotifyNowPlaying />
      <p v-if="reconnect" class="text-sm text-zinc-500">
        <RouterLink :to="{ name: 'settings', hash: '#spotify' }" class="underline"
          >Reconnect Spotify in Settings</RouterLink
        >
        to see what played last.
      </p>
    </template>
    <p
      v-if="line"
      class="flex items-center gap-2 text-sm text-zinc-500"
      data-testid="spotify-target-hint"
    >
      <MonitorSpeaker class="h-4 w-4 shrink-0" aria-hidden="true" />
      <span v-if="line === 'target'"
        >Click a track to play it on {{ target.target.value?.name }}.
        <RouterLink :to="{ name: 'devices', hash: '#spotify' }" class="underline"
          >Change</RouterLink
        ></span
      >
      <span v-else-if="line === 'hint'"
        ><RouterLink :to="{ name: 'devices', hash: '#spotify' }" class="underline">{{
          target.hint.value
        }}</RouterLink
        >.</span
      >
      <span v-else>
        Start something in the Spotify app, or pick a speaker in
        <RouterLink :to="{ name: 'devices', hash: '#spotify' }" class="underline"
          >Devices</RouterLink
        >.
      </span>
    </p>
    <section v-if="entries.length > 1" aria-labelledby="spotify-recent-heading">
      <h2 id="spotify-recent-heading" class="mb-3 text-lg font-semibold">Recently played</h2>
      <ul class="flex gap-4 overflow-x-auto pb-2">
        <li v-for="e in entries" :key="entryKey(e)" class="w-28 shrink-0">
          <button
            type="button"
            class="group block w-full text-left"
            :aria-pressed="e === entry ? 'true' : 'false'"
            :aria-label="`Show ${entryName(e)}`"
            data-testid="spotify-recent-item"
            @click="show(e)"
          >
            <span
              class="block aspect-square w-full overflow-hidden rounded-md bg-zinc-200 ring-offset-2 dark:bg-zinc-800"
              :class="e === entry ? 'ring-2 ring-accent' : 'group-hover:opacity-80'"
            >
              <img
                v-if="entryCover(e)"
                :src="entryCover(e)"
                alt=""
                class="h-full w-full object-cover"
                referrerpolicy="no-referrer"
              />
              <span v-else class="flex h-full w-full items-center justify-center text-zinc-400">
                <Heart
                  v-if="e.context?.type === 'collection'"
                  class="h-1/3 w-1/3"
                  aria-hidden="true"
                />
                <Disc3 v-else class="h-1/3 w-1/3" aria-hidden="true" />
              </span>
            </span>
            <span class="mt-1 block truncate text-xs" :class="{ 'text-accent': e === entry }">{{
              entryName(e)
            }}</span>
          </button>
        </li>
      </ul>
    </section>
  </div>
</template>
