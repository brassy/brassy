<script setup lang="ts">
import { applyTheme, theme } from '@/lib/theme';
</script>

<template>
  <section>
    <h2 class="section-title">Appearance</h2>
    <div class="flex gap-2">
      <button
        class="btn-outline"
        :class="{ 'ring-2 ring-accent': theme === 'dark' }"
        @click="applyTheme('dark')"
      >
        Dark
      </button>
      <button
        class="btn-outline"
        :class="{ 'ring-2 ring-accent': theme === 'light' }"
        @click="applyTheme('light')"
      >
        Light
      </button>
    </div>
  </section>
</template>
