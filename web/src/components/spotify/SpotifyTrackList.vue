<script setup lang="ts">
import { AudioLines, Clock, GripVertical } from '@lucide/vue';
import { computed, nextTick, ref, watch } from 'vue';
import type { SpotifyTrack } from '@/api/types';
import TrackRow from '@/components/common/TrackRow.vue';
import SpotifyAlbumLink from '@/components/spotify/SpotifyAlbumLink.vue';
import SpotifyArtists from '@/components/spotify/SpotifyArtists.vue';
import SpotifyRowMenu from '@/components/spotify/SpotifyRowMenu.vue';
import { useSpotifyLibrary } from '@/composables/useSpotifyLibrary';
import { formatDuration } from '@/lib/format';

type Track = SpotifyTrack & { artists: string[] };

// The track list of SpotifyDetail, or with nothing listed the playing track alone. A click on a
// row emits play with the URI to start, which the parent plays when rows can play; the rows of an
// editable playlist are removed and moved here, from their menus or by dragging.
const props = defineProps<{
  /** The URI of the list's context, which edits go to. */
  uri: string;
  name: string;
  tracks: Track[];
  current: Track | null;
  /** The index of the row that plays, or -1. */
  marked: number;
  listed: boolean;
  isPlaying: boolean;
  isShow: boolean;
  /** Whether each row names its album: not on an album page, where every row is the same one. */
  showAlbum: boolean;
  rowsPlayable: boolean;
  editable: boolean;
}>();
const emit = defineEmits<{ play: [uri: string] }>();
const library = useSpotifyLibrary();
const list = ref<HTMLElement | null>(null);

/** The row grid of a list wide enough for the Album column; the heading row shares it. */
const albumGrid = '@xl:grid @xl:grid-cols-[2rem_minmax(0,3fr)_minmax(0,2fr)_3.5rem_2rem]';
/** Whether a row has an album to show: an episode's "album" is its show. */
const hasAlbum = (t: { uri: string; album?: string }) =>
  props.showAlbum && !!t.album && !t.uri.startsWith('spotify:episode:');

/**
 * A click on the row outside its links, buttons, menu and drag handle plays it; those act for
 * themselves.
 */
function playRow(e: MouseEvent, uri: string) {
  if ((e.target as Element).closest('a, button, [data-row-menu], [data-row-handle]')) return;
  emit('play', uri);
}

/**
 * Whether an edit of the rows waits for Spotify; the controls are disabled until it answers, as
 * the next edit starts from its answer.
 */
const editing = ref(false);
async function edit(fn: () => Promise<unknown>) {
  if (!props.editable || editing.value) return;
  editing.value = true;
  try {
    await fn();
  } finally {
    editing.value = false;
  }
}
/** Focuses the menu button of row i, or of the last row past the end, once the rows are drawn. */
async function focusRow(i: number) {
  await nextTick();
  const rows = list.value?.children;
  if (!rows?.length) return;
  rows[Math.min(i, rows.length - 1)]
    ?.querySelector<HTMLElement>('[data-testid="spotify-row-menu"]')
    ?.focus();
}
/**
 * Removes row i, every copy of trackUri, from its menu. Once Spotify answers the focus goes to the
 * row that takes its place, or the previous one when the last goes: the removed row's menu button,
 * which had it, is gone.
 */
function removeRow(i: number, trackUri: string) {
  const next = props.tracks.slice(0, i).filter((t) => (t.linkedFrom || t.uri) !== trackUri).length;
  void edit(async () => {
    const removed = await library.removeFromPlaylist(props.uri, trackUri, props.name);
    await focusRow(removed ? next : i);
  });
}
/**
 * Moves row from to to. refocus, for a move from the menu, puts the focus back on the menu button
 * of the moved row once Spotify answers: the rows are drawn again, which loses it.
 */
function moveRow(from: number, to: number, refocus = false) {
  if (from === to || to < 0 || to >= props.tracks.length) return;
  void edit(async () => {
    const moved = await library.movePlaylistItem(props.uri, from, to);
    if (refocus) await focusRow(moved ? to : from);
  });
}

