import { defineStore } from 'pinia';
import { ref } from 'vue';

export interface ScanProgress {
  running: boolean;
  scanned: number;
  total: number;
  current: string;
}

export const useScanStore = defineStore('scan', () => {
  const progress = ref<ScanProgress>({ running: false, scanned: 0, total: 0, current: '' });
  function set(p: ScanProgress) {
    progress.value = p;
  }
  return { progress, set };
});
