import { computed, inject, ref } from 'vue';
import { routerKey } from 'vue-router';
import type {
  SpotifyAlbumSummary,
  SpotifyArtistSummary,
  SpotifyBrowseTarget,
  SpotifyTrack,
} from '@/api/types';
import { useSpotifySearch } from '@/composables/useSpotifySearch';

// The albums and artists opened on the Spotify page, the last shown; Back pops one. Shared so that
// a name in a search result, the queue or the now-playing track opens the same page.
const opened = ref<SpotifyBrowseTarget[]>([]);

export function useSpotifyBrowse() {
  const current = computed(() => opened.value.at(-1));
  // A name outside the Spotify page, such as the player bar's, shows what it opens there.
  const router = inject(routerKey, null);
  const search = useSpotifySearch();
  const open = (t: SpotifyBrowseTarget) => {
    opened.value.push(t);
    search.show();
    if (router && router.currentRoute.value.name !== 'spotify')
      void router.push({ name: 'spotify' });
  };
  return {
    current,
    open,
    back: () => opened.value.pop(),
    clear: () => (opened.value = []),
    openAlbum: (a: SpotifyAlbumSummary) =>
      open({
        type: 'album',
        uri: a.uri,
        name: a.name,
        coverUrl: a.coverUrl,
        artists: a.artists ?? [],
        artistUris: a.artistUris ?? [],
      }),
    /** Opens a playlist or Liked Songs, whose tracks come from the same route as an album's. */
    openContext: (uri: string, type: 'playlist' | 'collection', name: string, coverUrl: string) =>
      open({ type, uri, name, coverUrl }),
    openArtist: (a: SpotifyArtistSummary) =>
      open({ type: 'artist', uri: a.uri, name: a.name, coverUrl: a.coverUrl }),
    /** Opens the album a track is on; false when Spotify gave the track no album. */
    openTrackAlbum: (t: SpotifyTrack) => {
      if (!t.albumUri) return false;
      open({
        type: 'album',
        uri: t.albumUri,
        name: t.album,
        coverUrl: t.coverUrl,
        artists: t.artists ?? [],
        artistUris: t.artistUris ?? [],
      });
      return true;
    },
    openArtistByUri: (uri: string, name: string) =>
      open({ type: 'artist', uri, name, coverUrl: '' }),
  };
}
