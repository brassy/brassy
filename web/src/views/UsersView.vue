<script setup lang="ts">
import { Pencil, Plus, Trash2 } from '@lucide/vue';
import { useQuery, useQueryClient } from '@tanstack/vue-query';
import { ref } from 'vue';
import { api } from '@/api/client';
import type { User } from '@/api/types';
import ModalDialog from '@/components/common/ModalDialog.vue';
import { useAuthStore } from '@/stores/auth';
import { useToastsStore } from '@/stores/toasts';

const auth = useAuthStore();
const qc = useQueryClient();
const toasts = useToastsStore();
const users = useQuery({ queryKey: ['users'], queryFn: api.users });

const fail = (e: unknown) => toasts.push(e instanceof Error ? e.message : String(e), 'error');
const refresh = () => qc.invalidateQueries({ queryKey: ['users'] });

const newName = ref('');
const newPassword = ref('');
const newAdmin = ref(false);

async function add() {
  try {
    await api.createUser(newName.value, newPassword.value, newAdmin.value);
    toasts.push(`Created ${newName.value}`);
    newName.value = newPassword.value = '';
    newAdmin.value = false;
    await refresh();
  } catch (e) {
    fail(e);
  }
}

/** The user being edited in the dialog, with the form's values. */
const editing = ref<{ user: User; username: string; password: string; admin: boolean } | null>(
  null,
);

function edit(u: User) {
  editing.value = { user: u, username: u.username, password: '', admin: u.admin };
}

async function save() {
  const e = editing.value;
  if (!e) return;
  const patch: { username?: string; password?: string; admin?: boolean } = {};
  if (e.username !== e.user.username) patch.username = e.username;
  if (e.password) patch.password = e.password;
  if (e.admin !== e.user.admin) patch.admin = e.admin;
  try {
    if (Object.keys(patch).length) await api.updateUser(e.user.id, patch);
    editing.value = null;
    await refresh();
    if (e.user.id === auth.user?.id) await auth.load(); // own name or role changed
  } catch (err) {
    fail(err);
  }
}

async function remove(u: User) {
  if (!confirm(`Delete ${u.username}? Their sessions, API tokens and app passwords go too.`))
    return;
  try {
    await api.deleteUser(u.id);
    await refresh();
  } catch (e) {
    fail(e);
  }
}
</script>

<template>
  <div class="max-w-3xl space-y-10 p-4 md:p-8">
    <h1 class="text-2xl font-semibold tracking-tight">Users</h1>

    <section>
      <ul class="space-y-2">
        <li
          v-for="u in users.data.value?.items"
          :key="u.id"
          class="flex items-center gap-3 rounded-lg bg-zinc-500/5 px-3 py-2 text-sm"
        >
          <span class="min-w-0 flex-1 truncate">
            {{ u.username }}
            <span v-if="u.id === auth.user?.id" class="text-xs text-zinc-500">(you)</span>
          </span>
          <span class="text-xs text-zinc-500">{{ u.admin ? 'admin' : 'user' }}</span>
          <button class="icon" :aria-label="`Edit ${u.username}`" @click="edit(u)">
            <Pencil class="h-4 w-4" aria-hidden="true" />
          </button>
          <button class="icon" :aria-label="`Delete ${u.username}`" @click="remove(u)">
            <Trash2 class="h-4 w-4" aria-hidden="true" />
          </button>
        </li>
      </ul>
    </section>

    <section>
      <h2 class="mb-3 text-lg font-semibold">Add a user</h2>
      <form class="grid max-w-sm gap-2" @submit.prevent="add">
        <input
          v-model="newName"
          class="field"
          placeholder="Username"
          aria-label="Username"
          autocomplete="off"
          required
        />
        <input
          v-model="newPassword"
          type="password"
          class="field"
          placeholder="Password (at least 8 characters)"
          aria-label="Password"
          autocomplete="new-password"
          minlength="8"
          required
        />
        <label class="flex items-center gap-2 text-sm">
          <input v-model="newAdmin" type="checkbox" class="accent-accent" /> Admin
        </label>
        <button class="btn justify-self-start">
          <Plus class="h-4 w-4" aria-hidden="true" /> Add
        </button>
      </form>
    </section>

    <ModalDialog v-if="editing" :title="`Edit ${editing.user.username}`" @close="editing = null">
      <form class="grid gap-3" @submit.prevent="save">
        <label class="grid gap-1 text-sm">
          <span class="text-zinc-500">Username</span>
          <input v-model="editing.username" class="field" required />
        </label>
        <label class="grid gap-1 text-sm">
          <span class="text-zinc-500">New password (leave empty to keep it)</span>
          <input
            v-model="editing.password"
            type="password"
            class="field"
            autocomplete="new-password"
            minlength="8"
          />
        </label>
        <p v-if="editing.password" class="text-xs text-zinc-500">
          A new password signs {{ editing.user.username }} out everywhere.
        </p>
        <label class="flex items-center gap-2 text-sm">
          <input v-model="editing.admin" type="checkbox" class="accent-accent" /> Admin
        </label>
        <div class="flex justify-end gap-2">
          <button type="button" class="btn" @click="editing = null">Cancel</button>
          <button class="btn">Save</button>
        </div>
      </form>
    </ModalDialog>
  </div>
</template>

<style scoped>
@reference '../styles/main.css';
.btn {
  @apply inline-flex items-center gap-1.5 rounded-full border border-zinc-300 px-4 py-1.5 text-sm hover:bg-zinc-500/10 disabled:opacity-50 dark:border-zinc-700;
}
.icon {
  @apply inline-flex h-8 w-8 items-center justify-center rounded-full hover:bg-zinc-500/15;
}
.field {
  @apply rounded-lg border border-zinc-300 bg-transparent px-3 py-1.5 text-sm dark:border-zinc-700;
}
</style>
