<script setup lang="ts">
import { AudioLines, Disc3, ExternalLink } from '@lucide/vue';
import { useQuery } from '@tanstack/vue-query';
import { computed, nextTick, ref, watch } from 'vue';
import { api } from '@/api/client';
import type { SpotifyTrack } from '@/api/types';
import LoadingSpinner from '@/components/common/LoadingSpinner.vue';
import SpotifyAllowAccess from '@/components/spotify/SpotifyAllowAccess.vue';
import { formatDuration, formatLongDuration, formatPlayedAt, headingSize } from '@/lib/format';
import { type SpotifyPlayingContext, spotifyUrl, useSpotifyStore } from '@/stores/spotify';
import { useToastsStore } from '@/stores/toasts';

// The album, playlist, Liked Songs or artist the track plays from, with its tracks. The controls
// live in the player bar. In 'last' mode it is what played last, given by the props, and a click
// on a track is the parent's to play.
type ShownContext = SpotifyPlayingContext & { url?: string };
const props = withDefaults(
  defineProps<{
    mode?: 'playing' | 'last';
    context?: ShownContext | null;
    /** The marked track. */
    track?: SpotifyTrack | null;
    /** When the track played, RFC 3339, for the 'last' header line. */
    playedAt?: string;
    playable?: boolean;
  }>(),
  { mode: 'playing', context: undefined, track: undefined, playedAt: '', playable: undefined },
);
const emit = defineEmits<{ play: [contextUri: string, trackUri: string] }>();

