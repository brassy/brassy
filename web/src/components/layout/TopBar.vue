<script setup lang="ts">
import { CircleUser, Search, Settings } from '@lucide/vue';
import { ref, watch } from 'vue';
import { useRoute, useRouter } from 'vue-router';
import { connected } from '@/composables/useEventsSocket';
import { useAuthStore } from '@/stores/auth';
import DevicePicker from './DevicePicker.vue';

const router = useRouter();
const auth = useAuthStore();
const route = useRoute();
const q = ref(typeof route.query.q === 'string' ? route.query.q : '');
let timer: ReturnType<typeof setTimeout> | undefined;

watch(q, (v) => {
  clearTimeout(timer);
  timer = setTimeout(() => {
    if (v.trim()) void router.replace({ name: 'search', query: { q: v } });
  }, 150);
});
watch(
  () => route.query.q,
  (v) => {
    if (route.name === 'search' && typeof v === 'string' && v !== q.value) q.value = v;
  },
);
</script>

<template>
  <header class="flex h-14 items-center gap-3 border-b border-zinc-200 px-4 dark:border-zinc-800">
    <RouterLink to="/" class="mr-2 hidden font-semibold tracking-tight md:block">musicd</RouterLink>
    <label class="relative max-w-md flex-1">
      <span class="sr-only">Search the library</span>
      <Search
        class="pointer-events-none absolute top-1/2 left-3 h-4 w-4 -translate-y-1/2 text-zinc-400"
        aria-hidden="true"
      />
      <input
        id="global-search"
        v-model="q"
        type="search"
        placeholder="Search…  ( / )"
        autocomplete="off"
        class="w-full rounded-full border border-zinc-300 bg-transparent py-1.5 pr-3 pl-9 text-sm placeholder:text-zinc-400 dark:border-zinc-700"
        @keydown.enter="q.trim() && router.push({ name: 'search', query: { q } })"
      />
    </label>
    <span
      v-if="!connected"
      class="hidden rounded-full bg-amber-500/15 px-2 py-0.5 text-xs text-amber-600 sm:inline dark:text-amber-300"
      role="status"
      >Reconnecting…</span
    >
    <div class="ml-auto flex items-center gap-2">
      <DevicePicker />
      <RouterLink
        :to="{ name: 'settings' }"
        class="hidden h-9 w-9 items-center justify-center rounded-full hover:bg-zinc-500/10 sm:flex md:hidden"
        aria-label="Settings"
      >
        <Settings class="h-5 w-5" aria-hidden="true" />
      </RouterLink>
      <RouterLink
        v-if="auth.user"
        :to="{ name: 'account' }"
        class="hidden items-center gap-1.5 rounded-full px-2 py-1 text-sm text-zinc-600 hover:bg-zinc-500/10 sm:flex dark:text-zinc-400"
        :title="`Logged in as ${auth.user.username}`"
      >
        <CircleUser class="h-5 w-5" aria-hidden="true" />
        <span class="max-w-32 truncate">{{ auth.user.username }}</span>
      </RouterLink>
    </div>
  </header>
</template>
