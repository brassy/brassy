<script setup lang="ts">
import { useQuery } from '@tanstack/vue-query';
import { computed } from 'vue';
import { api } from '@/api/client';
import EmptyState from '@/components/common/EmptyState.vue';
import AlbumShelf from '@/components/library/AlbumShelf.vue';
import SpotifyHomeShelves from '@/components/spotify/SpotifyHomeShelves.vue';
import { desktopPlayerId } from '@/lib/desktop';
import { formatLongDuration } from '@/lib/format';
import { useAuthStore } from '@/stores/auth';
import { useSpotifyStore } from '@/stores/spotify';

const auth = useAuthStore();
const spotify = useSpotifyStore();
// Spotify shelves exist only in the desktop app, with a connected account.
const desktop = !!desktopPlayerId();
const spotifyOn = computed(() => desktop && !!spotify.account?.connected);

const added = useQuery({ queryKey: ['recent', 'added'], queryFn: () => api.recentlyAdded(20) });
const played = useQuery({ queryKey: ['recent', 'played'], queryFn: () => api.recentlyPlayed(20) });
const mostPlayed = useQuery({
  queryKey: ['most-played', 'albums'],
  queryFn: () => api.mostPlayedAlbums(20),
});
const starred = useQuery({ queryKey: ['starred'], queryFn: api.starred });
const random = useQuery({
  queryKey: ['random', 'albums'],
  queryFn: () => api.randomAlbums(20),
  staleTime: Infinity,
});
const stats = useQuery({ queryKey: ['stats'], queryFn: api.stats });
const empty = computed(() => stats.data.value?.tracks === 0);
</script>

<template>
  <div class="space-y-10 p-4 md:p-8">
    <header>
      <h1 class="text-2xl font-semibold tracking-tight">Home</h1>
      <p v-if="stats.data.value && !empty" class="mt-1 text-sm text-zinc-500" data-testid="stats">
        {{ stats.data.value.albums }} albums · {{ stats.data.value.tracks }} tracks ·
        {{ formatLongDuration(stats.data.value.durationMs) }}
      </p>
    </header>
    <EmptyState
      v-if="empty"
      title="Your library is empty"
      :message="
        auth.isAdmin
          ? 'Add a music folder in Settings, or start musicd with --music /path/to/music.'
          : 'Ask an admin to add a music folder.'
      "
    >
      <RouterLink
        v-if="auth.isAdmin"
        :to="{ name: 'settings' }"
        class="mt-2 rounded-full bg-accent px-4 py-2 text-sm font-medium text-zinc-950"
        >Open settings</RouterLink
      >
    </EmptyState>
    <template v-else>
      <AlbumShelf title="Recently added" :albums="added.data.value?.items ?? []" />
      <AlbumShelf title="Recently played" :albums="played.data.value?.items ?? []" />
      <AlbumShelf title="Most played" :albums="mostPlayed.data.value?.items ?? []" />
      <AlbumShelf title="Favourite albums" :albums="starred.data.value?.albums ?? []" />
      <AlbumShelf title="Random albums" :albums="random.data.value?.items ?? []" />
    </template>
    <SpotifyHomeShelves v-if="spotifyOn" />
  </div>
</template>
