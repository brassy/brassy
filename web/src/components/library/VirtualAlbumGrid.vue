<script setup lang="ts">
import { useInfiniteQuery } from '@tanstack/vue-query';
import { useVirtualizer } from '@tanstack/vue-virtual';
import { computed, onBeforeUnmount, onMounted, ref, watch } from 'vue';
import { api } from '@/api/client';
import type { AlbumSummary } from '@/api/types';
import AlbumCard from './AlbumCard.vue';

const props = defineProps<{ params: Record<string, string | number | undefined> }>();
const PAGE = 120;

const query = useInfiniteQuery({
  queryKey: computed(() => ['albums', props.params]),
  queryFn: ({ pageParam }) =>
    api.albums({ ...props.params, limit: PAGE, cursor: pageParam || undefined }),
  initialPageParam: '',
  getNextPageParam: (last) => last.next ?? undefined,
});

const albums = computed<AlbumSummary[]>(
  () => query.data.value?.pages.flatMap((p) => p.items) ?? [],
);
const total = computed(() => query.data.value?.pages[0]?.total ?? 0);

// Layout: as many columns of at least 150px as fit.
const container = ref<HTMLElement>();
const width = ref(800);
const cols = computed(() => Math.max(2, Math.floor((width.value + 16) / (150 + 16))));
const colWidth = computed(() => (width.value - (cols.value - 1) * 16) / cols.value);
const rowHeight = computed(() => colWidth.value + 92);
const rows = computed(() => Math.ceil(total.value / cols.value));

let observer: ResizeObserver | undefined;
onMounted(() => {
  observer = new ResizeObserver(([e]) => (width.value = e!.contentRect.width));
  if (container.value) observer.observe(container.value);
});
onBeforeUnmount(() => observer?.disconnect());

const scrollEl = () => document.getElementById('main-scroll');
const virtualizer = useVirtualizer(
  computed(() => ({
    count: rows.value,
    getScrollElement: scrollEl,
    estimateSize: () => rowHeight.value,
    overscan: 3,
    scrollMargin: container.value?.offsetTop ?? 0,
  })),
);
watch(rowHeight, () => virtualizer.value.measure());

const items = computed(() => virtualizer.value.getVirtualItems());
watch(items, (vis) => {
  const lastRow = vis[vis.length - 1]?.index ?? 0;
  const needed = (lastRow + 1) * cols.value;
  if (needed > albums.value.length && query.hasNextPage.value && !query.isFetchingNextPage.value) {
    void query.fetchNextPage();
  }
});

function rowAlbums(row: number) {
  return albums.value.slice(row * cols.value, row * cols.value + cols.value);
}

defineExpose({ total });
</script>

<template>
  <div
    ref="container"
    class="relative w-full"
    :style="{ height: `${virtualizer.getTotalSize()}px` }"
  >
    <div
      v-for="row in items"
      :key="row.index"
      class="absolute left-0 grid w-full items-start gap-x-4"
      :style="{
        transform: `translateY(${row.start - virtualizer.options.scrollMargin}px)`,
        gridTemplateColumns: `repeat(${cols}, minmax(0, 1fr))`,
        height: `${rowHeight}px`,
      }"
    >
      <AlbumCard v-for="a in rowAlbums(row.index)" :key="a.id" :album="a" />
      <template v-if="rowAlbums(row.index).length === 0">
        <div
          v-for="c in cols"
          :key="c"
          class="aspect-square animate-pulse rounded-md bg-zinc-500/10"
        />
      </template>
    </div>
  </div>
</template>
