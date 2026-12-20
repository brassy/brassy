<script setup lang="ts">
import { X } from '@lucide/vue';

// The × that takes a row out of a queue or playlist; it shows on the row's hover or focus.
defineProps<{ label: string }>();
</script>

<template>
  <button
    type="button"
    class="btn-icon text-zinc-500 opacity-0 group-hover:opacity-100 focus-visible:opacity-100"
    :aria-label="label"
  >
    <X class="h-4 w-4" aria-hidden="true" />
  </button>
</template>
