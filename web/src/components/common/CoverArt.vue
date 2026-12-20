<script setup lang="ts">
import { Disc3 } from '@lucide/vue';
import { computed, ref, watch } from 'vue';
import { artUrl } from '@/lib/format';

// A square cover: library artwork by artworkId, or an outside image such as Spotify's by src.
// With neither, or when the image fails to load, the fallback slot shows, a disc by default.
const props = withDefaults(
  defineProps<{
    artworkId?: number;
    artworkVersion?: string;
    src?: string | null;
    size?: number;
    alt?: string;
    rounded?: string;
  }>(),
  {
    size: 300,
    alt: '',
    rounded: 'rounded-md',
  },
);
const failed = ref(false);
watch(
  () => [props.artworkId, props.artworkVersion, props.src],
  () => (failed.value = false),
);
const url = computed(() => {
  if (failed.value) return undefined;
  return props.src || artUrl(props.artworkId, props.size, props.artworkVersion);
});
</script>

<template>
  <div class="relative aspect-square overflow-hidden bg-zinc-200 dark:bg-zinc-800" :class="rounded">
    <img
      v-if="url"
      :src="url"
      :alt="alt"
      loading="lazy"
      decoding="async"
      :referrerpolicy="src ? 'no-referrer' : undefined"
      class="h-full w-full object-cover"
      @error="failed = true"
    />
    <div
      v-else
      class="flex h-full w-full items-center justify-center text-zinc-400 dark:text-zinc-600"
    >
      <slot name="fallback">
        <Disc3 class="h-1/3 w-1/3" aria-hidden="true" />
      </slot>
    </div>
  </div>
</template>
