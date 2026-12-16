<script setup lang="ts">
import { useInfiniteQuery } from '@tanstack/vue-query';
import { computed, ref } from 'vue';
import { api } from '@/api/client';
import CoverArt from '@/components/common/CoverArt.vue';
import LoadingSpinner from '@/components/common/LoadingSpinner.vue';

const role = ref<'albumartist' | 'artist' | 'composer'>('albumartist');
const q = useInfiniteQuery({
  queryKey: computed(() => ['artists', role.value]),
  queryFn: ({ pageParam }) =>
    api.artists({ role: role.value, limit: 200, cursor: pageParam || undefined }),
  initialPageParam: '',
  getNextPageParam: (last) => last.next ?? undefined,
});
const artists = computed(() => q.data.value?.pages.flatMap((p) => p.items) ?? []);
const total = computed(() => q.data.value?.pages[0]?.total ?? 0);

/** Groups by the first letter of the sort name for the A–Z index. */
const groups = computed(() => {
  const out = new Map<string, typeof artists.value>();
  for (const a of artists.value) {
    const c = a.sortName.charAt(0).toUpperCase();
    const key = /[A-Z]/.test(c) ? c : '#';
    if (!out.has(key)) out.set(key, []);
    out.get(key)!.push(a);
  }
  return [...out.entries()];
});

function jump(letter: string) {
  document.getElementById(`letter-${letter}`)?.scrollIntoView({ behavior: 'smooth' });
}
</script>

<template>
  <div class="p-4 md:p-8">
    <header class="mb-6 flex flex-wrap items-end gap-3">
      <div class="mr-auto">
        <h1 class="text-2xl font-semibold tracking-tight">Artists</h1>
        <p class="text-sm text-zinc-500">{{ total }} artists</p>
      </div>
      <div
        class="flex rounded-full border border-zinc-300 p-0.5 text-sm dark:border-zinc-700"
        role="tablist"
      >
        <button
          v-for="r in [
            ['albumartist', 'Album artists'],
            ['artist', 'Track artists'],
            ['composer', 'Composers'],
          ] as const"
          :key="r[0]"
          role="tab"
          :aria-selected="role === r[0]"
          class="rounded-full px-3 py-1"
          :class="role === r[0] ? 'bg-zinc-900 text-white dark:bg-zinc-100 dark:text-zinc-900' : ''"
          @click="role = r[0]"
        >
          {{ r[1] }}
        </button>
      </div>
    </header>
    <nav class="mb-4 flex flex-wrap gap-1 text-xs" aria-label="Jump to letter">
      <button
        v-for="[letter] in groups"
        :key="letter"
        class="rounded px-1.5 py-0.5 hover:bg-zinc-500/15"
        @click="jump(letter)"
      >
        {{ letter }}
      </button>
    </nav>
    <LoadingSpinner v-if="q.isPending.value" />
    <section v-for="[letter, list] in groups" :id="`letter-${letter}`" :key="letter" class="mb-6">
      <h2 class="mb-2 text-sm font-semibold text-zinc-500">{{ letter }}</h2>
      <ul class="grid grid-cols-1 gap-1 sm:grid-cols-2 lg:grid-cols-3 xl:grid-cols-4">
        <li v-for="a in list" :key="a.id">
          <RouterLink
            :to="{ name: 'artist', params: { id: a.id } }"
            class="flex items-center gap-3 rounded-lg p-2 hover:bg-zinc-500/10"
          >
            <CoverArt
              :artwork-id="a.artwork?.id"
              :artwork-version="a.artwork?.version"
              :size="64"
              class="w-10 shrink-0"
              rounded="rounded-full"
              alt=""
            />
            <span class="min-w-0">
              <span class="block truncate text-sm font-medium">{{ a.name }}</span>
              <span class="block text-xs text-zinc-500"
                >{{ a.albumCount }} albums · {{ a.trackCount }} tracks</span
              >
            </span>
          </RouterLink>
        </li>
      </ul>
    </section>
    <div v-if="q.hasNextPage.value" class="flex justify-center">
      <button
        class="rounded-full border border-zinc-300 px-4 py-2 text-sm dark:border-zinc-700"
        @click="q.fetchNextPage()"
      >
        Load more
      </button>
    </div>
  </div>
</template>
