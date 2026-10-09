<script setup lang="ts">
import { onMounted, ref } from 'vue';

defineProps<{ title: string }>();
const emit = defineEmits<{ close: [] }>();
const dialog = ref<HTMLDialogElement>();

// A native modal dialog traps focus, closes on Escape and marks the page inert.
onMounted(() => dialog.value?.showModal());

function onClick(e: MouseEvent) {
  if (e.target === dialog.value) emit('close'); // a click on the backdrop
}
</script>

<template>
  <dialog
    ref="dialog"
    class="m-auto w-[calc(100%-2rem)] max-w-md rounded-2xl border border-zinc-200 bg-white p-0 text-zinc-900 shadow-2xl backdrop:bg-black/50 backdrop:backdrop-blur-sm dark:border-zinc-700 dark:bg-zinc-900 dark:text-zinc-100"
    :aria-label="title"
    @cancel.prevent="emit('close')"
    @click="onClick"
  >
    <div class="p-5">
      <h2 class="mb-4 text-lg font-semibold">{{ title }}</h2>
      <slot />
    </div>
  </dialog>
</template>
