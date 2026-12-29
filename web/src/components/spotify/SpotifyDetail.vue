<script setup lang="ts">
import { useQuery } from '@tanstack/vue-query';
import { computed } from 'vue';
import { api } from '@/api/client';
import type { SpotifyBrowseTarget, SpotifyTrack } from '@/api/types';
import LoadingSpinner from '@/components/common/LoadingSpinner.vue';
import SpotifyAllowAccess from '@/components/spotify/SpotifyAllowAccess.vue';
import SpotifyArtistMore from '@/components/spotify/SpotifyArtistMore.vue';
import SpotifyArtistReleases from '@/components/spotify/SpotifyArtistReleases.vue';
import SpotifyCopyrights from '@/components/spotify/SpotifyCopyrights.vue';
import SpotifyDetailHeader from '@/components/spotify/SpotifyDetailHeader.vue';
import SpotifyTrackList from '@/components/spotify/SpotifyTrackList.vue';
import { useSpotifyBrowse } from '@/composables/useSpotifyBrowse';
import { useSpotifyPlayback } from '@/composables/useSpotifyPlayback';
import { formatLongDuration } from '@/lib/format';
import { findPlaying } from '@/lib/spotifyTrack';
import {
  contextUri,
  type SpotifyPlayingContext,
  spotifyUrl,
  useSpotifyStore,
} from '@/stores/spotify';

// The album, playlist, Liked Songs, show or artist the track plays from, or the one opened from a
// search result or a card (target): its header, its tracks and, for an artist, its releases. The
// playback controls live in the player bar. The Back button is in the row above, on the Spotify
// page.
const props = defineProps<{ target?: SpotifyBrowseTarget }>();
const spotify = useSpotifyStore();
const playback = useSpotifyPlayback();
const { openArtistByUri } = useSpotifyBrowse();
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
const isShow = computed(() => type.value === 'show');
const isArtist = computed(() => type.value === 'artist');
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

// An artist's popular tracks, playlists and related artists, from Spotify's private API while its
// switch is on.
const artistPage = useQuery({
  queryKey: computed(() => ['spotify-artist-page', ctx.value?.uri ?? '']),
  queryFn: () => api.spotifyArtistPage(ctx.value!.uri.split(':').pop()!),
  enabled: computed(() => isArtist.value && !!ctx.value?.uri && connected.value),
  staleTime: 5 * 60_000,
});
const artist = computed(() =>
  isArtist.value && connected.value ? artistPage.data.value : undefined,
);
const popular = computed(() => artist.value?.tracks ?? []);
// Without them, the store's collection of what the Soloist reported of the artist's list.
const queued = computed<SpotifyTrack[]>(() => {
  if (!isArtist.value || popular.value.length || !isPlaying.value) return [];
  if (spotify.collected.uri !== ctx.value?.uri) return [];
  return spotify.collected.tracks.map((t) => ({
    ...t,
    artists: t.artists ?? [],
    url: spotifyUrl(t.uri),
  }));
});
const tracks = computed(() =>
  (popular.value.length
    ? popular.value
    : queued.value.length > 1
      ? queued.value
      : (data.value?.tracks ?? [])
  ).map((t) => ({
    ...t,
    artists: t.artists ?? [],
  })),
);
// The private API names no albums for an artist's tracks (to verify).
const showAlbum = computed(
  () =>
    ['playlist', 'collection'].includes(type.value) ||
    (isArtist.value && (!popular.value.length || popular.value.some((t) => t.album))),
);
// An opened album is marked by the playing track whatever plays from.
const marked = computed(() => findPlaying(tracks.value, current.value));
// An empty list shows the track alone, as no list does.
const listed = computed(
  () => !!data.value?.tracks?.length || !!popular.value.length || queued.value.length > 1,
);
const more = computed(() => Math.max(0, (data.value?.total ?? 0) - maxTracks));
/** The list's running time, only when every track is listed: past the cap it would fall short. */
const runtime = computed(() => {
  if (isArtist.value || !listed.value || tracks.value.length < (data.value?.total ?? 0)) {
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

// A show is not a context Spotify starts playback in (to verify): its episodes play alone. An artist
// is not one it starts at a track, so its rows play as a list from the clicked one. That playback has
// no context, so a page that follows what plays opens the artist to keep its list.
function play(trackUri: string) {
  if (!rowsPlayable.value || !ctx.value) return;
  if (isShow.value) void playback.playTrack(trackUri);
  else if (isArtist.value) {
    const uris = tracks.value.map((t) => t.uri);
    if (!props.target) openArtistByUri(ctx.value.uri, name.value);
    void playback.playTracks(uris.slice(uris.indexOf(trackUri)));
  } else void playback.playInContext(ctx.value.uri, trackUri);
}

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
</script>

<template>
  <section :aria-label="target ? name : 'Playing on Spotify'" data-testid="spotify-detail">
    <SpotifyDetailHeader
      :target="target"
      :ctx="ctx"
      :data="data"
      :type="type"
      :label="label"
      :name="name"
      :cover="cover"
      :url="url"
      :is-playing="isPlaying"
      :can-play="canPlay"
      :listed="listed"
      :runtime="runtime"
      :owned="owned"
      :first-uri="tracks[0]?.uri"
    />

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
        <h3 v-if="popular.length" class="section-title">Popular</h3>
        <SpotifyTrackList
          :uri="ctx?.uri ?? ''"
          :name="name"
          :tracks="tracks"
          :current="current"
          :marked="marked"
          :listed="listed"
          :is-playing="isPlaying"
          :is-show="isShow"
          :show-album="showAlbum"
          :rows-playable="rowsPlayable"
          :editable="editable"
          @play="play"
        />
        <p v-if="listed && more > 0" class="mt-3 text-sm text-zinc-500">
          and {{ more }} more in
          <a :href="url" target="_blank" rel="noopener noreferrer" class="underline">Spotify</a>
        </p>
        <SpotifyCopyrights
          v-if="data"
          class="mt-6"
          :release-date="data.releaseDate"
          :copyrights="data.copyrights"
        />
      </template>
    </div>

    <SpotifyArtistReleases
      v-if="isArtist && connected && ctx"
      class="mt-8"
      :uri="ctx.uri"
      :name="name"
      :can-play="canPlay"
    />
    <SpotifyArtistMore v-if="artist" :page="artist" :name="name" :can-play="canPlay" />
  </section>
</template>
