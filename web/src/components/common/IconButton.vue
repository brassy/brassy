<script setup lang="ts">
defineProps<{ label: string; active?: boolean; size?: 'sm' | 'md' | 'lg'; disabled?: boolean }>();
defineEmits<{ click: [MouseEvent] }>();
</script>

<template>
  <button
    type="button"
    :aria-label="label"
    :title="label"
    :disabled="disabled"
    class="inline-flex shrink-0 items-center justify-center rounded-full transition hover:bg-zinc-500/15 disabled:opacity-40"
    :class="[
      active ? 'text-accent' : 'text-zinc-600 dark:text-zinc-300',
      size === 'lg' ? 'h-12 w-12' : size === 'sm' ? 'h-8 w-8' : 'h-10 w-10',
    ]"
    @click="$emit('click', $event)"
  >
    <slot />
  </button>
</template>
