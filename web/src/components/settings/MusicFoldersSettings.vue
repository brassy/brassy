<script setup lang="ts">
import { Plus, Trash2 } from '@lucide/vue';
import { useQuery, useQueryClient } from '@tanstack/vue-query';
import { computed, ref } from 'vue';
import { api } from '@/api/client';
import { errorMessage } from '@/lib/errors';
import { refetchesOnLibraryChange } from '@/lib/queries';
import { useAuthStore } from '@/stores/auth';
import { useToastsStore } from '@/stores/toasts';

// The library's music folders: an admin adds and removes them and switches each one on or off.
const qc = useQueryClient();
const toasts = useToastsStore();
const auth = useAuthStore();
const settings = useQuery({ queryKey: ['settings'], queryFn: api.settings });
const dirs = computed(() => settings.data.value?.musicDirs ?? []);
const newDir = ref('');

async function saveDirs(list: string[]) {
  try {
    await api.updateSettings(list);
    await qc.invalidateQueries({ queryKey: ['settings'] });
  } catch (e) {
    toasts.error(e);
  }
}
async function addDir() {
  const d = newDir.value.trim();
  if (!d) return;
  await saveDirs([...dirs.value.map((x) => x.path), d]);
  newDir.value = '';
}
async function removeDir(path: string) {
  if (!confirm(`Remove ${path} from the library? Files on disk are not touched.`)) return;
  await saveDirs(dirs.value.filter((x) => x.path !== path).map((x) => x.path));
}
const switching = ref<Record<number, boolean>>({});
const switchErrors = ref<Record<number, string>>({});
async function setRootEnabled(id: number, enabled: boolean) {
  switching.value = { ...switching.value, [id]: true };
  const { [id]: _cleared, ...rest } = switchErrors.value;
  switchErrors.value = rest;
  try {
    await api.setRootEnabled(id, enabled);
    await qc.invalidateQueries({ predicate: refetchesOnLibraryChange });
  } catch (e) {
    switchErrors.value = { ...switchErrors.value, [id]: errorMessage(e) };
  } finally {
    switching.value = { ...switching.value, [id]: false };
  }
}
</script>

<template>
  <section>
    <h2 class="section-title">Music folders</h2>
    <ul class="space-y-2">
      <li v-for="d in dirs" :key="d.id" class="rounded-lg bg-zinc-500/5 px-3 py-2">
        <div class="flex items-center gap-3">
          <span
            class="min-w-0 flex-1 truncate font-mono text-sm"
            :class="{ 'opacity-50': !d.enabled }"
            :title="d.path"
            >{{ d.path }}</span
          >
          <span
            v-if="!d.available"
            class="shrink-0 rounded-full bg-amber-500/15 px-2 py-0.5 text-xs text-amber-600"
            >Not found</span
          >
          <button
            v-if="auth.isAdmin"
            type="button"
            role="switch"
            :aria-checked="d.enabled"
            :aria-label="`Show ${d.path} in the library`"
            :disabled="switching[d.id]"
            class="relative inline-flex h-6 w-10 shrink-0 items-center rounded-full transition-colors disabled:opacity-50"
            :class="d.enabled ? 'bg-accent' : 'bg-zinc-500/40'"
            @click="setRootEnabled(d.id, !d.enabled)"
          >
            <span
              class="inline-block h-4 w-4 rounded-full bg-white shadow transition-transform"
              :class="d.enabled ? 'translate-x-5' : 'translate-x-1'"
              aria-hidden="true"
            />
          </button>
          <span v-else class="shrink-0 text-xs text-zinc-500">{{ d.enabled ? 'On' : 'Off' }}</span>
          <button
            v-if="auth.isAdmin"
            class="btn-icon"
            :aria-label="`Remove ${d.path}`"
            @click="removeDir(d.path)"
          >
            <Trash2 class="h-4 w-4" aria-hidden="true" />
          </button>
        </div>
        <p v-if="switchErrors[d.id]" class="mt-1 text-xs text-red-500" role="alert">
          {{ switchErrors[d.id] }}
        </p>
      </li>
    </ul>
    <form v-if="auth.isAdmin" class="mt-3 flex gap-2" @submit.prevent="addDir">
      <input
        v-model="newDir"
        placeholder="/path/to/music"
        aria-label="Folder path"
        class="field min-w-0 flex-1 font-mono"
      />
      <button
        class="inline-flex items-center gap-1.5 rounded-lg bg-accent px-3 py-1.5 text-sm font-medium text-zinc-950"
      >
        <Plus class="h-4 w-4" aria-hidden="true" /> Add
      </button>
    </form>
  </section>
</template>
