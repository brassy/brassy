<script setup lang="ts">
import { Library } from '@lucide/vue';
import { computed } from 'vue';
import { useLibraryMatch } from '@/composables/useLibraryMatch';

// A badge at the bottom left of a Spotify album's cover, across from Play, when the library holds
// the album; it opens the local copy. An album found only without its edition marker
// ("Remastered") is "possibly" the same.
const props = defineProps<{ artist: string; album: string }>();
const match = useLibraryMatch(() => ({ artist: props.artist, album: props.album }));
const title = computed(() =>
  match.value.exact ? 'In your library' : 'Possibly in your library (another edition)',
);
</script>

<template>
  <RouterLink
    v-if="match.albumId"
    :to="{ name: 'album', params: { id: match.albumId } }"
    class="absolute bottom-[3.25rem] left-2 inline-flex items-center gap-1 rounded-full px-2 py-0.5 text-[11px] font-medium shadow-sm"
    :class="
      match.exact
        ? 'bg-accent text-zinc-950'
        : 'bg-white/90 text-zinc-700 ring-1 ring-zinc-300 dark:bg-zinc-900/90 dark:text-zinc-200 dark:ring-zinc-600'
    "
    :title="title"
    :aria-label="`${title}: open ${album}`"
    data-testid="library-match-badge"
    @click.stop
  >
    <Library class="h-3 w-3" aria-hidden="true" />
    {{ match.exact ? 'In library' : 'Possibly' }}
  </RouterLink>
</template>
