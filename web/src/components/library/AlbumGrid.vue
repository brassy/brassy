<script setup lang="ts">
import type { AlbumSummary } from '@/api/types';
import AlbumCard from './AlbumCard.vue';

defineProps<{ albums: AlbumSummary[] }>();
</script>

<template>
  <div class="grid grid-cols-[repeat(auto-fill,minmax(150px,1fr))] gap-x-4 gap-y-6">
    <AlbumCard v-for="a in albums" :key="a.id" :album="a" />
  </div>
</template>
