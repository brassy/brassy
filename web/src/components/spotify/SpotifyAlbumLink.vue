<script setup lang="ts">
import type { SpotifyTrack } from '@/api/types';
import { useSpotifyBrowse } from '@/composables/useSpotifyBrowse';

// A track's album name, opening the album when Spotify gave its URI.
const props = defineProps<{ track: SpotifyTrack }>();
const { openTrackAlbum } = useSpotifyBrowse();
</script>

<template>
  <button
    v-if="track.albumUri"
    type="button"
    class="inline-block max-w-full cursor-pointer truncate align-bottom hover:text-zinc-900 hover:underline dark:hover:text-zinc-100"
    :title="track.album"
    data-testid="spotify-album-link"
    @click.stop="openTrackAlbum(props.track)"
    @keydown.enter.stop
  >
    {{ track.album }}
  </button>
  <span v-else class="inline-block max-w-full truncate align-bottom" :title="track.album">{{
    track.album
  }}</span>
</template>
