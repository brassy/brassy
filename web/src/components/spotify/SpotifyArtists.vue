<script setup lang="ts">
import { useSpotifyBrowse } from '@/composables/useSpotifyBrowse';

// A list of artist names, each opening that artist when Spotify gave its URI. Rows that are
// clickable themselves stay so: a name's click doesn't reach them.
defineProps<{ names: string[]; uris?: string[] | null }>();
const { openArtistByUri } = useSpotifyBrowse();
</script>

<template>
  <span
    ><template v-for="(n, i) in names" :key="i"
      ><template v-if="i">, </template
      ><button
        v-if="uris?.[i]"
        type="button"
        class="cursor-pointer hover:text-zinc-900 hover:underline dark:hover:text-zinc-100"
        data-testid="spotify-artist-link"
        @click.stop="openArtistByUri(uris[i]!, n)"
        @keydown.enter.stop
      >
        {{ n }}</button
      ><template v-else>{{ n }}</template></template
    ></span
  >
</template>
