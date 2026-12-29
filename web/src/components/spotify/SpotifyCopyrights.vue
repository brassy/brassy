<script setup lang="ts">
import { computed } from 'vue';
import type { SpotifyContext } from '@/api/types';

// The foot of an album's page: its release date and copyright statements, or nothing without either.
const props = defineProps<{
  releaseDate?: string;
  copyrights?: SpotifyContext['copyrights'];
}>();

/** The date as precisely as Spotify gives it: a year, a month or a day. */
const released = computed(() => {
  const [y, m, d] = (props.releaseDate ?? '').split('-').map(Number);
  if (!y) return '';
  if (!m) return String(y);
  return new Date(Date.UTC(y, m - 1, d || 1)).toLocaleDateString(undefined, {
    year: 'numeric',
    month: 'long',
    day: d ? 'numeric' : undefined,
    timeZone: 'UTC',
  });
});
// Some statements come with their symbol and some without.
const lines = computed(() =>
  (props.copyrights ?? [])
    .filter((c) => c.text)
    .map((c) =>
      /^\s*(©|℗|\([cp]\))/i.test(c.text) ? c.text : `${c.type === 'P' ? '℗' : '©'} ${c.text}`,
    ),
);
</script>

<template>
  <footer
    v-if="released || lines.length"
    class="space-y-1 text-xs text-zinc-500"
    data-testid="spotify-copyrights"
  >
    <p v-if="released">Released {{ released }}</p>
    <p v-for="(line, i) in lines" :key="i">{{ line }}</p>
  </footer>
</template>
