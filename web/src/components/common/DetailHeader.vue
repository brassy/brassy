<script setup lang="ts">
import { headingSize } from '@/lib/format';

// The head of an album, playlist or Spotify page: the cover, then a small label, the title sized
// to its length and whatever the page adds below it (details, buttons). tag is the title's
// heading level: h2 where the page already has an h1.
withDefaults(defineProps<{ label?: string; title: string; tag?: 'h1' | 'h2' }>(), {
  label: '',
  tag: 'h1',
});
</script>

<template>
  <header class="flex flex-col gap-6 sm:flex-row sm:items-start">
    <slot name="cover" />
    <div class="min-w-0">
      <p
        class="flex items-center gap-1 text-xs font-semibold tracking-wider text-zinc-500 uppercase"
      >
        <slot name="label">{{ label }}</slot>
      </p>
      <component
        :is="tag"
        class="mt-1 font-bold tracking-tight break-words"
        :class="headingSize(title)"
        :title="title"
      >
        {{ title }}
      </component>
      <slot />
    </div>
  </header>
</template>
