<script setup lang="ts">
import { ChevronRight, Folder as FolderIcon, FolderArchive, Play } from '@lucide/vue';
import { useQuery } from '@tanstack/vue-query';
import { computed } from 'vue';
import { useRoute } from 'vue-router';
import { api } from '@/api/client';
import EmptyState from '@/components/common/EmptyState.vue';
import LoadingSpinner from '@/components/common/LoadingSpinner.vue';
import PlayMenu from '@/components/common/PlayMenu.vue';
import TrackList from '@/components/library/TrackList.vue';
import { usePlayback } from '@/composables/usePlayback';
import { folderLabel, isArchive } from '@/lib/archive';

const route = useRoute();
const path = computed(() => {
  const p = route.params.path;
  return Array.isArray(p) ? p.join('/') : (p ?? '');
});
const q = useQuery({
  queryKey: computed(() => ['folder', path.value]),
  queryFn: () => api.folder(path.value),
});
const folder = computed(() => q.data.value);
const pb = usePlayback();

/** Breadcrumbs: [{label, path}], the root id is shown as the root's name. */
const crumbs = computed(() => {
  const parts = path.value ? path.value.split('/') : [];
  const out = [{ label: 'Folders', path: '' }];
  parts.forEach((p, i) =>
    out.push({
      label: i === 0 ? 'Library' : folderLabel(p),
      path: parts.slice(0, i + 1).join('/'),
    }),
  );
  return out;
});
const toFolder = (p: string) => ({ name: 'folders', params: { path: p ? p.split('/') : [] } });
</script>

<template>
  <div class="p-4 md:p-8">
    <nav
      class="mb-4 flex flex-wrap items-center gap-1 text-sm text-zinc-500"
      aria-label="Breadcrumb"
    >
      <template v-for="(c, i) in crumbs" :key="c.path">
        <ChevronRight v-if="i > 0" class="h-4 w-4" aria-hidden="true" />
        <RouterLink
          :to="toFolder(c.path)"
          class="hover:underline"
          :aria-current="i === crumbs.length - 1 ? 'page' : undefined"
          >{{ i === crumbs.length - 1 && folder ? folderLabel(folder.name) : c.label }}</RouterLink
        >
      </template>
    </nav>
    <LoadingSpinner v-if="q.isPending.value" />
    <EmptyState v-else-if="q.isError.value" title="Folder not found" />
    <template v-else-if="folder">
      <header class="mb-4 flex items-center gap-3">
        <h1 class="mr-auto flex min-w-0 items-center gap-2 text-2xl font-semibold tracking-tight">
          <span class="truncate">{{ folderLabel(folder.name) }}</span>
          <span
            v-if="isArchive(folder.name)"
            class="shrink-0 rounded-full bg-zinc-500/10 px-2 py-0.5 text-xs font-medium text-zinc-500"
            title="Played straight from the zip archive"
            >ZIP</span
          >
        </h1>
        <template v-if="path">
          <button
            type="button"
            class="inline-flex items-center gap-2 rounded-full bg-accent px-4 py-1.5 text-sm font-semibold text-zinc-950"
            @click="pb.enqueue({ folder: path })"
          >
            <Play class="h-4 w-4 fill-current" aria-hidden="true" /> Play folder
          </button>
          <PlayMenu :source="{ folder: path }" :label="folderLabel(folder.name)" />
        </template>
      </header>
      <ul
        v-if="folder.folders.length"
        class="mb-6 grid grid-cols-1 gap-1 sm:grid-cols-2 lg:grid-cols-3"
      >
        <li v-for="f in folder.folders" :key="f.path">
          <RouterLink
            :to="toFolder(f.path)"
            class="flex items-center gap-3 rounded-lg p-2 hover:bg-zinc-500/10"
          >
            <FolderArchive
              v-if="isArchive(f.name)"
              class="h-5 w-5 shrink-0 text-zinc-400"
              aria-label="Zip archive"
            />
            <FolderIcon v-else class="h-5 w-5 shrink-0 text-zinc-400" aria-hidden="true" />
            <span class="min-w-0 flex-1 truncate text-sm" :title="f.name">{{
              folderLabel(f.name)
            }}</span>
            <span class="text-xs text-zinc-500">{{ f.trackCount }}</span>
          </RouterLink>
        </li>
      </ul>
      <TrackList
        v-if="folder.tracks.length"
        :tracks="folder.tracks"
        show-album
        @play="pb.enqueue({ trackIds: folder!.tracks.map((t) => t.id) }, 'replace', true, $event)"
      />
      <EmptyState
        v-if="!folder.folders.length && !folder.tracks.length"
        title="This folder is empty"
      />
    </template>
  </div>
</template>
