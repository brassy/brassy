<script setup lang="ts">
import EmptyState from '@/components/common/EmptyState.vue';
</script>

<template>
  <EmptyState title="Page not found">
    <RouterLink to="/" class="text-sm underline">Go home</RouterLink>
  </EmptyState>
</template>
