<script setup lang="ts">
import { ref } from 'vue';
import { useRoute, useRouter } from 'vue-router';
import { ApiError } from '@/api/client';
import { safeRedirect, useAuthStore } from '@/stores/auth';

const auth = useAuthStore();
const route = useRoute();
const router = useRouter();
const username = ref('');
const password = ref('');
const error = ref('');
const busy = ref(false);

async function submit() {
  busy.value = true;
  error.value = '';
  try {
    await auth.login(username.value, password.value);
    await router.replace(safeRedirect(route.query.redirect));
  } catch (e) {
    password.value = '';
    error.value =
      e instanceof ApiError && e.status === 401
        ? 'Wrong username or password.'
        : e instanceof Error
          ? e.message
          : String(e);
  } finally {
    busy.value = false;
  }
}
</script>

<template>
  <main class="flex min-h-dvh items-center justify-center p-4">
    <form class="w-full max-w-sm space-y-4" @submit.prevent="submit">
      <h1 class="text-2xl font-semibold tracking-tight">Log in to Brassy</h1>
      <label class="block">
        <span class="mb-1 block text-sm text-zinc-500">Username</span>
        <input v-model="username" class="field" autocomplete="username" required autofocus />
      </label>
      <label class="block">
        <span class="mb-1 block text-sm text-zinc-500">Password</span>
        <input
          v-model="password"
          class="field"
          type="password"
          autocomplete="current-password"
          required
        />
      </label>
      <p v-if="error" class="text-sm text-red-600 dark:text-red-400" role="alert">{{ error }}</p>
      <button class="primary w-full" :disabled="busy">Log in</button>
      <p class="text-xs text-zinc-500">
        Forgot your password? An admin can set a new one on the Users page, or on the server with
        <code>brassyd user passwd &lt;name&gt;</code>.
      </p>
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
