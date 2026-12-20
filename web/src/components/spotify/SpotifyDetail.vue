<script setup lang="ts">
import {
  AudioLines,
  Clock,
  Disc3,
  ExternalLink,
  GripVertical,
  Heart,
  Library,
  ListMusic,
  Play,
  Podcast,
  User,
} from '@lucide/vue';
import { useInfiniteQuery, useQuery } from '@tanstack/vue-query';
import { computed, nextTick, ref, watch } from 'vue';
import { api } from '@/api/client';
import type {
  SpotifyAlbumSummary,
  SpotifyBrowseTarget,
  SpotifyReleaseGroup,
  SpotifyTrack,
} from '@/api/types';
import LoadingSpinner from '@/components/common/LoadingSpinner.vue';
import SpotifyAlbumCard from '@/components/spotify/SpotifyAlbumCard.vue';
import SpotifyAllowAccess from '@/components/spotify/SpotifyAllowAccess.vue';
import { spotifyDeviceName, spotifyDeviceTitle } from '@/lib/deviceIcon';
import { formatDuration, formatLongDuration, headingSize } from '@/lib/format';
import { findPlaying } from '@/lib/spotifyTrack';
import {
  contextUri,
  type SpotifyPlayingContext,
  spotifyUrl,
  useSpotifyStore,
} from '@/stores/spotify';
import { useSpotifyPlayback } from '@/composables/useSpotifyPlayback';
import { libraryUri, useLibraryState, useSpotifyLibrary } from '@/composables/useSpotifyLibrary';
import { useSpotifyBrowse } from '@/composables/useSpotifyBrowse';
import { useLibraryMatch } from '@/composables/useLibraryMatch';
import { usePlayback } from '@/composables/usePlayback';
import { useToastsStore } from '@/stores/toasts';
import SpotifyAlbumLink from '@/components/spotify/SpotifyAlbumLink.vue';
import SpotifyArtists from '@/components/spotify/SpotifyArtists.vue';
import SpotifyPlaylistMenu from '@/components/spotify/SpotifyPlaylistMenu.vue';
import SpotifyRowMenu from '@/components/spotify/SpotifyRowMenu.vue';

// The album, playlist, Liked Songs, show or artist the track plays from, or the one opened from a search
// result or a card (target), with its tracks; an artist also has its albums. The playback controls
// live in the player bar. The Back button is in the row above, on the Spotify page.
const props = defineProps<{ target?: SpotifyBrowseTarget }>();
const spotify = useSpotifyStore();
const toasts = useToastsStore();
const playback = useSpotifyPlayback();
const browse = useSpotifyBrowse();
const { openAlbum } = browse;
const np = computed(() => spotify.nowPlaying);
const ctx = computed<(SpotifyPlayingContext & { url?: string }) | null>(
  () => props.target ?? np.value?.context ?? null,
);
/** Whether the shown item is what Spotify plays; always so without a target. */
const isPlaying = computed(() => {
  if (!props.target) return true;
  const playing = np.value?.context?.uri;
  return !!playing && contextUri(playing) === contextUri(props.target.uri);
});
const current = computed(() => {
  const t = np.value?.track ?? null;
  return t ? { ...t, artists: t.artists ?? [] } : null;
});
const connected = computed(() => !!spotify.account?.connected);

/** The most tracks the app lists of a context; the header gives the full count. */
const maxTracks = 500;
const likedSongsUrl = 'https://open.spotify.com/collection/tracks';

const q = useQuery({
  queryKey: computed(() => ['spotify-context', ctx.value?.uri ?? '']),
  queryFn: () => api.spotifyContext(ctx.value!.uri),
  enabled: computed(() => !!ctx.value?.uri && connected.value),
  staleTime: 5 * 60_000,
});
const data = computed(() => (connected.value ? q.data.value : undefined));

const labels: Record<string, string> = {
  album: 'Album',
  playlist: 'Playlist',
  collection: 'Liked Songs',
  artist: 'Artist',
  show: 'Show',
};
const type = computed(() => data.value?.type ?? ctx.value?.type ?? '');
/** Whether each row names its album: not on an album page, where every row is the same one. */
const showAlbum = computed(() => ['playlist', 'collection', 'artist'].includes(type.value));
/** The row grid of a list wide enough for the Album column; the heading row shares it. */
const albumGrid = '@xl:grid @xl:grid-cols-[2rem_minmax(0,3fr)_minmax(0,2fr)_3.5rem_2rem]';
/** Whether a row has an album to show: an episode's "album" is its show. */
const hasAlbum = (t: { uri: string; album?: string }) =>
  showAlbum.value && !!t.album && !t.uri.startsWith('spotify:episode:');
