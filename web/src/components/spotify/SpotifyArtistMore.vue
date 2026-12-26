<script setup lang="ts">
import { computed } from 'vue';
import type { SpotifyArtistPage } from '@/api/types';
import SpotifyAlbumCard from '@/components/spotify/SpotifyAlbumCard.vue';
import { useSpotifyBrowse } from '@/composables/useSpotifyBrowse';
import { useSpotifyPlayback } from '@/composables/useSpotifyPlayback';

// The playlists and related artists under an artist's releases on SpotifyDetail, a grid each; an
// empty one is left out.
const props = defineProps<{ page: SpotifyArtistPage; name: string; canPlay: boolean }>();
const playback = useSpotifyPlayback();
const { openContext, openArtist } = useSpotifyBrowse();

const playlistGroups = computed(() =>
  [
    { id: 'playlists', title: 'Artist playlists', items: props.page.playlists },
    { id: 'featuring', title: `Featuring ${props.name}`, items: props.page.featuring },
  ].filter((g) => g.items.length),
);

function play(uri: string) {
  if (props.canPlay) void playback.playContext(uri);
}
</script>

<template>
  <div>
    <section
      v-for="g in playlistGroups"
      :key="g.id"
      class="mt-8"
      :aria-label="g.title"
      :data-testid="`spotify-artist-${g.id}`"
    >
      <h3 class="section-title">{{ g.title }}</h3>
      <div class="grid grid-cols-[repeat(auto-fill,minmax(9rem,1fr))] gap-4">
        <SpotifyAlbumCard
          v-for="p in g.items"
          :key="p.uri"
          :album="p"
          :subtitle="p.owner"
          :playable="canPlay"
          :uri="p.uri"
          data-testid="spotify-artist-card"
          @open="openContext(p.uri, 'playlist', p.name, p.coverUrl)"
          @play="play(p.uri)"
        />
      </div>
    </section>
    <section
      v-if="page.related.length"
      class="mt-8"
      aria-label="Fans also like"
      data-testid="spotify-artist-related"
    >
      <h3 class="section-title">Fans also like</h3>
      <div class="grid grid-cols-[repeat(auto-fill,minmax(9rem,1fr))] gap-4">
        <SpotifyAlbumCard
          v-for="a in page.related"
          :key="a.uri"
          :album="a"
          subtitle="Artist"
          round
          :playable="canPlay"
          :uri="a.uri"
          data-testid="spotify-artist-card"
          @open="openArtist(a)"
          @play="play(a.uri)"
        />
      </div>
    </section>
  </div>
</template>
