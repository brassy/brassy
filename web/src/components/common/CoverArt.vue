<script setup lang="ts">
import { Disc3 } from '@lucide/vue';
import { computed, ref, watch } from 'vue';
import { artUrl } from '@/lib/format';

const props = withDefaults(
  defineProps<{
    artworkId?: number;
    artworkVersion?: string;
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
  () => [props.artworkId, props.artworkVersion],
  () => (failed.value = false),
);
const src = computed(() =>
  failed.value ? undefined : artUrl(props.artworkId, props.size, props.artworkVersion),
);
</script>

<template>
  <div class="relative aspect-square overflow-hidden bg-zinc-200 dark:bg-zinc-800" :class="rounded">
    <img
      v-if="src"
      :src="src"
      :alt="alt"
      loading="lazy"
      decoding="async"
      class="h-full w-full object-cover"
      @error="failed = true"
    />
    <div
      v-else
      class="flex h-full w-full items-center justify-center text-zinc-400 dark:text-zinc-600"
    >
      <Disc3 class="h-1/3 w-1/3" aria-hidden="true" />
    </div>
  </div>
</template>
