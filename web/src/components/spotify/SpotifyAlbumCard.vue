<script setup lang="ts">
import { Disc3, Play } from '@lucide/vue';

// An album, playlist or artist in a Spotify grid, laid out like AlbumCard in the library: the
// cover opens it and a Play button shows on hover. Play is offered only when the account can take
// commands. An artist's cover is round; with openable false the cover opens nothing.
withDefaults(
  defineProps<{
    album: { name: string; coverUrl: string };
    subtitle: string;
    playable: boolean;
    round?: boolean;
    openable?: boolean;
  }>(),
  { round: false, openable: true },
);
const emit = defineEmits<{ open: []; play: [] }>();
</script>

<template>
  <div
    class="group relative isolate min-w-0"
    :class="{ 'cursor-pointer': openable }"
    @click="openable && emit('open')"
  >
    <div
      class="pointer-events-none absolute -inset-2 -z-10 rounded-lg transition-colors group-hover:bg-zinc-500/10"
      aria-hidden="true"
    />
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
    <button
      v-if="playable"
      type="button"
      class="absolute right-2 bottom-[3.25rem] flex h-10 w-10 translate-y-1 items-center justify-center rounded-full bg-accent text-zinc-950 opacity-0 shadow-lg transition group-hover:translate-y-0 group-hover:opacity-100 focus-visible:opacity-100"
      :aria-label="`Play ${album.name}`"
      data-testid="spotify-album-play"
      @click.stop="emit('play')"
    >
      <Play class="h-5 w-5 fill-current" aria-hidden="true" />
    </button>
    <div class="mt-2 min-w-0">
      <p class="truncate text-sm font-medium" :title="album.name">
        {{ album.name }}
      </p>
      <p class="truncate text-xs text-zinc-500">{{ subtitle }}</p>
    </div>
  </div>
</template>
