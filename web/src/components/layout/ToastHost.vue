<script setup lang="ts">
import { useToastsStore } from '@/stores/toasts';

const toasts = useToastsStore();
</script>

<template>
  <div
    class="pointer-events-none fixed bottom-28 left-1/2 z-50 flex -translate-x-1/2 flex-col gap-2"
    aria-live="polite"
  >
    <div
      v-for="t in toasts.toasts"
      :key="t.id"
      class="pointer-events-auto rounded-lg px-4 py-2 text-sm shadow-xl"
      :class="
        t.kind === 'error'
          ? 'bg-red-600 text-white'
          : 'bg-zinc-900 text-white dark:bg-zinc-100 dark:text-zinc-900'
      "
      role="status"
      @click="toasts.dismiss(t.id)"
    >
      {{ t.message }}
    </div>
  </div>
</template>
