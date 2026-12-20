<script setup lang="ts">
import { X } from '@lucide/vue';

// The × that takes a row out of a queue or playlist; it shows on the row's hover or focus.
defineProps<{ label: string }>();
</script>

<template>
  <button
    type="button"
    class="inline-flex h-8 w-8 shrink-0 items-center justify-center rounded-full text-zinc-500 opacity-0 group-hover:opacity-100 hover:bg-zinc-500/15 focus-visible:opacity-100"
    :aria-label="label"
  >
    <X class="h-4 w-4" aria-hidden="true" />
  </button>
</template>
