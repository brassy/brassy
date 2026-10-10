<script setup lang="ts">
import { Check, Copy } from '@lucide/vue';
import { onBeforeUnmount, ref } from 'vue';
import { copyText } from '@/lib/clipboard';
import { useToastsStore } from '@/stores/toasts';

const props = defineProps<{ text: string; label: string }>();
const toasts = useToastsStore();
const copied = ref(false);
let timer: ReturnType<typeof setTimeout> | undefined;

async function copy() {
  if (!(await copyText(props.text))) {
    toasts.push('Could not copy to the clipboard', 'error');
    return;
  }
  copied.value = true;
  clearTimeout(timer);
  timer = setTimeout(() => (copied.value = false), 1500);
}
onBeforeUnmount(() => clearTimeout(timer));
</script>

<template>
  <button
    type="button"
    class="inline-flex h-6 w-6 shrink-0 items-center justify-center rounded text-zinc-500 hover:bg-zinc-500/15 hover:text-zinc-800 dark:hover:text-zinc-200"
    :aria-label="copied ? `${label} copied` : `Copy ${label}`"
    :title="copied ? 'Copied' : `Copy ${label}`"
    @click.stop="copy"
  >
    <Check v-if="copied" class="h-3.5 w-3.5 text-accent" aria-hidden="true" />
    <Copy v-else class="h-3.5 w-3.5" aria-hidden="true" />
  </button>
</template>
