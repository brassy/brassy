<script setup lang="ts">
// The title at the top of a page, with an optional line below it (subtitle, or the subtitle slot
// for richer content) and the page's controls on the right (the default slot).
defineProps<{ title: string; subtitle?: string }>();
</script>

<template>
  <header class="flex flex-wrap items-end gap-3">
    <div class="mr-auto min-w-0">
      <h1 class="text-2xl font-semibold tracking-tight">{{ title }}</h1>
      <div v-if="subtitle || $slots.subtitle" class="text-sm text-zinc-500">
        <slot name="subtitle">{{ subtitle }}</slot>
      </div>
    </div>
    <slot />
  </header>
</template>
