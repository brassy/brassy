<script setup lang="ts">
import type { AlbumSummary } from '@/api/types';
import AlbumCard from './AlbumCard.vue';

defineProps<{ title: string; albums: AlbumSummary[] }>();
</script>

<template>
  <section v-if="albums.length" class="min-w-0">
    <h2 class="section-title">{{ title }}</h2>
    <div class="-mx-2 -mt-2 flex snap-x gap-4 overflow-x-auto px-2 pt-2 pb-2">
      <div v-for="a in albums" :key="a.id" class="w-36 shrink-0 snap-start sm:w-44">
        <AlbumCard :album="a" />
      </div>
    </div>
  </section>
</template>
