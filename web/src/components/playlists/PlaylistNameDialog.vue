<script setup lang="ts">
import { ref } from 'vue';
import ModalDialog from '@/components/common/ModalDialog.vue';

const props = withDefaults(defineProps<{ title: string; initial?: string; confirm?: string }>(), {
  initial: '',
  confirm: 'Save',
});
const emit = defineEmits<{ submit: [name: string]; close: [] }>();
const name = ref(props.initial);

function submit() {
  const n = name.value.trim();
  if (n) emit('submit', n);
}
</script>

<template>
  <ModalDialog :title="title" @close="emit('close')">
    <form class="flex flex-col gap-4" @submit.prevent="submit">
      <label class="flex flex-col gap-1 text-sm">
        <span class="text-zinc-500">Name</span>
        <input
          v-model="name"
          type="text"
          maxlength="200"
          autofocus
          class="rounded-lg border border-zinc-300 bg-transparent px-3 py-2 dark:border-zinc-700"
        />
      </label>
      <div class="flex justify-end gap-2">
        <button type="button" class="dialog-button" @click="emit('close')">Cancel</button>
        <button
          type="submit"
          class="dialog-button bg-accent font-semibold text-zinc-950 hover:brightness-110 disabled:opacity-50"
          :disabled="!name.trim()"
        >
          {{ confirm }}
        </button>
      </div>
    </form>
  </ModalDialog>
</template>

<style scoped>
@reference '../../styles/main.css';
.dialog-button {
  @apply rounded-full px-4 py-1.5 text-sm hover:bg-zinc-500/10;
}
</style>
