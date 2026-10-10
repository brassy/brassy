<script setup lang="ts">
import { computed, ref } from 'vue';

const props = withDefaults(
  defineProps<{
    value: number;
    max: number;
    label: string;
    disabled?: boolean;
    /** Formats a value for the hover tooltip; without it there is no tooltip. */
    format?: (value: number) => string;
  }>(),
  {
    disabled: false,
    format: undefined,
  },
);
const emit = defineEmits<{ change: [number]; preview: [number | null] }>();

const root = ref<HTMLElement>();
const dragging = ref<number | null>(null);
/** The value under the pointer while it is over the bar. */
const hovered = ref<number | null>(null);
const shown = computed(() => dragging.value ?? props.value);
const inactive = computed(() => props.disabled || props.max <= 0);

const percent = (v: number) =>
  props.max > 0 ? Math.min(100, Math.max(0, (v / props.max) * 100)) : 0;
const pct = computed(() => percent(shown.value));
/** Where the tooltip points: the value being dragged to, or else the one under the pointer. */
const target = computed(() => dragging.value ?? hovered.value);

function onPointerMove(e: PointerEvent) {
  if (inactive.value || !root.value) return;
  const rect = root.value.getBoundingClientRect();
  if (rect.width <= 0) return;
  const ratio = Math.min(1, Math.max(0, (e.clientX - rect.left) / rect.width));
  hovered.value = ratio * props.max;
}
function onPointerLeave() {
  hovered.value = null;
}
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
  <div
    ref="root"
    class="group relative flex h-4 w-full items-center"
    @pointermove="onPointerMove"
    @pointerleave="onPointerLeave"
  >
    <div
      class="relative h-1 w-full overflow-hidden rounded-full bg-zinc-500/25 transition-[height] group-hover:h-1.5"
    >
      <!-- How far a click would jump, under the current position. -->
      <div
        v-if="hovered !== null && dragging === null"
        class="absolute inset-y-0 left-0 bg-zinc-500/30"
        :style="{ width: `${percent(hovered)}%` }"
        data-testid="slider-hover"
      />
      <div
        class="relative h-full rounded-full bg-zinc-700 group-hover:bg-accent dark:bg-zinc-200"
        :style="{ width: `${pct}%` }"
      />
    </div>
    <span
      v-if="!inactive"
      class="pointer-events-none absolute top-1/2 h-3 w-3 -translate-x-1/2 -translate-y-1/2 rounded-full bg-accent opacity-0 shadow transition-opacity group-hover:opacity-100"
      :class="{ 'opacity-100': dragging !== null }"
      :style="{ left: `${pct}%` }"
      aria-hidden="true"
    />
    <span
      v-if="format && target !== null && !inactive"
      class="pointer-events-none absolute bottom-full mb-1.5 -translate-x-1/2 z-20 rounded bg-zinc-800 px-1.5 py-0.5 text-[11px] font-medium text-zinc-50 tabular-nums shadow-lg ring-1 ring-white/15"
      :style="{ left: `${percent(target)}%` }"
      aria-hidden="true"
      data-testid="slider-tooltip"
      >{{ format(target) }}</span
    >
    <input
      type="range"
      min="0"
      :max="max || 1"
      step="any"
      :value="shown"
      :aria-label="label"
      :aria-valuetext="format ? format(shown) : undefined"
      :disabled="inactive"
      class="seek-input absolute inset-0 w-full cursor-pointer opacity-0 disabled:cursor-default"
      @input="onInput"
      @change="onChange"
    />
  </div>
</template>

<style scoped>
/* The native slider is invisible; a 1 px thumb makes a click land exactly where the
   pointer is, as the hover tooltip says, even near the ends of the bar. */
.seek-input {
  appearance: none;
  margin: 0;
}
.seek-input::-webkit-slider-thumb {
  appearance: none;
  width: 1px;
  height: 1rem;
}
.seek-input::-moz-range-thumb {
  width: 1px;
  height: 1rem;
  border: 0;
}
</style>
