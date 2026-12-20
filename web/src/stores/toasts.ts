import { defineStore } from 'pinia';
import { ref } from 'vue';
import { errorMessage } from '@/lib/errors';

export interface Toast {
  id: number;
  message: string;
  kind: 'info' | 'error';
}

export const useToastsStore = defineStore('toasts', () => {
  const toasts = ref<Toast[]>([]);
  let seq = 0;

  function push(message: string, kind: Toast['kind'] = 'info', timeout = 4000) {
    const id = ++seq;
    toasts.value.push({ id, message, kind });
    setTimeout(() => dismiss(id), timeout);
  }

  /** Shows a caught error as an error toast. */
  function error(e: unknown) {
    push(errorMessage(e), 'error');
  }

  function dismiss(id: number) {
    toasts.value = toasts.value.filter((t) => t.id !== id);
  }

  return { toasts, push, error, dismiss };
});
