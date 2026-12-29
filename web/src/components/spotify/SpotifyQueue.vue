<script setup lang="ts">
import { useQuery } from '@tanstack/vue-query';
import { computed, ref } from 'vue';
import { api } from '@/api/client';
import EmptyState from '@/components/common/EmptyState.vue';
import PageHeader from '@/components/common/PageHeader.vue';
import TrackRow from '@/components/common/TrackRow.vue';
import { spotifyDeviceName, spotifyDeviceTitle } from '@/lib/deviceIcon';
import { formatDuration } from '@/lib/format';
import { spotifyUrl, useSpotifyStore } from '@/stores/spotify';
import SpotifyArtists from '@/components/spotify/SpotifyArtists.vue';
import SpotifyLogo from '@/components/spotify/SpotifyLogo.vue';
import SpotifyRowMenu from '@/components/spotify/SpotifyRowMenu.vue';
import { useToastsStore } from '@/stores/toasts';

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

// Spotify has no call to play a queued track, or to remove or reorder one: a click on row i skips
// ahead to it with i + 1 Nexts, sent one after another, which keeps the rest of the queue. Each
// skipped track may sound for a moment and counts as skipped.
const toasts = useToastsStore();
const skippable = computed(() => !spotify.held && !np.value?.restricted);
const skipping = ref(false);
async function skipTo(i: number) {
  if (!skippable.value || skipping.value) return;
  skipping.value = true;
  try {
    for (let n = 0; n <= i; n++) await spotify.next();
  } catch (e) {
    toasts.error(e);
  } finally {
    skipping.value = false;
  }
}
/** A click on the row outside its links, buttons and menu skips to it; those act for themselves. */
function skipRow(e: MouseEvent, i: number) {
  if ((e.target as Element).closest('a, button, [data-row-menu]')) return;
  void skipTo(i);
}

const failure = computed(() => {
  const e = fetched.error.value;
  return !spotify.followSoloist && e ? e.message : '';
});
</script>

<template>
  <div v-if="np?.track" data-testid="spotify-queue">
    <PageHeader title="Queue" class="mb-6">
      <template #subtitle>
        <p>
          Up next on Spotify<template v-if="np.deviceName">
            ·
            <span :title="spotifyDeviceTitle(np.deviceName)">{{
              spotifyDeviceName(np.deviceName, np.deviceType)
            }}</span></template
          >
        </p>
        <p class="text-xs">Brassy's queue shows when the bar is on Brassy.</p>
      </template>
      <SpotifyLogo />
    </PageHeader>
    <ol>
      <TrackRow
        :title="np.track.name"
        :cover="{ src: np.track.coverUrl }"
        current
        :hover="false"
        :duration-text="formatDuration(np.track.durationMs)"
        :explicit="np.track.explicit"
      >
        <template #subtitle>
          <SpotifyArtists :names="np.track.artists" :uris="np.track.artistUris" />
        </template>
        <template #actions>
          <div class="w-8 shrink-0">
            <SpotifyRowMenu :uri="np.track.uri" :label="np.track.name" />
          </div>
        </template>
      </TrackRow>
      <TrackRow
        v-for="(t, i) in tracks"
        :key="`${i}-${t.uri}`"
        :title="t.name"
        :cover="{ src: t.coverUrl }"
        :hover="false"
        :duration-text="formatDuration(t.durationMs)"
        :explicit="t.explicit"
        :title-label="skippable ? `Skip to ${t.name}` : undefined"
        title-testid="spotify-queue-skip"
        :disabled="skipping"
        :class="{ 'cursor-pointer hover:bg-zinc-500/10': skippable && !skipping }"
        data-testid="spotify-queue-row"
        @play="skipTo(i)"
        @click="skipRow($event, i)"
      >
        <template #subtitle>
          <SpotifyArtists :names="t.artists" :uris="t.artistUris" />
        </template>
        <template #actions>
          <div class="w-8 shrink-0">
            <SpotifyRowMenu :uri="t.uri" :label="t.name" />
          </div>
        </template>
      </TrackRow>
    </ol>
    <p v-if="failure" class="mt-4 text-sm text-red-500" role="alert">{{ failure }}</p>
    <EmptyState v-else-if="!pending && tracks.length === 0" title="Nothing queued on Spotify." />
  </div>
</template>
