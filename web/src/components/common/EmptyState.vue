<script setup lang="ts">
defineProps<{ title: string; message?: string }>();
</script>

<template>
  <div class="flex flex-col items-center justify-center gap-2 py-16 text-center text-zinc-500">
    <slot name="icon" />
    <p class="text-base font-medium text-zinc-700 dark:text-zinc-300">{{ title }}</p>
    <p v-if="message" class="max-w-md text-sm">{{ message }}</p>
    <slot />
  </div>
</template>
