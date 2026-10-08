<script setup lang="ts">
import { useQuery } from '@tanstack/vue-query';
import { computed } from 'vue';
import { api } from '@/api/client';
import VirtualAlbumGrid from '@/components/library/VirtualAlbumGrid.vue';

const props = defineProps<{ id: string }>();
const genre = useQuery({
  queryKey: computed(() => ['genre', props.id]),
  queryFn: () => api.genre(Number(props.id)),
});
const params = computed(() => ({ genreId: props.id, sort: 'artist' }));
</script>

<template>
  <div class="p-4 md:p-8">
    <header class="mb-6">
      <p class="text-xs font-semibold tracking-wider text-zinc-500 uppercase">Genre</p>
      <h1 class="text-3xl font-bold tracking-tight">{{ genre.data.value?.name }}</h1>
      <p class="text-sm text-zinc-500">{{ genre.data.value?.albumCount }} albums</p>
    </header>
    <VirtualAlbumGrid :params="params" />
  </div>
</template>