const spotify = useSpotifyStore();
const toasts = useToastsStore();
const last = computed(() => props.mode === 'last');
const np = computed(() => (last.value ? null : spotify.nowPlaying));
const ctx = computed<ShownContext | null>(() =>
  props.context !== undefined ? props.context : (np.value?.context ?? null),
);
const current = computed(() => {
  const t = props.track !== undefined ? props.track : (np.value?.track ?? null);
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
};
const type = computed(() => data.value?.type ?? ctx.value?.type ?? '');
// A last-played track from no context heads the page itself.
const bare = computed(() => last.value && !ctx.value);
const label = computed(() => (bare.value ? 'Track' : (labels[type.value] ?? 'Playing from')));
const name = computed(
  () =>
    (bare.value ? current.value?.name : '') ||
    data.value?.name ||
    ctx.value?.name ||
    (type.value === 'collection' ? 'Liked Songs' : '') ||
    (type.value === 'album' ? current.value?.album : '') ||
    label.value,
);
const cover = computed(
  () =>
    data.value?.coverUrl ||
    ctx.value?.coverUrl ||
    (type.value === 'album' || bare.value ? current.value?.coverUrl : '') ||
    '',
);
const url = computed(() => {
  if (bare.value) return current.value?.url ?? '';
  return (
    data.value?.url ||
    ctx.value?.url ||
    (type.value === 'collection' ? likedSongsUrl : spotifyUrl(ctx.value?.uri ?? ''))
  );
});
const playedAt = computed(() => {
  const at = Date.parse(props.playedAt);
  return Number.isNaN(at) ? '' : formatPlayedAt(at / 1000);
});

// An artist's popular tracks, which Spotify doesn't list for apps: the store's collection of what
// the Soloist reported.
const queued = computed<SpotifyTrack[]>(() => {
  if (last.value || type.value !== 'artist' || data.value?.tracks?.length) return [];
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
/** How far apart two copies of one recording may run. */
const sameLengthMs = 2000;
/**
 * The marked track's row. The player may report another copy of a listed track: one Spotify
 * relinked for the market, which the list links, or another release of the album, which nothing
 * links, so a row with the same name, artists and length stands in for that.
 */
const marked = computed(() => {
  const c = current.value;
  if (!c) return -1;
  const i = tracks.value.findIndex((t) => t.uri === c.uri || t.linkedFrom === c.uri);
  if (i >= 0) return i;
  const artists = c.artists.join('\n');
  return tracks.value.findIndex(
    (t) =>
      t.name === c.name &&
      t.artists.join('\n') === artists &&
      Math.abs(t.durationMs - c.durationMs) <= sameLengthMs,
  );
});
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

// Spotify plays a track in an album or playlist through the account, on a device that takes
// commands.
// The Soloist the playing view shows while the account plays nothing, when it lists a row for it.
const heldId = computed(() =>
  spotify.accountIdle && spotify.followSoloist
    ? spotify.devices.find((d) => d.soloist)?.id
    : undefined,
);
// A click there can only target that row: with the Soloist unlisted there is no device to name.
const unreachable = computed(
  () => !last.value && spotify.accountIdle && spotify.followSoloist && !heldId.value,
);
const playable = computed(
  () =>
    connected.value &&
    listed.value &&
    queued.value.length < 2 &&
    !unreachable.value &&
    (props.playable !== undefined ? props.playable : !np.value?.restricted),
);

function play(trackUri: string) {
  if (!playable.value || !ctx.value) return;
  if (last.value) {
    emit('play', ctx.value.uri, trackUri);
    return;
  }
  spotify
    .playInContext(ctx.value.uri, trackUri, heldId.value)
    .catch((e) => toasts.push(e instanceof Error ? e.message : String(e), 'error'));
}

// The last-played view says where a click plays only once the tracks are listed.
defineExpose({ listed, pending });

const list = ref<HTMLElement | null>(null);
watch(
  () => [current.value?.uri, tracks.value.length] as const,
  async ([uri], prev) => {
    if (!uri || (prev && prev[0] === uri && prev[1] > 0)) return;
    await nextTick();
    list.value?.querySelector('[aria-current="true"]')?.scrollIntoView({ block: 'nearest' });
  },
  { immediate: true },
);
</script>

<template>
  <section
    :aria-label="last ? 'Last played on Spotify' : 'Playing on Spotify'"
    data-testid="spotify-context"
  >
    <header class="flex flex-col gap-6 sm:flex-row sm:items-start">
      <component
        :is="url ? 'a' : 'div'"
        :href="url || undefined"
        :target="url ? '_blank' : undefined"
        :rel="url ? 'noopener noreferrer' : undefined"
        :aria-label="url ? `Open ${name} in Spotify` : undefined"
        class="block aspect-square w-40 shrink-0 overflow-hidden rounded-lg bg-zinc-200 shadow-2xl sm:w-48 dark:bg-zinc-800"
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
          <Disc3 class="h-1/3 w-1/3" aria-hidden="true" />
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
          <span v-if="data.owner" class="font-medium text-zinc-800 dark:text-zinc-200">{{
            data.owner
          }}</span>
          <template v-if="data.total > 0">
            <template v-if="data.owner"> · </template>{{ data.total }}
            {{ data.total === 1 ? 'track' : 'tracks' }}
          </template>
          <template v-if="runtime"> · {{ runtime }}</template>
        </p>
        <p v-if="last" class="mt-2 text-xs text-zinc-500">
          Last played<template v-if="playedAt"> · {{ playedAt }}</template>
        </p>
        <p v-else class="mt-2 text-xs text-zinc-500">
          Playing on Spotify<template v-if="np?.deviceName"> · {{ np.deviceName }}</template>
          <template v-if="np?.source === 'soloist'"> · Soloist</template
          ><template v-if="np && !np.playing"> · Paused</template>
        </p>
        <a
          v-if="url"
          :href="url"
          target="_blank"
          rel="noopener noreferrer"
          class="mt-1 inline-flex items-center gap-1 text-xs text-zinc-500 hover:underline"
        >
          <ExternalLink class="h-3 w-3" aria-hidden="true" /> Open in Spotify
        </a>
      </div>
    </header>

    <div class="mt-8">
      <LoadingSpinner v-if="pending" />
      <template v-else>
        <p v-if="failure" class="mb-3 text-sm text-red-500" role="alert">{{ failure }}</p>
        <SpotifyAllowAccess v-else-if="unavailable === 'reconnect'" class="mb-3" />
        <!-- An artist has no track list to keep: its page is the header and the playing track. -->
        <p
          v-else-if="unavailable === 'restricted' && type !== 'artist'"
          class="mb-3 text-sm text-zinc-500"
        >
          Spotify doesn't share this list's tracks with apps.
        </p>
        <ol ref="list" data-testid="spotify-context-tracks">
          <template v-if="listed">
            <li
              v-for="(t, i) in tracks"
              :key="`${i}-${t.uri}`"
              class="flex items-center gap-3 rounded-lg px-2 py-1.5"
              :class="{
                'text-accent': i === marked,
                'cursor-pointer hover:bg-zinc-500/10': playable,
              }"
              :aria-current="i === marked ? 'true' : undefined"
              :role="playable ? 'button' : undefined"
              :tabindex="playable ? 0 : undefined"
              :aria-label="playable ? `Play ${t.name}` : undefined"
              data-testid="spotify-context-row"
              @click="play(t.linkedFrom || t.uri)"
              @keydown.enter="play(t.linkedFrom || t.uri)"
            >
              <span class="w-8 shrink-0 text-right text-sm text-zinc-500 tabular-nums">
                <AudioLines
                  v-if="i === marked"
                  class="ml-auto h-4 w-4 text-accent"
                  aria-hidden="true"
                />
                <template v-else>{{ i + 1 }}</template>
              </span>
              <div class="min-w-0 flex-1">
                <p class="truncate text-sm">{{ t.name }}</p>
                <p class="truncate text-xs text-zinc-500">{{ t.artists.join(', ') }}</p>
              </div>
              <span class="text-sm text-zinc-500 tabular-nums">{{
                formatDuration(t.durationMs)
              }}</span>
            </li>
          </template>
          <li
            v-else-if="current"
            class="flex items-center gap-3 rounded-lg px-2 py-1.5 text-accent"
            aria-current="true"
            data-testid="spotify-context-row"
          >
            <span class="w-8 shrink-0">
              <AudioLines class="ml-auto h-4 w-4 text-accent" aria-hidden="true" />
            </span>
            <div class="min-w-0 flex-1">
              <p class="truncate text-sm">{{ current.name }}</p>
              <p class="truncate text-xs text-zinc-500">{{ current.artists.join(', ') }}</p>
            </div>
            <span class="text-sm text-zinc-500 tabular-nums">{{
              formatDuration(current.durationMs)
            }}</span>
          </li>
        </ol>
        <p v-if="listed && more > 0" class="mt-3 text-sm text-zinc-500">
          and {{ more }} more in
          <a :href="url" target="_blank" rel="noopener noreferrer" class="underline">Spotify</a>
        </p>
      </template>
    </div>
  </section>
</template>
