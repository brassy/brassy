<script setup lang="ts">
import { useQuery } from '@tanstack/vue-query';
import { computed, ref, watch } from 'vue';
import { useRoute, useRouter } from 'vue-router';
import { api } from '@/api/client';
import VirtualAlbumGrid from '@/components/library/VirtualAlbumGrid.vue';

const route = useRoute();
const router = useRouter();
const str = (v: unknown, d = '') => (typeof v === 'string' ? v : d);

const sort = ref(str(route.query.sort, 'title'));
const genreId = ref(str(route.query.genreId));
const decade = ref(str(route.query.decade));
const format = ref(str(route.query.format));
const seed = Math.floor(Math.random() * 1e9);

watch([sort, genreId, decade, format], () => {
  void router.replace({
    query: {
      sort: sort.value !== 'title' ? sort.value : undefined,
      genreId: genreId.value || undefined,
      decade: decade.value || undefined,
      format: format.value || undefined,
    },
  });
});

const params = computed(() => ({
  sort: sort.value,
  order: sort.value === 'added' || sort.value === 'year' ? 'desc' : 'asc',
  genreId: genreId.value || undefined,
  decade: decade.value || undefined,
  format: format.value || undefined,
  seed: sort.value === 'random' ? seed : undefined,
}));
const genres = useQuery({ queryKey: ['genres'], queryFn: api.genres });
const decades = Array.from({ length: 8 }, (_, i) => 2020 - i * 10);
const grid = ref<{ total: number }>();
</script>

<template>
  <div class="p-4 md:p-8">
    <header class="mb-6 flex flex-wrap items-end gap-3">
      <div class="mr-auto">
        <h1 class="text-2xl font-semibold tracking-tight">Albums</h1>
        <p class="text-sm text-zinc-500">{{ grid?.total ?? 0 }} albums</p>
      </div>
      <label class="filter">
        <span>Sort</span>
        <select v-model="sort">
          <option value="title">Title</option>
          <option value="artist">Artist</option>
          <option value="year">Year</option>
          <option value="added">Recently added</option>
          <option value="random">Random</option>
        </select>
      </label>
      <label class="filter">
        <span>Genre</span>
        <select v-model="genreId">
          <option value="">All</option>
          <option v-for="g in genres.data.value?.items ?? []" :key="g.id" :value="String(g.id)">
            {{ g.name }}
          </option>
        </select>
      </label>
      <label class="filter">
        <span>Decade</span>
        <select v-model="decade">
          <option value="">All</option>
          <option v-for="d in decades" :key="d" :value="String(d)">{{ d }}s</option>
        </select>
      </label>
      <label class="filter">
        <span>Quality</span>
        <select v-model="format">
          <option value="">All</option>
          <option value="lossless">Lossless</option>
          <option value="hires">Hi-res</option>
        </select>
      </label>
    </header>
    <VirtualAlbumGrid ref="grid" :params="params" />
  </div>
</template>

<style scoped>
@reference '../styles/main.css';
.filter {
  @apply flex flex-col gap-1 text-xs text-zinc-500;
}
.filter select {
  @apply rounded-md border border-zinc-300 bg-transparent px-2 py-1.5 text-sm text-zinc-900 dark:border-zinc-700 dark:bg-zinc-900 dark:text-zinc-100;
}
</style>
