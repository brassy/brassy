<script setup lang="ts">
import { Disc3, ExternalLink, Heart, Library, ListMusic, Play, Podcast, User } from '@lucide/vue';
import { computed, ref, watch } from 'vue';
import type { SpotifyBrowseTarget, SpotifyContext } from '@/api/types';
import CoverArt from '@/components/common/CoverArt.vue';
import DetailHeader from '@/components/common/DetailHeader.vue';
import SpotifyArtists from '@/components/spotify/SpotifyArtists.vue';
import SpotifyPlaylistMenu from '@/components/spotify/SpotifyPlaylistMenu.vue';
import { useLibraryMatch } from '@/composables/useLibraryMatch';
import { usePlayback } from '@/composables/usePlayback';
import { useSpotifyBrowse } from '@/composables/useSpotifyBrowse';
import { libraryUri, useLibraryState, useSpotifyLibrary } from '@/composables/useSpotifyLibrary';
import { useSpotifyPlayback } from '@/composables/useSpotifyPlayback';
import { spotifyDeviceName, spotifyDeviceTitle } from '@/lib/deviceIcon';
import { type SpotifyPlayingContext, useSpotifyStore } from '@/stores/spotify';
import { useToastsStore } from '@/stores/toasts';

// The head of SpotifyDetail: the cover, the item's name and details, where it plays, and its
// buttons (Open in Spotify, Resume or Play, Save or Follow, the owned playlist's menu), then the
// library's own copy of the album or artist when it has one.
const props = defineProps<{
  target?: SpotifyBrowseTarget;
  ctx: (SpotifyPlayingContext & { url?: string }) | null;
  data?: SpotifyContext;
  type: string;
  label: string;
  name: string;
  cover: string;
  url: string;
  isPlaying: boolean;
  canPlay: boolean;
  listed: boolean;
  runtime: string;
  owned: boolean;
  /** The first listed track, which a show's Play starts. */
  firstUri?: string;
}>();

const spotify = useSpotifyStore();
const toasts = useToastsStore();
const playback = useSpotifyPlayback();
const browse = useSpotifyBrowse();
const library = useSpotifyLibrary();
const np = computed(() => spotify.nowPlaying);
const connected = computed(() => !!spotify.account?.connected);
const isShow = computed(() => props.type === 'show');
const isArtist = computed(() => props.type === 'artist');
const fail = (e: unknown) => toasts.push(e instanceof Error ? e.message : String(e), 'error');

/** The header's icon when the item has no cover. */
const coverIcon = computed(
  () =>
    ({ collection: Heart, playlist: ListMusic, artist: User, show: Podcast })[props.type] ?? Disc3,
);

/** Play: a show plays its first listed episode, any other item from its start. */
function play(uri: string) {
  if (!props.canPlay) return;
  if (isShow.value && props.firstUri) void playback.playTrack(props.firstUri);
  else void playback.playContext(uri);
}
// The item that plays, paused: Resume continues it where it stopped.
const canResume = computed(
  () =>
    props.isPlaying &&
    !!np.value &&
    !np.value.playing &&
    props.canPlay &&
    (!spotify.held || spotify.canResume),
);
function resume() {
  spotify.play().catch(fail);
}

/**
 * What the Save or Follow button changes: an album or a show is saved, an artist or a playlist
 * followed; Liked Songs and a playlist the account owns have none. A playlist waits for its owner.
 */
const keep = computed(() => {
  if (!connected.value || !props.ctx?.uri) return null;
  if (props.type === 'album' || props.type === 'artist' || props.type === 'show') return props.type;
  if (props.type !== 'playlist' || !props.data) return null;
  // Until the account's id is known, an owned playlist can't be told from another's.
  if (!spotify.account?.id) return null;
  return props.data.ownerId === spotify.account.id ? null : 'playlist';
});
const keepUri = computed(() => (keep.value ? libraryUri(props.ctx!.uri) : ''));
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

/** A deleted playlist is gone: back to the page that opened it, or to the home. */
function deleted() {
  if (!props.target) return browse.reset();
  browse.back();
}

// The library's own copy of the album or artist, which plays lossless on any player. An album
// page needs its artist: from the card or search result that opened it, or the playing track.
const localPlayback = usePlayback();
const local = useLibraryMatch(() => {
  const title = props.data?.name || props.ctx?.name;
  if (!title) return null;
  if (props.type === 'artist') return { artist: title };
  if (props.type !== 'album') return null;
  const artist = props.target ? props.target.artists?.[0] : np.value?.track?.artists?.[0];
  return artist ? { artist, album: title } : null;
});
const localLink = computed(() => {
  const m = local.value;
  if (props.type === 'artist' && m.artistId) {
    const id = m.artistId;
    return { to: { name: 'artist', params: { id } }, exact: true, source: { artistId: id } };
  }
  if (props.type === 'album' && m.albumId) {
    const id = m.albumId;
    return { to: { name: 'album', params: { id } }, exact: !!m.exact, source: { albumId: id } };
  }
  return null;
});
</script>

<template>
  <DetailHeader :label="label" :title="name" tag="h2">
    <template #cover>
      <component
        :is="url ? 'a' : 'div'"
        :href="url || undefined"
        :target="url ? '_blank' : undefined"
        :rel="url ? 'noopener noreferrer' : undefined"
        :aria-label="url ? `Open ${name} in Spotify` : undefined"
        class="block w-40 shrink-0 shadow-2xl sm:w-48"
        :class="isArtist ? 'rounded-full' : 'rounded-lg'"
        data-testid="spotify-cover"
      >
        <CoverArt :src="cover" :rounded="isArtist ? 'rounded-full' : 'rounded-lg'">
          <template #fallback>
            <component
              :is="coverIcon"
              class="h-1/3 w-1/3"
              aria-hidden="true"
              :data-testid="`spotify-cover-icon-${type || 'album'}`"
            />
          </template>
        </CoverArt>
      </component>
    </template>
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
        class="btn-outline"
        data-testid="spotify-detail-resume"
        @click="resume"
      >
        <Play class="h-4 w-4" aria-hidden="true" /> Resume
      </button>
      <button
        v-if="canPlay && ctx && !isPlaying && (!isShow || listed)"
        type="button"
        class="btn-outline"
        data-testid="spotify-detail-play"
        @click="play(ctx.uri)"
      >
        <Play class="h-4 w-4" aria-hidden="true" /> Play
      </button>
      <button
        v-if="keep === 'album' || keep === 'show'"
        type="button"
        class="btn-outline"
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
        class="btn-outline"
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
  </DetailHeader>
</template>
