<script setup lang="ts">
import type { ArtistSummary } from '@/api/types';
import CoverArt from '@/components/common/CoverArt.vue';

defineProps<{ artists: ArtistSummary[] }>();
</script>

<template>
  <ul class="flex flex-wrap gap-2">
    <li v-for="a in artists" :key="a.id">
      <RouterLink
        :to="{ name: 'artist', params: { id: a.id } }"
        class="flex items-center gap-2 rounded-full bg-zinc-500/10 py-1 pr-4 pl-1 hover:bg-zinc-500/20"
      >
        <CoverArt
          :artwork-id="a.artwork?.id"
          :artwork-version="a.artwork?.version"
          :size="64"
          class="w-8"
          rounded="rounded-full"
          alt=""
        />
        <span class="text-sm">{{ a.name }}</span>
      </RouterLink>
    </li>
  </ul>
</template>
