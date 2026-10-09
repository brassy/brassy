<script setup lang="ts">
import { computed, ref } from 'vue';

const props = withDefaults(
  defineProps<{ value: number; max: number; label: string; disabled?: boolean }>(),
  {
    disabled: false,
  },
);
const emit = defineEmits<{ change: [number]; preview: [number | null] }>();

const dragging = ref<number | null>(null);
const shown = computed(() => dragging.value ?? props.value);
const pct = computed(() => (props.max > 0 ? Math.min(100, (shown.value / props.max) * 100) : 0));

function onInput(e: Event) {
  dragging.value = Number((e.target as HTMLInputElement).value);
  emit('preview', dragging.value);
}
function onChange(e: Event) {
  const v = Number((e.target as HTMLInputElement).value);
  dragging.value = null;
  emit('preview', null);
  emit('change', v);
}
</script>

<template>
  <div class="group relative flex h-4 w-full items-center">
    <div class="h-1 w-full overflow-hidden rounded-full bg-zinc-500/25">
      <div
        class="h-full rounded-full bg-zinc-700 group-hover:bg-accent dark:bg-zinc-200"
        :style="{ width: `${pct}%` }"
      />
    </div>
    <input
      type="range"
      min="0"
      :max="max || 1"
      step="any"
      :value="shown"
      :aria-label="label"
      :disabled="disabled || max <= 0"
      class="absolute inset-0 w-full cursor-pointer opacity-0 disabled:cursor-default"
      @input="onInput"
      @change="onChange"
    />
  </div>
</template>
