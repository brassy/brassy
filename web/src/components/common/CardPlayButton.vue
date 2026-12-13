<script setup lang="ts">
import { Pause, Play } from '@lucide/vue';

// The round Play button over the bottom right of an album card. Idle, it shows on hover or focus.
// While the card's album plays it is a Pause button, and while it is paused a Resume button; both
// stay visible, so the card shows it is the current album. The parent places it and decides what
// a click does; `data-card-start` marks the click that starts the album, which a search page
// counts as using its result.
defineProps<{ name: string; state: 'idle' | 'playing' | 'paused' }>();
const emit = defineEmits<{ click: [event: MouseEvent] }>();
</script>

<template>
  <button
    type="button"
    :data-card-start="state === 'idle' ? '' : undefined"
    class="absolute flex h-10 w-10 items-center justify-center rounded-full bg-accent text-zinc-950 shadow-lg transition"
    :class="
      state === 'idle'
        ? 'translate-y-1 opacity-0 group-hover:translate-y-0 group-hover:opacity-100 focus-visible:opacity-100'
        : 'translate-y-0 opacity-100'
    "
    :aria-label="`${state === 'playing' ? 'Pause' : state === 'paused' ? 'Resume' : 'Play'} ${name}`"
    @click="emit('click', $event)"
  >
    <Pause v-if="state === 'playing'" class="h-5 w-5 fill-current" aria-hidden="true" />
    <Play v-else class="h-5 w-5 fill-current" aria-hidden="true" />
  </button>
</template>
