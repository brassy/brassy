<script setup lang="ts">
import { ExternalLink } from '@lucide/vue';
import { computed } from 'vue';
import CoverArt from '@/components/common/CoverArt.vue';
import ExplicitBadge from '@/components/common/ExplicitBadge.vue';
import { spotifyDeviceName, spotifyDeviceTitle } from '@/lib/deviceIcon';
import { useSpotifyStore } from '@/stores/spotify';
import SpotifyArtists from '@/components/spotify/SpotifyArtists.vue';
import SpotifyAlbumLink from '@/components/spotify/SpotifyAlbumLink.vue';

// The controls live in the player bar; this is the detail view of what plays.
const spotify = useSpotifyStore();
const np = computed(() => spotify.nowPlaying);
const t = computed(() => np.value?.track ?? null);
</script>

<template>
  <section aria-label="Playing on Spotify" class="flex flex-col gap-5 sm:flex-row sm:items-center">
    <component
      :is="t?.url ? 'a' : 'div'"
      :href="t?.url || undefined"
      :target="t?.url ? '_blank' : undefined"
      :rel="t?.url ? 'noopener noreferrer' : undefined"
      :aria-label="t?.url ? `Open ${t.name} in Spotify` : undefined"
      class="block w-40 shrink-0 sm:w-48"
      data-testid="spotify-cover"
    >
      <CoverArt :src="t?.coverUrl" />
    </component>

    <div class="min-w-0 flex-1 space-y-3">
      <p class="text-xs text-zinc-500">
        Playing on Spotify<template v-if="np?.deviceName">
          ·
          <span :title="spotifyDeviceTitle(np.deviceName)">{{
            spotifyDeviceName(np.deviceName, np.deviceType)
          }}</span></template
        >
        <template v-if="np?.source === 'soloist'"> · Soloist</template
        ><template v-if="np && !np.playing"> · Paused</template>
      </p>
      <div v-if="t" class="min-w-0">
        <div class="flex items-center gap-2">
          <a
            v-if="t.url"
            :href="t.url"
            target="_blank"
            rel="noopener noreferrer"
            class="block min-w-0 truncate text-xl font-semibold hover:underline"
            >{{ t.name }}</a
          >
          <p v-else class="min-w-0 truncate text-xl font-semibold">{{ t.name }}</p>
          <ExplicitBadge v-if="t.explicit" />
        </div>
        <p class="truncate text-sm text-zinc-500">
          <SpotifyArtists :names="t.artists" :uris="t.artistUris" /><template v-if="t.album">
            · <SpotifyAlbumLink :track="t"
          /></template>
        </p>
        <a
          v-if="t.url"
          :href="t.url"
          target="_blank"
          rel="noopener noreferrer"
          class="mt-1 inline-flex items-center gap-1 text-xs text-zinc-500 hover:underline"
        >
          <ExternalLink class="h-3 w-3" aria-hidden="true" /> Open in Spotify
        </a>
      </div>
      <p v-else class="text-xl font-semibold">Nothing playing</p>
    </div>
  </section>
</template>