const label = computed(() => labels[type.value] ?? 'Playing from');
const name = computed(
  () =>
    data.value?.name ||
    ctx.value?.name ||
    (type.value === 'collection' ? 'Liked Songs' : '') ||
    (type.value === 'album' && isPlaying.value ? current.value?.album : '') ||
    label.value,
);
const cover = computed(
  () =>
    data.value?.coverUrl ||
    ctx.value?.coverUrl ||
    (type.value === 'album' && isPlaying.value ? current.value?.coverUrl : '') ||
    '',
);
const url = computed(
  () =>
    data.value?.url ||
    ctx.value?.url ||
    (type.value === 'collection' ? likedSongsUrl : spotifyUrl(ctx.value?.uri ?? '')),
);

// An artist's popular tracks, which Spotify doesn't list for apps: the store's collection of what
// the Soloist reported.
const queued = computed<SpotifyTrack[]>(() => {
  if (type.value !== 'artist' || data.value?.tracks?.length || !isPlaying.value) return [];
  if (spotify.collected.uri !== ctx.value?.uri) return [];
  return spotify.collected.tracks.map((t) => ({
    ...t,
    artists: t.artists ?? [],
    url: spotifyUrl(t.uri),
  }));
});
const tracks = computed(() =>
  (queued.value.length > 1 ? queued.value : (data.value?.tracks ?? [])).map((t) => ({
    ...t,
    artists: t.artists ?? [],
  })),
);
// An opened album is marked by the playing track whatever plays from.
const marked = computed(() => findPlaying(tracks.value, current.value));
// An empty list shows the track alone, as no list does.
const listed = computed(() => !!data.value?.tracks?.length || queued.value.length > 1);
const more = computed(() => Math.max(0, (data.value?.total ?? 0) - maxTracks));
/** The list's running time, only when every track is listed: past the cap it would fall short. */
const runtime = computed(() => {
  if (queued.value.length > 1 || !listed.value || tracks.value.length < (data.value?.total ?? 0)) {
    return '';
  }
  const ms = tracks.value.reduce((sum, t) => sum + (t.durationMs || 0), 0);
  return ms > 0 ? formatLongDuration(ms) : '';
});
/** Why Spotify gave no list: a scope is missing (reconnect), or it keeps it (restricted). */
const unavailable = computed(() => data.value?.unavailable ?? '');
const failure = computed(() => {
  const e = connected.value ? q.error.value : null;
  return e ? e.message || "The app didn't send this list's tracks." : '';
});
// A query with no context is disabled and stays pending.
const pending = computed(() => connected.value && !!ctx.value?.uri && q.isPending.value);

// Spotify plays through the account, on a device that takes commands: with no account playback,
// the start device, which is the Soloist unless another was picked.
const canPlay = computed(
  () => connected.value && !(spotify.accountIdle && !spotify.startDevice) && !np.value?.restricted,
);
// A track plays inside its list when the list is listed and not the Soloist's queued artist list.
const rowsPlayable = computed(() => canPlay.value && listed.value && queued.value.length < 2);

const isShow = computed(() => type.value === 'show');
// A show is not a context Spotify starts playback in (to verify): its episodes play alone.
function play(trackUri: string) {
  if (!rowsPlayable.value || !ctx.value) return;
  if (isShow.value) void playback.playTrack(trackUri);
  else void playback.playInContext(ctx.value.uri, trackUri);
}
/**
 * A click on the row outside its links, buttons, menu and drag handle plays it; those act for
 * themselves.
 */
function playRow(e: MouseEvent, trackUri: string) {
  if ((e.target as Element).closest('a, button, [data-row-menu], [data-row-handle]')) return;
  play(trackUri);
}
function playContext(uri: string) {
  if (!canPlay.value) return;
  void playback.playContext(uri);
}
/** The header's Play: a show plays its first listed episode, any other item from its start. */
function playHeader(uri: string) {
  const first = tracks.value[0];
  if (isShow.value && first) void playback.playTrack(first.uri);
  else playContext(uri);
}
// The item that plays, paused: Resume continues it where it stopped.
const canResume = computed(
  () =>
    isPlaying.value &&
    !!np.value &&
    !np.value.playing &&
    canPlay.value &&
    (!spotify.held || spotify.canResume),
);
function resume() {
  spotify.play().catch(fail);
}

