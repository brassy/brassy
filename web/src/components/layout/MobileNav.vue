<script setup lang="ts">
import { mobileNavItems } from './navItems';
</script>

<template>
  <nav
    aria-label="Main"
    class="grid grid-cols-5 border-t border-zinc-200 bg-white md:hidden dark:border-zinc-800 dark:bg-zinc-950"
  >
    <RouterLink
      v-for="item in mobileNavItems"
      :key="item.name"
      :to="{ name: item.name }"
      class="flex flex-col items-center gap-0.5 py-2 text-[11px] text-zinc-500"
      active-class="text-zinc-900 dark:text-zinc-50"
    >
      <component :is="item.icon" class="h-5 w-5" aria-hidden="true" />
      {{ item.label }}
    </RouterLink>
  </nav>
</template>
