<script setup lang="ts">
import { MonitorSpeaker, Settings } from '@lucide/vue';
import { useAuthStore } from '@/stores/auth';
import { useScanStore } from '@/stores/scan';
import { inThisApp, navItems } from './navItems';

const scan = useScanStore();
const auth = useAuthStore();
const items = inThisApp(navItems);
</script>

<template>
  <nav aria-label="Main" class="flex h-full flex-col gap-1 p-3">
    <RouterLink
      v-for="item in items"
      :key="item.name"
      :to="{ name: item.name }"
      class="nav-link"
      active-class="nav-active"
    >
      <component :is="item.icon" class="h-5 w-5" aria-hidden="true" />
      {{ item.label }}
    </RouterLink>
    <div class="mt-auto flex flex-col gap-1">
      <p v-if="scan.progress.running" class="px-3 py-2 text-xs text-zinc-500" role="status">
        Scanning… {{ scan.progress.scanned }} files
      </p>
      <RouterLink :to="{ name: 'devices' }" class="nav-link" active-class="nav-active">
        <MonitorSpeaker class="h-5 w-5" aria-hidden="true" /> Devices
      </RouterLink>
      <RouterLink :to="{ name: 'settings' }" class="nav-link" active-class="nav-active">
        <Settings class="h-5 w-5" aria-hidden="true" /> Settings
      </RouterLink>
      <RouterLink
        v-for="item in auth.accountItems"
        :key="item.name"
        :to="{ name: item.name }"
        class="nav-link"
        active-class="nav-active"
      >
        <component :is="item.icon" class="h-5 w-5" aria-hidden="true" />
        {{ item.label }}
      </RouterLink>
    </div>
  </nav>
</template>

<style scoped>
@reference '../../styles/main.css';
.nav-link {
  @apply flex items-center gap-3 rounded-lg px-3 py-2 text-sm font-medium text-zinc-600 hover:bg-zinc-500/10 hover:text-zinc-900 dark:text-zinc-400 dark:hover:text-zinc-100;
}
.nav-active {
  @apply bg-zinc-500/15 text-zinc-900 dark:text-zinc-50;
}
</style>
