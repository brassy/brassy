<script setup lang="ts">
import { computed } from 'vue';
import SpotifyAlbumCard from '@/components/spotify/SpotifyAlbumCard.vue';
import SpotifyAllowAccess from '@/components/spotify/SpotifyAllowAccess.vue';
import { useSpotifyBrowse } from '@/composables/useSpotifyBrowse';
import { useSpotifyPlayback } from '@/composables/useSpotifyPlayback';
import { useSpotifyRecent } from '@/composables/useSpotifyRecent';
import { useSpotifyPlayable, useSpotifyPlaylists } from '@/composables/useSpotifyRows';

// The main Home's two Spotify shelves, after the library's: what played last and the account's own
// playlists, the first 20 of each in a snap-scroll row like AlbumShelf. They share their queries
// with the Spotify page's home. A card opens on the Spotify page; its Play button starts it. Each
// shelf stands alone: one that fails shows its message and leaves the other and the library's.
const shelfLimit = 20;
const recent = useSpotifyRecent();
const { items: allPlaylists, error: playlistsError } = useSpotifyPlaylists();
const { openContext, reset } = useSpotifyBrowse();
const playback = useSpotifyPlayback();
const playable = useSpotifyPlayable();

const recentCards = computed(() => recent.entries.value.slice(0, shelfLimit));
// Spotify's own playlists belong to its "Made for you" row on the Spotify page.
const playlists = computed(() =>
  allPlaylists.value.filter((p) => !p.spotifyOwned).slice(0, shelfLimit),
);

const showRecent = computed(
  () => recentCards.value.length > 0 || !!recent.error.value || recent.reconnect.value,
);
const showPlaylists = computed(() => playlists.value.length > 0 || !!playlistsError.value);

// A card opened here starts a fresh stack, so Back shows the Spotify home, not a page or the
// playing track left open earlier (both outlive the Spotify page).
function fresh(open: () => void) {
  reset();
  open();
}
function playPlaylist(uri: string) {
  if (!playable.value) return;
  void playback.playContext(uri);
}
</script>

<template>
  <section
    v-if="showRecent"
    class="min-w-0"
    aria-labelledby="home-spotify-recent"
    data-testid="home-spotify-recent"
  >
    <h2 id="home-spotify-recent" class="mb-3 text-lg font-semibold">Spotify: recently played</h2>
    <p v-if="recent.error.value" class="text-sm text-red-500" role="alert">
      {{ recent.error.value }}
    </p>
    <SpotifyAllowAccess v-else-if="recent.reconnect.value" />
    <div v-else class="-mx-2 -mt-2 flex snap-x gap-4 overflow-x-auto px-2 pt-2 pb-2">
      <div
        v-for="(e, i) in recentCards"
        :key="`${i}-${e.context?.uri ?? e.track.uri}`"
        class="w-36 shrink-0 snap-start sm:w-44"
      >
        <SpotifyAlbumCard
          :album="recent.card(e)"
          :subtitle="recent.subtitle(e)"
          :playable="playable"
          :uri="e.context?.uri"
          :openable="!!e.context"
          :round="e.context?.type === 'artist'"
          data-testid="home-spotify-card"
          @open="fresh(() => recent.open(e))"
          @play="recent.play(e)"
        />
      </div>
    </div>
  </section>
  <section
    v-if="showPlaylists"
    class="min-w-0"
    aria-labelledby="home-spotify-playlists"
    data-testid="home-spotify-playlists"
  >
    <h2 id="home-spotify-playlists" class="mb-3 text-lg font-semibold">Spotify: your playlists</h2>
    <p v-if="playlistsError" class="text-sm text-red-500" role="alert">{{ playlistsError }}</p>
    <div v-else class="-mx-2 -mt-2 flex snap-x gap-4 overflow-x-auto px-2 pt-2 pb-2">
      <div v-for="p in playlists" :key="p.uri" class="w-36 shrink-0 snap-start sm:w-44">
        <SpotifyAlbumCard
          :album="p"
          :subtitle="p.owner"
          :playable="playable"
          :uri="p.uri"
          data-testid="home-spotify-card"
          @open="fresh(() => openContext(p.uri, 'playlist', p.name, p.coverUrl))"
          @play="playPlaylist(p.uri)"
        />
      </div>
    </div>
  </section>
</template>