const fail = (e: unknown) => toasts.push(e instanceof Error ? e.message : String(e), 'error');
const isArtist = computed(() => type.value === 'artist');
/** The header's icon when the item has no cover. */
const coverIcon = computed(
  () =>
    ({ collection: Heart, playlist: ListMusic, artist: User, show: Podcast })[type.value] ?? Disc3,
);
const library = useSpotifyLibrary();
/**
 * What the header's button changes: an album or a show is saved, an artist or a playlist followed; Liked
 * Songs and a playlist the account owns have none. A playlist waits for its owner.
 */
const keep = computed(() => {
  if (!connected.value || !ctx.value?.uri) return null;
  if (type.value === 'album' || type.value === 'artist' || type.value === 'show') return type.value;
  if (type.value !== 'playlist' || !data.value) return null;
  // Until the account's id is known, an owned playlist can't be told from another's.
  if (!spotify.account?.id) return null;
  return data.value.ownerId === spotify.account.id ? null : 'playlist';
});
/** Whether the shown playlist is the account's own, so that its details can be edited. */
const owned = computed(
  () =>
    connected.value &&
    type.value === 'playlist' &&
    !!data.value &&
    !!spotify.account?.id &&
    data.value.ownerId === spotify.account.id,
);
/**
 * Whether the rows can be removed and moved: an owned playlist listed whole, where a row's index
 * is its position in the playlist.
 */
const editable = computed(() => owned.value && !!data.value?.complete && listed.value);
/**
 * Whether an edit of the rows waits for Spotify; the controls are disabled until it answers, as
 * the next edit starts from its answer.
 */
const editing = ref(false);
async function edit(fn: () => Promise<unknown>) {
  if (!editable.value || editing.value || !ctx.value) return;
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
  const next = tracks.value.slice(0, i).filter((t) => (t.linkedFrom || t.uri) !== trackUri).length;
  void edit(async () => {
    const removed = await library.removeFromPlaylist(ctx.value!.uri, trackUri, name.value);
    await focusRow(removed ? next : i);
  });
}
/**
 * Moves row from to to. refocus, for a move from the menu, puts the focus back on the menu button
 * of the moved row once Spotify answers: the rows are drawn again, which loses it.
 */
