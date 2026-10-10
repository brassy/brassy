<script setup lang="ts">
import { ChevronRight, Folder, FolderArchive } from '@lucide/vue';
import { computed, ref } from 'vue';
import type { AlbumFolder } from '@/api/types';
import CopyButton from '@/components/common/CopyButton.vue';
import { folderLabel, isArchive } from '@/lib/archive';
import { formatBytes } from '@/lib/format';

const props = defineProps<{ folders: AlbumFolder[]; sizeBytes: number; fileCount: number }>();
const expanded = ref(false);
const shown = computed(() => (props.folders.length === 1 || expanded.value ? props.folders : []));

/** Breadcrumb parts of a folder: the music folder, then each folder down to the album's. */
function crumbs(f: AlbumFolder) {
  const parts = f.dir ? f.dir.split('/') : [];
  return [
    { label: f.rootName, path: [String(f.rootId)] },
    ...parts.map((p, i) => ({
      label: folderLabel(p),
      path: [String(f.rootId), ...parts.slice(0, i + 1)],
    })),
  ];
}
const files = computed(() => `${props.fileCount} ${props.fileCount === 1 ? 'file' : 'files'}`);
</script>

<template>
  <div class="text-xs text-zinc-500" data-testid="album-location">
    <ul v-if="shown.length" class="space-y-1">
      <li
        v-for="f in shown"
        :key="f.path"
        class="flex min-w-0 items-center gap-1.5"
        :title="f.path"
      >
        <FolderArchive
          v-if="isArchive(f.dir)"
          class="h-3.5 w-3.5 shrink-0"
          aria-label="Zip archive"
        />
        <Folder v-else class="h-3.5 w-3.5 shrink-0" aria-hidden="true" />
        <!-- One short line: every folder name is capped and cut with an ellipsis; the full path is on hover. -->
        <nav class="flex min-w-0 items-center gap-0.5" aria-label="Location">
          <template v-for="(c, i) in crumbs(f)" :key="c.path.join('/')">
            <ChevronRight v-if="i > 0" class="h-3 w-3 shrink-0" aria-hidden="true" />
            <RouterLink
              :to="{ name: 'folders', params: { path: c.path } }"
              class="min-w-0 truncate hover:text-zinc-800 hover:underline dark:hover:text-zinc-200"
              :class="i < crumbs(f).length - 1 ? 'max-w-40 shrink-0' : 'max-w-72'"
              >{{ c.label }}</RouterLink
            >
          </template>
        </nav>
        <CopyButton :text="f.path" label="path" class="-my-1" />
      </li>
    </ul>
    <p class="mt-1 flex flex-wrap items-center gap-x-1.5">
      <button
        v-if="folders.length > 1"
        type="button"
        class="inline-flex items-center gap-1 hover:text-zinc-800 hover:underline dark:hover:text-zinc-200"
        :aria-expanded="expanded"
        @click="expanded = !expanded"
      >
        <Folder class="h-3.5 w-3.5" aria-hidden="true" /> {{ folders.length }} folders
      </button>
      <span v-if="folders.length > 1" aria-hidden="true">·</span>
      <span>{{ formatBytes(sizeBytes) }} · {{ files }}</span>
    </p>
  </div>
</template>