/** The page's colour: the first opaque background from the row's ancestors up. */
function pageColor() {
  for (let el: HTMLElement | null = list.value ?? null; el; el = el.parentElement) {
    const c = getComputedStyle(el).backgroundColor;
    if (c && c !== 'transparent' && !/rgba\(.*,\s*0\)$/.test(c)) return c;
  }
  // The theme's page colours (zinc-50, zinc-950), when no ancestor paints one.
  return document.documentElement.classList.contains('dark') ? '#09090b' : '#fafafa';
}
// Dragging a row by its handle, with the drop line of the library's playlists.
const dragFrom = ref<number | null>(null);
const dragOver = ref<number | null>(null);
/**
 * The row the dragged one will land before, shown as a line on that row's top edge; the length
 * for a drop past the last row, shown on its bottom edge. Null when the drop changes nothing.
 */
const dropBefore = computed(() => {
  if (dragFrom.value === null || dragOver.value === null) return null;
  if (dragOver.value === dragFrom.value) return null;
  return dragOver.value > dragFrom.value ? dragOver.value + 1 : dragOver.value;
});
function startDrag(e: DragEvent, i: number) {
  dragFrom.value = i;
  if (!e.dataTransfer) return;
  e.dataTransfer.effectAllowed = 'move';
  // Drag the whole row, not the 16px grip.
  const row = (e.currentTarget as HTMLElement | null)?.closest('li');
  if (row) {
    // The row has no background of its own, so its picture would be see-through: drag a copy on
    // the page's colour, taken out of the document once the browser has made the picture.
    const ghost = row.cloneNode(true) as HTMLElement;
    Object.assign(ghost.style, {
      position: 'fixed',
      top: '-1000px',
      width: `${row.offsetWidth}px`,
      backgroundColor: pageColor(),
      borderColor: 'transparent',
    });
    document.body.appendChild(ghost);
    e.dataTransfer.setDragImage(ghost, 16, 16);
    setTimeout(() => ghost.remove());
  }
  // Some browsers start no drag without data.
  e.dataTransfer.setData('text/plain', props.tracks[i]?.name ?? '');
}
function dragOverRow(e: DragEvent, i: number) {
  if (dragFrom.value === null) return;
  e.preventDefault();
  dragOver.value = i;
}
function drop(to: number) {
  const from = dragFrom.value;
  dragFrom.value = dragOver.value = null;
  if (from !== null) moveRow(from, to);
}

watch(
  () => [props.current?.uri, props.tracks.length, props.isPlaying] as const,
  async ([uri, , playing], prev) => {
    if (!playing || !uri || (prev && prev[2] && prev[0] === uri && prev[1] > 0)) return;
    await nextTick();
    list.value?.querySelector('[aria-current="true"]')?.scrollIntoView({ block: 'nearest' });
  },
  { immediate: true },
);
</script>

