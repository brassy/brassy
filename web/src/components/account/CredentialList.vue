<script setup lang="ts">
import { Plus, Trash2 } from '@lucide/vue';
import { useQuery, useQueryClient } from '@tanstack/vue-query';
import { ref } from 'vue';
import type { Credential } from '@/api/types';
import CopyButton from '@/components/common/CopyButton.vue';
import { formatPlayedAt } from '@/lib/format';
import { useToastsStore } from '@/stores/toasts';

/** A list of API tokens or app passwords, with a form to create one and its secret shown once. */
const props = defineProps<{
  queryKey: string;
  /** What one of them is called, such as "app password". */
  noun: string;
  list: () => Promise<{ items: Credential[] }>;
  create: (name: string) => Promise<Credential>;
  remove: (id: number) => Promise<void>;
  placeholder: string;
}>();

const qc = useQueryClient();
const toasts = useToastsStore();
const items = useQuery({ queryKey: ['me', props.queryKey], queryFn: props.list });
const name = ref('');
/** The secret just created: the server shows it in this one response only. */
const created = ref<Credential | null>(null);

async function add() {
  try {
    created.value = await props.create(name.value);
    name.value = '';
    await qc.invalidateQueries({ queryKey: ['me', props.queryKey] });
  } catch (e) {
    toasts.push(e instanceof Error ? e.message : String(e), 'error');
  }
}

async function revoke(c: Credential) {
  if (!confirm(`Revoke the ${props.noun} “${c.name}”? Apps using it stop working.`)) return;
  try {
    await props.remove(c.id);
    if (created.value?.id === c.id) created.value = null;
    await qc.invalidateQueries({ queryKey: ['me', props.queryKey] });
  } catch (e) {
    toasts.push(e instanceof Error ? e.message : String(e), 'error');
  }
}
</script>

<template>
  <div>
    <div
      v-if="created?.secret"
      class="mb-3 rounded-lg border border-accent/40 bg-accent/10 p-3 text-sm"
      role="status"
    >
      <p class="mb-2">
        Your new {{ noun }} “{{ created.name }}”. Copy it now: it will not be shown again.
      </p>
      <div class="flex items-center gap-2">
        <code class="min-w-0 flex-1 truncate rounded bg-zinc-500/10 px-2 py-1 font-mono">{{
          created.secret
        }}</code>
        <CopyButton :text="created.secret" :label="noun" />
      </div>
    </div>
    <ul v-if="items.data.value?.items.length" class="space-y-2">
      <li
        v-for="c in items.data.value.items"
        :key="c.id"
        class="flex items-center gap-3 rounded-lg bg-zinc-500/5 px-3 py-2 text-sm"
      >
        <span class="min-w-0 flex-1 truncate">{{ c.name }}</span>
        <span class="hidden text-xs text-zinc-500 sm:inline">
          {{ c.lastUsedAt ? `last used ${formatPlayedAt(c.lastUsedAt)}` : 'never used' }}
        </span>
        <button
          class="inline-flex h-8 w-8 items-center justify-center rounded-full hover:bg-zinc-500/15"
          :aria-label="`Revoke ${c.name}`"
          @click="revoke(c)"
        >
          <Trash2 class="h-4 w-4" aria-hidden="true" />
        </button>
      </li>
    </ul>
    <p v-else-if="items.isSuccess.value" class="text-sm text-zinc-500">None yet.</p>
    <form class="mt-3 flex gap-2" @submit.prevent="add">
      <input
        v-model="name"
        :placeholder="placeholder"
        :aria-label="`Name of the new ${noun}`"
        maxlength="100"
        required
        class="min-w-0 flex-1 rounded-lg border border-zinc-300 bg-transparent px-3 py-1.5 text-sm dark:border-zinc-700"
      />
      <button
        class="inline-flex items-center gap-1.5 rounded-lg bg-accent px-3 py-1.5 text-sm font-medium text-zinc-950"
      >
        <Plus class="h-4 w-4" aria-hidden="true" /> Create
      </button>
    </form>
  </div>
</template>
