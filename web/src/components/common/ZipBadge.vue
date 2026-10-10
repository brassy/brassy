<script setup lang="ts">
import { FolderArchive } from '@lucide/vue';

/** Marks an album whose files are played straight from a zip archive. */
defineProps<{ archive?: string }>();
</script>

<template>
  <span
    class="inline-flex items-center gap-1 rounded bg-zinc-500/10 px-1.5 py-0.5 font-mono text-[10px] font-semibold tracking-wide text-zinc-600 uppercase ring-1 ring-zinc-500/20 dark:text-zinc-300"
    :title="archive ? `Played straight from ${archive}` : 'Played straight from a zip archive'"
  >
    <FolderArchive class="h-3 w-3" aria-hidden="true" /> Zip
  </span>
</template>
