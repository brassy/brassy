<script setup lang="ts">
import { ref } from 'vue';
import { useRouter } from 'vue-router';
import { useAuthStore } from '@/stores/auth';
import { errorMessage } from '@/lib/errors';

const auth = useAuthStore();
const router = useRouter();
const code = ref('');
const username = ref('');
const password = ref('');
const repeat = ref('');
const error = ref('');
const busy = ref(false);

async function submit() {
  error.value = '';
  if (password.value !== repeat.value) {
    error.value = 'The passwords do not match.';
    return;
  }
  busy.value = true;
  try {
    await auth.setup(code.value, username.value, password.value);
    await router.replace({ name: 'account' });
  } catch (e) {
    error.value = errorMessage(e);
  } finally {
    busy.value = false;
  }
}
</script>

<template>
  <main class="flex min-h-dvh items-center justify-center p-4">
    <form class="w-full max-w-sm space-y-4" @submit.prevent="submit">
      <h1 class="text-2xl font-semibold tracking-tight">Create the admin account</h1>
      <p class="text-sm text-zinc-500">
        Logins are on and there is no account yet. Enter the setup code from the server log (for a
        container, <code>docker logs brassyd</code>) and choose your username and password.
      </p>
      <label class="block">
        <span class="mb-1 block text-sm text-zinc-500">Setup code</span>
        <input
          v-model="code"
          class="field font-mono tracking-widest uppercase"
          autocomplete="one-time-code"
          required
          autofocus
        />
      </label>
      <label class="block">
        <span class="mb-1 block text-sm text-zinc-500">Username</span>
        <input v-model="username" class="field" autocomplete="username" required />
      </label>
      <label class="block">
        <span class="mb-1 block text-sm text-zinc-500">Password (at least 8 characters)</span>
        <input
          v-model="password"
          class="field"
          type="password"
          autocomplete="new-password"
          minlength="8"
          required
        />
      </label>
      <label class="block">
        <span class="mb-1 block text-sm text-zinc-500">Repeat the password</span>
        <input
          v-model="repeat"
          class="field"
          type="password"
          autocomplete="new-password"
          required
        />
      </label>
      <p v-if="error" class="text-sm text-red-600 dark:text-red-400" role="alert">{{ error }}</p>
      <button class="primary w-full" :disabled="busy">Create account</button>
    </form>
  </main>
</template>

<style scoped>
@reference '../styles/main.css';
.field {
  @apply w-full rounded-lg border border-zinc-300 bg-transparent px-3 py-2 dark:border-zinc-700;
}
.primary {
  @apply rounded-lg bg-accent px-4 py-2 font-medium text-zinc-950 disabled:opacity-50;
}
</style>
