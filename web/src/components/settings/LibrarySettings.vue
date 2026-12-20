<script setup lang="ts">
import { RefreshCw } from '@lucide/vue';
import { useQuery } from '@tanstack/vue-query';
import { api } from '@/api/client';
import { formatBytes, formatLongDuration } from '@/lib/format';
import { useAuthStore } from '@/stores/auth';
import { useScanStore } from '@/stores/scan';
import { useToastsStore } from '@/stores/toasts';

// The library's size, the rescan buttons, scan progress and the files a scan could not read.
const toasts = useToastsStore();
const scan = useScanStore();
const auth = useAuthStore();
const stats = useQuery({ queryKey: ['stats'], queryFn: api.stats });
const scanStatus = useQuery({
  queryKey: ['scan'],
  queryFn: api.scanStatus,
  refetchInterval: () => (scan.progress.running ? 1000 : false),
});

async function rescan(full: boolean) {
  try {
    await api.startScan(full);
    scan.set({ running: true, scanned: 0, total: 0, current: '' });
    toasts.push(full ? 'Full rescan started' : 'Rescan started');
  } catch (e) {
    toasts.error(e);
  }
}
</script>

<template>
  <section>
    <h2 class="mb-3 text-lg font-semibold">Library</h2>
    <p v-if="stats.data.value" class="text-sm text-zinc-500">
      {{ stats.data.value.tracks }} tracks · {{ stats.data.value.albums }} albums ·
      {{ stats.data.value.artists }} artists ·
      {{ formatLongDuration(stats.data.value.durationMs) }} ·
      {{ formatBytes(stats.data.value.sizeBytes) }}
    </p>
    <div v-if="auth.isAdmin" class="mt-3 flex flex-wrap gap-2">
      <button class="btn-outline" :disabled="scan.progress.running" @click="rescan(false)">
        <RefreshCw class="h-4 w-4" aria-hidden="true" /> Rescan
      </button>
      <button class="btn-outline" :disabled="scan.progress.running" @click="rescan(true)">
        Full rescan
      </button>
    </div>
    <p v-if="scan.progress.running" class="mt-2 truncate text-sm text-zinc-500" role="status">
      Scanning: {{ scan.progress.scanned }} files · {{ scan.progress.current }}
    </p>
    <details v-if="scanStatus.data.value?.errors?.length" class="mt-2 text-sm">
      <summary class="cursor-pointer text-amber-600">
        {{ scanStatus.data.value.errors.length }} files could not be read
      </summary>
      <ul class="mt-2 space-y-1 font-mono text-xs">
        <li v-for="e in scanStatus.data.value.errors" :key="e.path">{{ e.path }}: {{ e.error }}</li>
      </ul>
    </details>
  </section>
</template>
