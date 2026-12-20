<script setup lang="ts">
import { useQuery } from '@tanstack/vue-query';
import { api } from '@/api/client';
import LoadingSpinner from '@/components/common/LoadingSpinner.vue';
import PageHeader from '@/components/common/PageHeader.vue';

const q = useQuery({ queryKey: ['genres'], queryFn: api.genres });
</script>

<template>
  <div class="p-4 md:p-8">
    <PageHeader title="Genres" class="mb-6" />
    <LoadingSpinner v-if="q.isPending.value" />
    <ul class="grid grid-cols-[repeat(auto-fill,minmax(180px,1fr))] gap-3">
      <li v-for="g in q.data.value?.items ?? []" :key="g.id">
        <RouterLink
          :to="{ name: 'genre', params: { id: g.id } }"
          class="block rounded-xl bg-zinc-500/10 p-4 hover:bg-zinc-500/20"
        >
          <span class="block truncate font-medium">{{ g.name }}</span>
          <span class="text-xs text-zinc-500"
            >{{ g.albumCount }} albums · {{ g.trackCount }} tracks</span
          >
        </RouterLink>
      </li>
    </ul>
  </div>
</template>
