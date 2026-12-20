<script setup lang="ts">
import { Ellipsis } from '@lucide/vue';
import { computed, onBeforeUnmount, ref, watch } from 'vue';
import { useRoute } from 'vue-router';
import { useAuthStore } from '@/stores/auth';
import { inThisApp, mobileMoreItems, mobileMoreRoutes, mobileNavItems } from './navItems';

const route = useRoute();
const auth = useAuthStore();
const open = ref(false);
const navItems = inThisApp(mobileNavItems);
const moreItems = inThisApp(mobileMoreItems);
const root = ref<HTMLElement>();
const inMore = computed(() => mobileMoreRoutes.includes(String(route.name)));

// Close on navigation, on a tap outside and on Escape.
watch(
  () => route.fullPath,
  () => (open.value = false),
);
function onPointer(e: PointerEvent) {
  if (root.value && !root.value.contains(e.target as Node)) open.value = false;
}
function onKey(e: KeyboardEvent) {
  if (e.key === 'Escape') open.value = false;
}
watch(open, (v) => {
  if (v) {
    document.addEventListener('pointerdown', onPointer);
    document.addEventListener('keydown', onKey);
  } else {
    document.removeEventListener('pointerdown', onPointer);
    document.removeEventListener('keydown', onKey);
  }
});
onBeforeUnmount(() => (open.value = false));
</script>

<template>
  <nav
    ref="root"
    aria-label="Main"
    class="relative grid grid-cols-5 border-t border-zinc-200 bg-white md:hidden dark:border-zinc-800 dark:bg-zinc-950"
  >
    <div
      v-if="open"
      id="mobile-more"
      class="absolute inset-x-2 bottom-full mb-2 grid grid-cols-4 gap-1 rounded-2xl border border-zinc-200 bg-white p-2 shadow-2xl dark:border-zinc-700 dark:bg-zinc-900"
    >
      <RouterLink
        v-for="item in [...moreItems, ...auth.accountItems]"
        :key="item.name"
        :to="{ name: item.name }"
        class="flex flex-col items-center gap-1 rounded-xl px-1 py-3 text-[11px] text-zinc-500 hover:bg-zinc-500/10"
        active-class="text-zinc-900 dark:text-zinc-50"
      >
        <component :is="item.icon" class="h-5 w-5" aria-hidden="true" />
        {{ item.label }}
      </RouterLink>
    </div>
    <RouterLink
      v-for="item in navItems"
      :key="item.name"
      :to="{ name: item.name }"
      class="flex flex-col items-center gap-0.5 py-2 text-[11px] text-zinc-500"
      active-class="text-zinc-900 dark:text-zinc-50"
    >
      <component :is="item.icon" class="h-5 w-5" aria-hidden="true" />
      {{ item.label }}
    </RouterLink>
    <button
      type="button"
      class="flex flex-col items-center gap-0.5 py-2 text-[11px]"
      :class="inMore || open ? 'text-zinc-900 dark:text-zinc-50' : 'text-zinc-500'"
      aria-controls="mobile-more"
      :aria-expanded="open"
      @click="open = !open"
    >
      <Ellipsis class="h-5 w-5" aria-hidden="true" />
      More
    </button>
  </nav>
</template>
