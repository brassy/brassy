<script setup lang="ts">
import CardPlayButton from '@/components/common/CardPlayButton.vue';

// The frame every album, playlist and artist card shares, in the library and on Spotify: a hover
// background, the cover with anything laid over it and the round Play button on its bottom right,
// then the text below. Without state the card has no Play button. The wrapping card decides what
// the cover opens and what Play does.
defineProps<{ name: string; state?: 'idle' | 'playing' | 'paused'; playTestid?: string }>();
const emit = defineEmits<{ play: [event: MouseEvent] }>();
</script>

<template>
  <div class="group relative isolate min-w-0">
    <!-- The hover background reaches past the card, so the cover keeps its size and place. -->
    <div
      class="pointer-events-none absolute -inset-2 -z-10 rounded-lg transition-colors group-hover:bg-zinc-500/10"
      aria-hidden="true"
    />
    <div class="relative">
      <slot name="cover" />
      <slot name="overlay" />
      <CardPlayButton
        v-if="state"
        class="right-2 bottom-2"
        :name="name"
        :state="state"
        :data-testid="playTestid"
        @click="emit('play', $event)"
      />
    </div>
    <div class="mt-2 min-w-0">
      <slot />
    </div>
  </div>
</template>
