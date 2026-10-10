<script setup lang="ts">
import { Star } from '@lucide/vue';
import { ref, watch } from 'vue';
import type { StarKind } from '@/api/types';
import { useAnnotations } from '@/composables/useAnnotations';

const props = defineProps<{ kind: StarKind; id: number; rating: number; label: string }>();
const { setRating } = useAnnotations();
const value = ref(props.rating);
const hover = ref(0);
watch(
  () => props.rating,
  (v) => (value.value = v),
);

/** Picking the current rating again clears it. */
async function rate(n: number) {
  const before = value.value;
  value.value = n === before ? 0 : n;
  if (!(await setRating(props.kind, props.id, value.value))) value.value = before;
}
</script>

<template>
  <div
    class="inline-flex items-center"
    role="group"
    :aria-label="`Rating for ${label}`"
    @mouseleave="hover = 0"
  >
    <button
      v-for="n in 5"
      :key="n"
      type="button"
      class="p-0.5 transition hover:scale-110"
      :class="n <= (hover || value) ? 'text-accent' : 'text-zinc-400 dark:text-zinc-600'"
      :aria-label="n === value ? `Clear rating (${n} of 5)` : `Rate ${n} of 5`"
      :aria-pressed="n <= value"
      @mouseenter="hover = n"
      @click="rate(n)"
    >
      <Star class="h-4 w-4" :class="{ 'fill-current': n <= (hover || value) }" aria-hidden="true" />
    </button>
  </div>
</template>