<template>
  <div
    v-if="listed && showAlbum"
    class="hidden gap-3 px-2 pb-1 text-xs text-zinc-500"
    :class="albumGrid"
    data-testid="spotify-detail-heading"
  >
    <span class="text-right">#</span>
    <span>Title</span>
    <span>Album</span>
    <span class="flex justify-end">
      <Clock class="h-3.5 w-3.5" aria-hidden="true" /><span class="sr-only">Duration</span>
    </span>
    <span aria-hidden="true" />
  </div>
  <ol ref="list" data-testid="spotify-detail-tracks">
    <template v-if="listed">
      <TrackRow
        v-for="(t, i) in tracks"
        :key="`${i}-${t.uri}`"
        :title="t.name"
        :number="i + 1"
        :current="i === marked"
        :hover="rowsPlayable"
        :duration-text="formatDuration(t.durationMs)"
        :explicit="t.explicit"
        :title-label="rowsPlayable ? `Play ${t.name}` : undefined"
        title-testid="spotify-detail-row-play"
        :class="[{ 'cursor-pointer': rowsPlayable }, showAlbum && albumGrid]"
        data-testid="spotify-detail-row"
        @play="emit('play', t.linkedFrom || t.uri)"
        @click="playRow($event, t.linkedFrom || t.uri)"
        @dragover="dragOverRow($event, i)"
        @drop.prevent="drop(i)"
      >
        <template v-if="editable" #lead>
          <!-- Keyboard users move a row from its menu instead. -->
          <span
            :draggable="!editing"
            class="absolute inset-0 flex items-center justify-end opacity-0 group-hover:opacity-100"
            :class="editing ? 'cursor-wait' : 'cursor-grab'"
            aria-hidden="true"
            data-row-handle
            data-testid="spotify-detail-row-handle"
            @dragstart="startDrag($event, i)"
            @dragend="dragFrom = dragOver = null"
          >
            <GripVertical class="h-4 w-4" />
          </span>
          <span class="group-hover:invisible">
            <AudioLines
              v-if="i === marked"
              class="ml-auto h-4 w-4 text-accent"
              aria-hidden="true"
            />
            <template v-else>{{ i + 1 }}</template>
          </span>
        </template>
        <!-- An episode's artist is its show, which the page is: no line repeats it. -->
        <template v-if="!isShow" #subtitle>
          <SpotifyArtists :names="t.artists" :uris="t.artistUris" /><span
            v-if="hasAlbum(t)"
            class="@xl:hidden"
            data-testid="spotify-detail-row-album-inline"
          >
            <template v-if="t.artists.length"> · </template><SpotifyAlbumLink :track="t"
          /></span>
        </template>
        <!-- The drop line sits on the gap where the row would land, over no row's edge. -->
        <span
          v-if="dropBefore === i || (dropBefore === tracks.length && i === tracks.length - 1)"
          class="pointer-events-none absolute inset-x-0 h-0.5 rounded-full bg-accent"
          :class="dropBefore === i ? '-top-px' : '-bottom-px'"
          data-testid="spotify-detail-drop-line"
        />
        <div
          v-if="showAlbum"
          class="hidden min-w-0 text-sm @xl:block"
          :class="{ 'text-zinc-500': i !== marked }"
          data-testid="spotify-detail-row-album"
        >
          <SpotifyAlbumLink v-if="hasAlbum(t)" :track="t" />
        </div>
        <template #actions>
          <div class="w-8 shrink-0">
            <SpotifyRowMenu
              :uri="t.linkedFrom || t.uri"
              :label="t.name"
              :edit="
                editable
                  ? { first: i === 0, last: i === tracks.length - 1, busy: editing }
                  : undefined
              "
              @remove="removeRow(i, t.linkedFrom || t.uri)"
              @move-up="moveRow(i, i - 1, true)"
              @move-down="moveRow(i, i + 1, true)"
            />
          </div>
        </template>
      </TrackRow>
    </template>
    <TrackRow
      v-else-if="current && isPlaying"
      :title="current.name"
      current
      :hover="false"
      :duration-text="formatDuration(current.durationMs)"
      :explicit="current.explicit"
      :class="{ [albumGrid]: showAlbum }"
      data-testid="spotify-detail-row"
    >
      <template #subtitle>
        <SpotifyArtists :names="current.artists" :uris="current.artistUris" /><span
          v-if="hasAlbum(current)"
          class="@xl:hidden"
          data-testid="spotify-detail-row-album-inline"
        >
          <template v-if="current.artists.length"> · </template><SpotifyAlbumLink :track="current"
        /></span>
      </template>
      <div
        v-if="showAlbum"
        class="hidden min-w-0 text-sm @xl:block"
        data-testid="spotify-detail-row-album"
      >
        <SpotifyAlbumLink v-if="hasAlbum(current)" :track="current" />
      </div>
      <template #actions>
        <div class="w-8 shrink-0">
          <SpotifyRowMenu :uri="current.uri" :label="current.name" />
        </div>
      </template>
    </TrackRow>
  </ol>
</template>
