<script setup lang="ts">
import { LogOut } from '@lucide/vue';
import { useQuery, useQueryClient } from '@tanstack/vue-query';
import { ref } from 'vue';
import { useRouter } from 'vue-router';
import { api, ApiError } from '@/api/client';
import type { LoginSession } from '@/api/types';
import CredentialList from '@/components/account/CredentialList.vue';
import { formatPlayedAt } from '@/lib/format';
import { useAuthStore } from '@/stores/auth';
import { useToastsStore } from '@/stores/toasts';

const auth = useAuthStore();
const router = useRouter();
const qc = useQueryClient();
const toasts = useToastsStore();
const sessions = useQuery({ queryKey: ['me', 'sessions'], queryFn: api.loginSessions });

const current = ref('');
const next = ref('');
const repeat = ref('');
const pwError = ref('');

async function changePassword() {
  pwError.value = '';
  if (next.value !== repeat.value) {
    pwError.value = 'The new passwords do not match.';
    return;
  }
  try {
    await api.changePassword(current.value, next.value);
    current.value = next.value = repeat.value = '';
    toasts.push('Password changed. Your other sessions were signed out.');
    await qc.invalidateQueries({ queryKey: ['me', 'sessions'] });
  } catch (e) {
    pwError.value =
      e instanceof ApiError && e.code === 'wrong_password'
        ? 'The current password is wrong.'
        : e instanceof Error
          ? e.message
          : String(e);
  }
}

async function signOutSession(s: LoginSession) {
  try {
    await api.deleteLoginSession(s.id);
    await qc.invalidateQueries({ queryKey: ['me', 'sessions'] });
  } catch (e) {
    toasts.push(e instanceof Error ? e.message : String(e), 'error');
  }
}

async function logout() {
  await auth.logout();
  await router.replace({ name: 'login' });
}
</script>

<template>
  <div class="max-w-3xl space-y-10 p-4 md:p-8">
    <div class="flex items-center gap-4">
      <h1 class="flex-1 text-2xl font-semibold tracking-tight">
        {{ auth.user?.username }}
        <span v-if="auth.user?.admin" class="ml-2 align-middle text-xs font-normal text-zinc-500"
          >admin</span
        >
      </h1>
      <button class="btn" @click="logout">
        <LogOut class="h-4 w-4" aria-hidden="true" /> Sign out
      </button>
    </div>

    <section>
      <h2 class="mb-3 text-lg font-semibold">Password</h2>
      <form class="grid max-w-sm gap-2" @submit.prevent="changePassword">
        <input
          v-model="current"
          type="password"
          class="field"
          placeholder="Current password"
          aria-label="Current password"
          autocomplete="current-password"
          required
        />
        <input
          v-model="next"
          type="password"
          class="field"
          placeholder="New password (at least 8 characters)"
          aria-label="New password"
          autocomplete="new-password"
          minlength="8"
          required
        />
        <input
          v-model="repeat"
          type="password"
          class="field"
          placeholder="Repeat the new password"
          aria-label="Repeat the new password"
          autocomplete="new-password"
          required
        />
        <p v-if="pwError" class="text-sm text-red-600 dark:text-red-400" role="alert">
          {{ pwError }}
        </p>
        <button class="btn justify-self-start">Change password</button>
      </form>
    </section>

    <section>
      <h2 class="mb-3 text-lg font-semibold">Sessions</h2>
      <p class="mb-3 text-xs text-zinc-500">Browsers logged in to this account.</p>
      <ul class="space-y-2">
        <li
          v-for="s in sessions.data.value?.items"
          :key="s.id"
          class="flex items-center gap-3 rounded-lg bg-zinc-500/5 px-3 py-2 text-sm"
        >
          <div class="min-w-0 flex-1">
            <p class="truncate" :title="s.userAgent">{{ s.userAgent || 'Unknown browser' }}</p>
            <p class="text-xs text-zinc-500">
              {{ s.ip }} · last used {{ formatPlayedAt(s.lastSeenAt) }}
            </p>
          </div>
          <span v-if="s.current" class="text-xs text-zinc-500">this browser</span>
          <button v-else class="btn" @click="signOutSession(s)">Sign out</button>
        </li>
      </ul>
    </section>

    <section>
      <h2 class="mb-1 text-lg font-semibold">App passwords</h2>
      <p class="mb-3 text-xs text-zinc-500">
        For Subsonic apps such as Substreamer or Symfonium: log in with your username and an app
        password. Your account password does not work there. Create one per app, so you can revoke
        it alone.
      </p>
      <CredentialList
        query-key="app-passwords"
        noun="app password"
        placeholder="App name, such as Symfonium"
        :list="api.appPasswords"
        :create="api.createAppPassword"
        :remove="api.deleteAppPassword"
      />
    </section>

    <section>
      <h2 class="mb-1 text-lg font-semibold">API tokens</h2>
      <p class="mb-3 text-xs text-zinc-500">
        For scripts and for apps that support API keys: send it as
        <code>Authorization: Bearer …</code> to <code>/api/v1</code>, or as <code>apiKey</code> to
        <code>/rest</code>. It acts as you, with your role.
      </p>
      <CredentialList
        query-key="tokens"
        noun="API token"
        placeholder="What it is for, such as backup script"
        :list="api.tokens"
        :create="api.createToken"
        :remove="api.deleteToken"
      />
    </section>
  </div>
</template>

<style scoped>
@reference '../styles/main.css';
.btn {
  @apply inline-flex items-center gap-1.5 rounded-full border border-zinc-300 px-4 py-1.5 text-sm hover:bg-zinc-500/10 disabled:opacity-50 dark:border-zinc-700;
}
.field {
  @apply rounded-lg border border-zinc-300 bg-transparent px-3 py-1.5 text-sm dark:border-zinc-700;
}
</style>
