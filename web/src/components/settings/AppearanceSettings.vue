<script setup lang="ts">
import { ref } from 'vue';
import { applyTheme, currentTheme, type Theme } from '@/lib/theme';

// The dark or light theme, kept in this browser.
const theme = ref<Theme>(currentTheme());
function setTheme(t: Theme) {
  theme.value = t;
  applyTheme(t);
}
</script>

<template>
  <section>
    <h2 class="mb-3 text-lg font-semibold">Appearance</h2>
    <div class="flex gap-2">
      <button
        class="btn-outline"
        :class="{ 'ring-2 ring-accent': theme === 'dark' }"
        @click="setTheme('dark')"
      >
        Dark
      </button>
      <button
        class="btn-outline"
        :class="{ 'ring-2 ring-accent': theme === 'light' }"
        @click="setTheme('light')"
      >
        Light
      </button>
    </div>
  </section>
</template>
