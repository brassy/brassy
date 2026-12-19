<script setup lang="ts">
import { AudioLines } from '@lucide/vue';
import { useQuery } from '@tanstack/vue-query';
import { computed } from 'vue';
import { api } from '@/api/client';
import EmptyState from '@/components/common/EmptyState.vue';
import { spotifyDeviceName, spotifyDeviceTitle } from '@/lib/deviceIcon';
import { formatDuration } from '@/lib/format';
import { spotifyUrl, useSpotifyStore } from '@/stores/spotify';
import SpotifyArtists from '@/components/spotify/SpotifyArtists.vue';

const spotify = useSpotifyStore();
const np = computed(() => spotify.nowPlaying);

// The Soloist pushes its queue; the account's is fetched when the track changes, and only while
// this list is shown.
const fetched = useQuery({
  queryKey: computed(() => ['spotify-queue', np.value?.track?.uri ?? '']),
  queryFn: () => api.spotifyQueue(),
  enabled: computed(() => !!np.value?.track && !spotify.followSoloist && !spotify.held),
  staleTime: 0,
});

const tracks = computed(() => {
  // A held track's queue starts once Play does.
  if (spotify.held) return [];
  if (spotify.followSoloist) return spotify.upcoming;
  return (fetched.data.value?.tracks ?? []).map((t) => ({
    ...t,
    artists: t.artists ?? [],
    url: t.url || spotifyUrl(t.uri),
  }));
});
const pending = computed(() => !spotify.followSoloist && !spotify.held && fetched.isPending.value);
const failure = computed(() => {
  const e = fetched.error.value;
  return !spotify.followSoloist && e ? e.message : '';
});
</script>

<template>
  <div v-if="np?.track" data-testid="spotify-queue">
    <header class="mb-6">
      <h1 class="text-2xl font-semibold tracking-tight">Queue</h1>
      <p class="text-sm text-zinc-500">
        Up next on Spotify<template v-if="np.deviceName">
          ·
          <span :title="spotifyDeviceTitle(np.deviceName)">{{
            spotifyDeviceName(np.deviceName, np.deviceType)
          }}</span></template
        >
      </p>
      <p class="text-xs text-zinc-500">Brassy's queue shows when the bar is on Brassy.</p>
    </header>
    <ol>
      <li class="flex items-center gap-3 rounded-lg px-2 py-1.5 text-accent" aria-current="true">
        <span class="relative h-10 w-10 shrink-0 overflow-hidden rounded bg-zinc-500/20">
          <img
            v-if="np.track.coverUrl"
            :src="np.track.coverUrl"
            alt=""
            referrerpolicy="no-referrer"
            class="h-full w-full object-cover"
          />
          <AudioLines
            class="absolute inset-0 m-auto h-5 w-5 text-white drop-shadow"
            aria-hidden="true"
          />
        </span>
        <div class="min-w-0 flex-1">
          <p class="truncate text-sm">{{ np.track.name }}</p>
          <p class="truncate text-xs text-zinc-500">
            <SpotifyArtists :names="np.track.artists" :uris="np.track.artistUris" />
          </p>
        </div>
        <span class="text-sm text-zinc-500 tabular-nums">{{
          formatDuration(np.track.durationMs)
        }}</span>
      </li>
      <li
        v-for="(t, i) in tracks"
        :key="`${i}-${t.uri}`"
        class="flex items-center gap-3 rounded-lg px-2 py-1.5"
        data-testid="spotify-queue-row"
      >
        <span class="h-10 w-10 shrink-0 overflow-hidden rounded bg-zinc-500/20">
          <img
            v-if="t.coverUrl"
            :src="t.coverUrl"
            alt=""
            referrerpolicy="no-referrer"
            class="h-full w-full object-cover"
          />
        </span>
        <div class="min-w-0 flex-1">
          <p class="truncate text-sm">{{ t.name }}</p>
          <p class="truncate text-xs text-zinc-500">
            <SpotifyArtists :names="t.artists" :uris="t.artistUris" />
          </p>
        </div>
        <span class="text-sm text-zinc-500 tabular-nums">{{ formatDuration(t.durationMs) }}</span>
      </li>
    </ol>
    <p v-if="failure" class="mt-4 text-sm text-red-500" role="alert">{{ failure }}</p>
    <EmptyState v-else-if="!pending && tracks.length === 0" title="Nothing queued on Spotify." />
  </div>
</template>
