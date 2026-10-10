<script setup lang="ts">
import { Heart } from '@lucide/vue';
import { ref, watch } from 'vue';
import type { StarKind } from '@/api/types';
import { useAnnotations } from '@/composables/useAnnotations';

const props = withDefaults(
  defineProps<{
    kind: StarKind;
    id: number;
    starred: boolean;
    label: string;
    size?: 'sm' | 'md';
  }>(),
  { size: 'md' },
);
const { setStarred } = useAnnotations();
// Shown at once; put back if the server refuses.
const on = ref(props.starred);
watch(
  () => props.starred,
  (v) => (on.value = v),
);

async function toggle() {
  const next = !on.value;
  on.value = next;
  if (!(await setStarred(props.kind, props.id, next))) on.value = !next;
}
</script>

<template>
  <button
    type="button"
    :aria-label="on ? `Remove ${label} from favourites` : `Add ${label} to favourites`"
    :title="on ? 'Remove from favourites' : 'Add to favourites'"
    :aria-pressed="on"
    class="inline-flex shrink-0 items-center justify-center rounded-full transition hover:bg-zinc-500/15"
    :class="[on ? 'text-accent' : 'text-zinc-500', size === 'sm' ? 'h-8 w-8' : 'h-10 w-10']"
    @click.stop="toggle"
  >
    <Heart
      :class="[size === 'sm' ? 'h-4 w-4' : 'h-5 w-5', on && 'fill-current']"
      aria-hidden="true"
    />
  </button>
</template>