function moveRow(from: number, to: number, refocus = false) {
  if (from === to || to < 0 || to >= tracks.value.length) return;
  void edit(async () => {
    const moved = await library.movePlaylistItem(ctx.value!.uri, from, to);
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
  e.dataTransfer.setData('text/plain', tracks.value[i]?.name ?? '');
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
/** A deleted playlist is gone: back to the page that opened it, or to the home. */
function deleted() {
  if (!props.target) return browse.reset();
  browse.back();
}
const keepUri = computed(() => (keep.value ? libraryUri(ctx.value!.uri) : ''));
const kept = useLibraryState(keepUri);
const saveLabel = computed(() => {
  const noun = isShow.value ? 'show' : 'album';
  return kept.data.value ? `Remove ${noun} from library` : `Save ${noun}`;
});
// A failed first read leaves the button disabled, so it says why; a failed refresh of a known
// state leaves the button working and says nothing.
watch(
  () => kept.error.value,
  (e) => e && kept.data.value === undefined && fail(e),
);
const toggling = ref(false);
async function toggleKept() {
  if (!keep.value || toggling.value || kept.data.value === undefined) return;
  toggling.value = true;
  try {
    await library.setItemSaved(keepUri.value, keep.value, !kept.data.value);
  } finally {
    toggling.value = false;
  }
}
const artistId = computed(
  () =>
    contextUri(ctx.value?.uri ?? '')
      .split(':')
      .pop() ?? '',
);
// An artist's releases are a list per group, each with its own pages: Spotify sends a group only
// after the whole group before it, so one list would bury the singles behind the albums.
function releases(group: SpotifyReleaseGroup) {
  const query = useInfiniteQuery({
    queryKey: computed(() => ['spotify-artist-albums', contextUri(ctx.value?.uri ?? ''), group]),
    queryFn: ({ pageParam }) => api.spotifyArtistAlbums(artistId.value, group, pageParam),
    initialPageParam: 0,
    getNextPageParam: (last) => (last.hasMore ? last.next : undefined),
    enabled: computed(() => isArtist.value && !!artistId.value && connected.value),
    staleTime: 5 * 60_000,
  });
  const list = computed(() =>
    (query.data.value?.pages ?? [])
      .flatMap((p) => p.items)
      .map((a) => ({ ...a, artists: a.artists ?? [] })),
  );
  async function more() {
    const r = await query.fetchNextPage();
    if (r.isError) fail(r.error);
  }
  return { group, query, list, more };
}
const releaseLists = [
  { title: 'Albums', moreLabel: 'Show more albums', ...releases('album') },
  { title: 'Singles and EPs', moreLabel: 'Show more singles', ...releases('single') },
  { title: 'Compilations', moreLabel: 'Show more compilations', ...releases('compilation') },
  { title: 'Appears on', moreLabel: 'Show more appearances', ...releases('appears_on') },
];
const albumsPending = computed(
  () => connected.value && releaseLists.some((r) => r.query.isPending.value),
);
const albumsEmpty = computed(() => releaseLists.every((r) => !r.list.value.length));
const albumsFailure = computed(() => {
  // A failed next page keeps the albums already listed and toasts instead.
  if (!connected.value || !albumsEmpty.value) return '';
  const e = releaseLists.find((r) => r.query.error.value)?.query.error.value;
  return e ? e.message || "Spotify didn't send the albums." : '';
});

// Spotify types an EP as a single, so the singles list labels neither.
const albumSubtitle = (a: SpotifyAlbumSummary, group: SpotifyReleaseGroup) =>
  [a.year, a.type === 'compilation' && group !== 'compilation' ? 'Compilation' : '']
    .filter(Boolean)
    .join(' · ');
// A release the artist appears on is someone else's, so its card names whose.
const albumArtists = (a: SpotifyAlbumSummary, group: SpotifyReleaseGroup) =>
  group === 'appears_on' ? { names: a.artists ?? [], uris: a.artistUris } : undefined;

// The library's own copy of the album or artist, which plays lossless on any player. An album
// page needs its artist: from the card or search result that opened it, or the playing track.
const localPlayback = usePlayback();
const local = useLibraryMatch(() => {
  const title = data.value?.name || ctx.value?.name;
  if (!title) return null;
  if (type.value === 'artist') return { artist: title };
  if (type.value !== 'album') return null;
  const artist = props.target ? props.target.artists?.[0] : current.value?.artists[0];
  return artist ? { artist, album: title } : null;
});
const localLink = computed(() => {
  const m = local.value;
  if (type.value === 'artist' && m.artistId) {
    const id = m.artistId;
    return { to: { name: 'artist', params: { id } }, exact: true, source: { artistId: id } };
  }
  if (type.value === 'album' && m.albumId) {
    const id = m.albumId;
    return { to: { name: 'album', params: { id } }, exact: !!m.exact, source: { albumId: id } };
  }
  return null;
});

const list = ref<HTMLElement | null>(null);
watch(
  () => [current.value?.uri, tracks.value.length, isPlaying.value] as const,
  async ([uri, , playing], prev) => {
    if (!playing || !uri || (prev && prev[2] && prev[0] === uri && prev[1] > 0)) return;
    await nextTick();
    list.value?.querySelector('[aria-current="true"]')?.scrollIntoView({ block: 'nearest' });
  },
  { immediate: true },
);
</script>

<template>
  <section :aria-label="target ? name : 'Playing on Spotify'" data-testid="spotify-detail">
    <header class="flex flex-col gap-6 sm:flex-row sm:items-start">
      <component
        :is="url ? 'a' : 'div'"
        :href="url || undefined"
        :target="url ? '_blank' : undefined"
        :rel="url ? 'noopener noreferrer' : undefined"
        :aria-label="url ? `Open ${name} in Spotify` : undefined"
        class="block aspect-square w-40 shrink-0 overflow-hidden bg-zinc-200 shadow-2xl sm:w-48 dark:bg-zinc-800"
        :class="isArtist ? 'rounded-full' : 'rounded-lg'"
        data-testid="spotify-cover"
      >
        <img
          v-if="cover"
          :src="cover"
          alt=""
          class="h-full w-full object-cover"
          referrerpolicy="no-referrer"
        />
        <div v-else class="flex h-full w-full items-center justify-center text-zinc-400">
          <component
            :is="coverIcon"
            class="h-1/3 w-1/3"
            aria-hidden="true"
            :data-testid="`spotify-cover-icon-${type || 'album'}`"
          />
        </div>
      </component>
      <div class="min-w-0">
        <p class="text-xs font-semibold tracking-wider text-zinc-500 uppercase">{{ label }}</p>
        <h2
          class="mt-1 font-bold tracking-tight break-words"
          :class="headingSize(name)"
          :title="name"
        >
          {{ name }}
        </h2>
        <p v-if="data" class="mt-2 text-sm text-zinc-500">
          <span
            v-if="target?.artistUris?.length"
            class="font-medium text-zinc-800 dark:text-zinc-200"
            data-testid="spotify-detail-artists"
            ><SpotifyArtists :names="target.artists ?? []" :uris="target.artistUris"
          /></span>
          <span v-else-if="data.owner" class="font-medium text-zinc-800 dark:text-zinc-200">{{
            data.owner
          }}</span>
          <template v-if="data.total > 0">
            <template v-if="target?.artistUris?.length || data.owner"> · </template>{{ data.total }}
            {{ isShow ? 'episode' : 'track' }}{{ data.total === 1 ? '' : 's' }}
          </template>
          <template v-if="runtime"> · {{ runtime }}</template>
        </p>
        <p v-if="isPlaying" class="mt-2 text-xs text-zinc-500">
          Playing on Spotify<template v-if="np?.deviceName">
            ·
            <span :title="spotifyDeviceTitle(np.deviceName)">{{
              spotifyDeviceName(np.deviceName, np.deviceType)
            }}</span></template
          >
          <template v-if="np?.source === 'soloist'"> · Soloist</template
          ><template v-if="np && !np.playing"> · Paused</template>
        </p>
        <div
          v-if="url || keep || owned || canResume || (canPlay && ctx && !isPlaying)"
          class="mt-2 flex min-h-[34px] flex-wrap items-center gap-3"
        >
          <a
            v-if="url"
            :href="url"
            target="_blank"
            rel="noopener noreferrer"
            class="inline-flex items-center gap-1 text-xs text-zinc-500 hover:underline"
          >
            <ExternalLink class="h-3 w-3" aria-hidden="true" /> Open in Spotify
          </a>
          <button
            v-if="canResume"
            type="button"
            class="btn"
            data-testid="spotify-detail-resume"
            @click="resume"
          >
            <Play class="h-4 w-4" aria-hidden="true" /> Resume
          </button>
          <button
            v-if="canPlay && ctx && !isPlaying && (!isShow || listed)"
            type="button"
            class="btn"
            data-testid="spotify-detail-play"
            @click="playHeader(ctx.uri)"
          >
            <Play class="h-4 w-4" aria-hidden="true" /> Play
          </button>
          <button
            v-if="keep === 'album' || keep === 'show'"
            type="button"
            class="btn"
            :aria-label="saveLabel"
            :title="saveLabel"
            :aria-pressed="!!kept.data.value"
            :disabled="kept.data.value === undefined || toggling"
            data-testid="spotify-detail-keep"
            @click="toggleKept"
          >
            <Heart
              class="h-4 w-4"
              :class="kept.data.value && 'fill-current text-accent'"
              aria-hidden="true"
            />
          </button>
          <button
            v-else-if="keep"
            type="button"
            class="btn"
            :aria-pressed="!!kept.data.value"
            :disabled="kept.data.value === undefined || toggling"
            data-testid="spotify-detail-keep"
            @click="toggleKept"
          >
            {{ kept.data.value ? 'Following' : 'Follow' }}
          </button>
          <SpotifyPlaylistMenu
            v-if="owned && data && ctx"
            :uri="ctx.uri"
            :name="name"
            :description="data.description ?? ''"
            @deleted="deleted"
          />
        </div>
        <p
          v-if="localLink"
          class="mt-3 flex flex-wrap items-center gap-x-2 gap-y-1 text-sm text-zinc-500"
          data-testid="spotify-detail-local-line"
        >
          <Library class="h-4 w-4 text-accent" aria-hidden="true" />
          <RouterLink
            :to="localLink.to"
            class="font-medium text-zinc-800 hover:underline dark:text-zinc-200"
            :title="localLink.exact ? undefined : 'The library has another edition'"
            data-testid="spotify-detail-local"
            >{{ localLink.exact ? 'In your library' : 'Possibly in your library' }}</RouterLink
          >
          <span aria-hidden="true">·</span>
          <button
            type="button"
            class="inline-flex items-center gap-1 hover:text-zinc-800 hover:underline dark:hover:text-zinc-200"
            data-testid="spotify-detail-play-local"
            @click="localPlayback.enqueue(localLink.source)"
          >
            <Play class="h-3.5 w-3.5" aria-hidden="true" /> Play from library
          </button>
        </p>
      </div>
    </header>

    <div class="@container mt-8">
      <LoadingSpinner v-if="pending" />
      <template v-else>
        <p v-if="failure" class="mb-3 text-sm text-red-500" role="alert">{{ failure }}</p>
        <SpotifyAllowAccess v-else-if="unavailable === 'reconnect'" class="mb-3" />
        <!-- An artist has no track list to keep: its page is the header, the playing track and its albums. -->
        <p
          v-else-if="unavailable === 'restricted' && type !== 'artist'"
          class="mb-3 text-sm text-zinc-500"
        >
          Spotify doesn't share this list's tracks with apps.
        </p>
        <p
          v-else-if="data && !listed && !isPlaying && !isArtist"
          class="mb-3 text-sm text-zinc-500"
        >
          Spotify lists no {{ isShow ? 'episodes' : 'tracks' }} for this
          {{ type === 'album' || isShow ? type : 'list' }}.
        </p>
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
            <li
              v-for="(t, i) in tracks"
              :key="`${i}-${t.uri}`"
              class="group relative flex items-center gap-3 rounded-lg px-2 py-1.5"
              :class="[
                {
                  'text-accent': i === marked,
                  'cursor-pointer hover:bg-zinc-500/10': rowsPlayable,
                },
                showAlbum && albumGrid,
              ]"
              :aria-current="i === marked ? 'true' : undefined"
              data-testid="spotify-detail-row"
              @click="playRow($event, t.linkedFrom || t.uri)"
              @dragover="dragOverRow($event, i)"
              @drop.prevent="drop(i)"
            >
              <!-- The drop line sits on the gap where the row would land, over no row's edge. -->
              <span
                v-if="dropBefore === i || (dropBefore === tracks.length && i === tracks.length - 1)"
                class="pointer-events-none absolute inset-x-0 h-0.5 rounded-full bg-accent"
                :class="dropBefore === i ? '-top-px' : '-bottom-px'"
                data-testid="spotify-detail-drop-line"
              />
              <span class="relative w-8 shrink-0 text-right text-sm text-zinc-500 tabular-nums">
                <!-- Keyboard users move a row from its menu instead. -->
                <span
                  v-if="editable"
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
                <span :class="{ 'group-hover:invisible': editable }">
                  <AudioLines
                    v-if="i === marked"
                    class="ml-auto h-4 w-4 text-accent"
                    aria-hidden="true"
                  />
                  <template v-else>{{ i + 1 }}</template>
                </span>
              </span>
              <div class="min-w-0 flex-1">
                <button
                  v-if="rowsPlayable"
                  type="button"
                  class="block w-full truncate text-left text-sm"
                  :title="t.name"
                  :aria-label="`Play ${t.name}`"
                  data-testid="spotify-detail-row-play"
                  @click="play(t.linkedFrom || t.uri)"
                >
                  {{ t.name }}
                </button>
                <p v-else class="truncate text-sm" :title="t.name">{{ t.name }}</p>
                <!-- An episode's artist is its show, which the page is: no line repeats it. -->
                <p v-if="!isShow" class="truncate text-xs text-zinc-500">
                  <SpotifyArtists :names="t.artists" :uris="t.artistUris" /><span
                    v-if="hasAlbum(t)"
                    class="@xl:hidden"
                    data-testid="spotify-detail-row-album-inline"
                  >
                    <template v-if="t.artists.length"> · </template><SpotifyAlbumLink :track="t"
                  /></span>
                </p>
              </div>
              <div
                v-if="showAlbum"
                class="hidden min-w-0 text-sm @xl:block"
                :class="{ 'text-zinc-500': i !== marked }"
                data-testid="spotify-detail-row-album"
              >
                <SpotifyAlbumLink v-if="hasAlbum(t)" :track="t" />
              </div>
              <span class="text-sm text-zinc-500 tabular-nums @xl:text-right">{{
                formatDuration(t.durationMs)
              }}</span>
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
            </li>
          </template>
          <li
            v-else-if="current && isPlaying"
            class="group flex items-center gap-3 rounded-lg px-2 py-1.5 text-accent"
            :class="{ [albumGrid]: showAlbum }"
            aria-current="true"
            data-testid="spotify-detail-row"
          >
            <span class="w-8 shrink-0">
              <AudioLines class="ml-auto h-4 w-4 text-accent" aria-hidden="true" />
            </span>
            <div class="min-w-0 flex-1">
              <p class="truncate text-sm" :title="current.name">{{ current.name }}</p>
              <p class="truncate text-xs text-zinc-500">
                <SpotifyArtists :names="current.artists" :uris="current.artistUris" /><span
                  v-if="hasAlbum(current)"
                  class="@xl:hidden"
                  data-testid="spotify-detail-row-album-inline"
                >
                  <template v-if="current.artists.length"> · </template
                  ><SpotifyAlbumLink :track="current"
                /></span>
              </p>
            </div>
            <div
              v-if="showAlbum"
              class="hidden min-w-0 text-sm @xl:block"
              data-testid="spotify-detail-row-album"
            >
              <SpotifyAlbumLink v-if="hasAlbum(current)" :track="current" />
            </div>
            <span class="text-sm text-zinc-500 tabular-nums @xl:text-right">{{
              formatDuration(current.durationMs)
            }}</span>
            <div class="w-8 shrink-0">
              <SpotifyRowMenu :uri="current.uri" :label="current.name" />
            </div>
          </li>
        </ol>
        <p v-if="listed && more > 0" class="mt-3 text-sm text-zinc-500">
          and {{ more }} more in
          <a :href="url" target="_blank" rel="noopener noreferrer" class="underline">Spotify</a>
        </p>
      </template>
    </div>

    <div v-if="isArtist && connected" class="mt-8" data-testid="spotify-detail-albums">
      <LoadingSpinner v-if="albumsPending" />
      <p v-else-if="albumsFailure" class="text-sm text-red-500" role="alert">
        {{ albumsFailure }}
      </p>
      <p v-else-if="albumsEmpty" class="text-sm text-zinc-500">
        Spotify lists no albums for this artist.
      </p>
      <template v-for="r in releaseLists" v-else :key="r.group">
        <section
          v-if="r.list.value.length"
          class="mt-8 first:mt-0"
          :aria-label="r.title"
          :data-testid="`spotify-detail-group-${r.group}`"
        >
          <h3 class="mb-3 text-lg font-semibold">{{ r.title }}</h3>
          <div class="grid grid-cols-[repeat(auto-fill,minmax(9rem,1fr))] gap-4">
            <SpotifyAlbumCard
              v-for="(a, i) in r.list.value"
              :key="`${i}-${a.uri}`"
              :album="a"
              :subtitle="albumSubtitle(a, r.group)"
              :artists="albumArtists(a, r.group)"
              :library-artist="a.artists?.[0] ?? name"
              :playable="canPlay"
              :uri="a.uri"
              data-testid="spotify-detail-album"
              @open="openAlbum(a)"
              @play="playContext(a.uri)"
            />
          </div>
          <button
            v-if="r.query.hasNextPage.value"
            type="button"
            class="btn mt-3"
            data-testid="spotify-detail-more"
            :disabled="r.query.isFetchingNextPage.value"
            @click="r.more"
          >
            {{ r.moreLabel }}
          </button>
        </section>
      </template>
    </div>
  </section>
</template>

<style scoped>
@reference '../../styles/main.css';
.btn {
  @apply inline-flex items-center gap-1.5 rounded-full border border-zinc-300 px-4 py-1.5 text-sm hover:bg-zinc-500/10 disabled:opacity-50 dark:border-zinc-700;
}
</style>
