<script setup lang="ts">
import {
  ArrowDownAZ,
  ArrowUpDown,
  AudioLines,
  Calendar,
  CalendarRange,
  Clock,
  Shuffle,
  Tags,
  User,
} from '@lucide/vue';
import { useQuery } from '@tanstack/vue-query';
import { computed, ref, watch } from 'vue';
import { useRoute, useRouter } from 'vue-router';
import { api } from '@/api/client';
import SelectMenu, { type SelectOption } from '@/components/common/SelectMenu.vue';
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

const all: SelectOption = { value: '', label: 'All' };
const sortOptions: SelectOption[] = [
  { value: 'title', label: 'Title', icon: ArrowDownAZ },
  { value: 'artist', label: 'Artist', icon: User },
  { value: 'year', label: 'Year', icon: Calendar },
  { value: 'added', label: 'Recently added', icon: Clock },
  { value: 'random', label: 'Random', icon: Shuffle },
];
const genreOptions = computed<SelectOption[]>(() => [
  all,
  ...(genres.data.value?.items ?? []).map((g) => ({ value: String(g.id), label: g.name })),
]);
const decadeOptions: SelectOption[] = [
  all,
  ...Array.from({ length: 8 }, (_, i) => 2020 - i * 10).map((d) => ({
    value: String(d),
    label: `${d}s`,
  })),
];
const formatOptions: SelectOption[] = [
  all,
  { value: 'lossless', label: 'Lossless' },
  { value: 'hires', label: 'Hi-res' },
];
const grid = ref<{ total: number }>();
</script>

<template>
  <div class="p-4 md:p-8">
    <header class="mb-6 flex flex-wrap items-end gap-3">
      <div class="mr-auto">
        <h1 class="text-2xl font-semibold tracking-tight">Albums</h1>
        <p class="text-sm text-zinc-500">{{ grid?.total ?? 0 }} albums</p>
      </div>
      <div class="flex flex-wrap gap-2">
        <SelectMenu v-model="sort" label="Sort" :icon="ArrowUpDown" :options="sortOptions" />
        <SelectMenu
          v-model="genreId"
          label="Genre"
          :icon="Tags"
          :options="genreOptions"
          clearable
        />
        <SelectMenu
          v-model="decade"
          label="Decade"
          :icon="CalendarRange"
          :options="decadeOptions"
          clearable
        />
        <SelectMenu
          v-model="format"
          label="Quality"
          :icon="AudioLines"
          :options="formatOptions"
          clearable
        />
      </div>
    </header>
    <VirtualAlbumGrid ref="grid" :params="params" />
  </div>
</template>
