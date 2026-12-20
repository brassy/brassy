<script setup lang="ts">
import { Disc3 } from '@lucide/vue';
import { computed } from 'vue';
import MediaCard from '@/components/common/MediaCard.vue';
import LibraryMatchBadge from '@/components/spotify/LibraryMatchBadge.vue';
import SpotifyArtists from '@/components/spotify/SpotifyArtists.vue';
import { useSpotifyPlayback } from '@/composables/useSpotifyPlayback';
import { contextUri, useSpotifyStore } from '@/stores/spotify';
import { useToastsStore } from '@/stores/toasts';

// An album, playlist or artist in a Spotify grid, on the MediaCard frame AlbumCard uses in the
// library: the cover opens it and a Play button shows on hover. Play is offered only when the
// account can take commands. An artist's cover is round; with openable false the cover opens
// nothing. With uri set, the card whose uri is what Spotify plays shows Pause, or Resume while
// paused, in place of Play. With artists set, their names, each opening that artist, come before
// the subtitle. With libraryArtist set, an album the library holds under that artist has a badge
// on its cover.
const props = withDefaults(
  defineProps<{
    album: { name: string; coverUrl: string };
    subtitle: string;
    playable: boolean;
    round?: boolean;
    openable?: boolean;
    uri?: string;
    artists?: { names: string[]; uris?: string[] | null };
    libraryArtist?: string;
  }>(),
  { round: false, openable: true },
);
const emit = defineEmits<{ open: []; play: [] }>();

const spotify = useSpotifyStore();
const toasts = useToastsStore();
const { resume } = useSpotifyPlayback();

const state = computed<'idle' | 'playing' | 'paused'>(() => {
  const np = spotify.nowPlaying;
  if (!props.uri || !props.playable || !np?.context) return 'idle';
  if (contextUri(np.context.uri) !== contextUri(props.uri)) return 'idle';
  if (np.playing) return 'playing';
  // A moved track that can't resume there plays the card from its start instead.
  return spotify.held && !spotify.canResume ? 'idle' : 'paused';
});

function onPlay(e: MouseEvent) {
  e.stopPropagation(); // the card's own click opens it
  if (state.value === 'playing') {
    spotify
      .pause()
      .catch((err) => toasts.push(err instanceof Error ? err.message : String(err), 'error'));
  } else if (state.value === 'paused') void resume();
  else emit('play');
}
</script>

<template>
  <MediaCard
    :name="album.name"
    :state="playable ? state : undefined"
    play-testid="spotify-album-play"
    :class="{ 'cursor-pointer': openable }"
    @click="openable && emit('open')"
    @play="onPlay"
  >
    <template #cover>
      <button
        type="button"
        class="block w-full rounded-md text-left"
        :class="{ 'cursor-default': !openable }"
        :disabled="!openable"
        :aria-label="openable ? `Open ${album.name}` : album.name"
      >
        <div
          class="aspect-square overflow-hidden bg-zinc-200 shadow-sm dark:bg-zinc-800"
          :class="round ? 'rounded-full' : 'rounded-md'"
        >
          <img
            v-if="album.coverUrl"
            :src="album.coverUrl"
            alt=""
            class="h-full w-full object-cover"
            referrerpolicy="no-referrer"
          />
          <div v-else class="flex h-full w-full items-center justify-center text-zinc-400">
            <Disc3 class="h-1/3 w-1/3" aria-hidden="true" />
          </div>
        </div>
      </button>
    </template>
    <template #overlay>
      <LibraryMatchBadge v-if="libraryArtist" :artist="libraryArtist" :album="album.name" />
    </template>
    <p
      class="truncate text-sm font-medium"
      :class="{ 'hover:underline': openable }"
      :title="album.name"
    >
      {{ album.name }}
    </p>
    <p class="truncate text-xs text-zinc-500">
      <SpotifyArtists
        v-if="artists?.names.length"
        :names="artists.names"
        :uris="artists.uris"
        data-testid="spotify-card-artists"
      /><template v-if="artists?.names.length && subtitle"> · </template>{{ subtitle }}
    </p>
  </MediaCard>
</template>
