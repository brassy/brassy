<script setup lang="ts">
import SpotifyAllowAccess from '@/components/spotify/SpotifyAllowAccess.vue';

// One row of the Spotify home, or one list of a section of the page: a heading, then either its
// cards, the notice that the sign-in must be allowed again, why Spotify sent none, or the empty
// text the parent gives for a list with no cards. The parent decides when a row shows at all.
defineProps<{
  id: string;
  title: string;
  /** The row's own failure; the other rows are not affected. */
  error?: string;
  reconnect?: boolean;
  /** Shown in place of the cards, when set. */
  empty?: string;
  hasMore?: boolean;
  loadingMore?: boolean;
}>();
const emit = defineEmits<{ more: [] }>();
</script>

<template>
  <section :aria-labelledby="`spotify-home-${id}`" :data-testid="`spotify-home-${id}`">
    <h2 :id="`spotify-home-${id}`" class="mb-3 text-lg font-semibold">{{ title }}</h2>
    <p v-if="error" class="text-sm text-red-500" role="alert">{{ error }}</p>
    <SpotifyAllowAccess v-else-if="reconnect" />
    <p v-else-if="empty" class="text-sm text-zinc-500" data-testid="spotify-section-empty">
      {{ empty }}
    </p>
    <template v-else>
      <div class="grid grid-cols-[repeat(auto-fill,minmax(9rem,1fr))] gap-4">
        <slot />
      </div>
      <button
        v-if="hasMore"
        type="button"
        class="more"
        :disabled="loadingMore"
        data-testid="spotify-home-more"
        @click="emit('more')"
      >
        Show more
      </button>
    </template>
  </section>
</template>

<style scoped>
@reference '../../styles/main.css';
.more {
  @apply mt-3 inline-flex items-center gap-1.5 rounded-full border border-zinc-300 px-4 py-1.5 text-sm hover:bg-zinc-500/10 disabled:opacity-50 dark:border-zinc-700;
}
</style>
