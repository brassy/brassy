<script setup lang="ts">
import { computed } from 'vue';

const props = defineProps<{ label?: string; hires?: boolean }>();
const isHiRes = computed(() => {
  if (props.hires !== undefined) return props.hires;
  const m = props.label?.match(/(\d+)\/([\d.]+)/);
  return !!m && (Number(m[1]) > 16 || Number(m[2]) > 48);
});
</script>

<template>
  <span
    v-if="label"
    class="inline-flex items-center rounded px-1.5 py-0.5 font-mono text-[10px] font-semibold tracking-wide uppercase"
    :class="
      isHiRes
        ? 'bg-amber-400/15 text-amber-600 ring-1 ring-amber-500/30 dark:text-amber-300'
        : 'bg-zinc-500/10 text-zinc-600 ring-1 ring-zinc-500/20 dark:text-zinc-300'
    "
    >{{ label }}</span
  >
</template>
