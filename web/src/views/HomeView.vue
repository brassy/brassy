<script setup lang="ts">
import { onMounted, ref } from 'vue';

const health = ref('checking…');

onMounted(async () => {
  try {
    const res = await fetch('/healthz');
    health.value = res.ok ? 'server is up' : `server returned ${res.status}`;
  } catch {
    health.value = 'server unreachable';
  }
});
</script>

<template>
  <main class="mx-auto max-w-2xl p-8">
    <h1 class="text-3xl font-semibold tracking-tight">musicd</h1>
    <p class="mt-2 text-zinc-400" data-testid="health">{{ health }}</p>
  </main>
</template>
