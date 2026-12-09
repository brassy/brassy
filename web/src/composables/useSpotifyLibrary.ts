import { useQuery, useQueryClient } from '@tanstack/vue-query';
import { computed, type Ref } from 'vue';
import { api } from '@/api/client';
import type { SpotifyContext, SpotifyPlaylistRef } from '@/api/types';
import { contextType, contextUri, useSpotifyStore } from '@/stores/spotify';
import { useToastsStore } from '@/stores/toasts';

/**
 * The URI the library calls take for an opened item: a Soloist artist list stands for the artist,
 * and a legacy "spotify:user:<id>:playlist:<id>" for the playlist.
 */
export function libraryUri(uri: string): string {
  const parts = contextUri(uri).split(':');
  if (parts.length === 5 && parts[1] === 'user' && parts[3] === 'playlist') {
    return `spotify:playlist:${parts[4]}`;
  }
  return parts.join(':');
}

/**
 * Whether the account keeps the item (an album it saved, an artist or playlist it follows): one
 * call when uri is not empty, undefined until it answers or when it fails.
 */
export function useLibraryState(uri: Ref<string>) {
  return useQuery({
    queryKey: computed(() => ['spotify-library', uri.value]),
    queryFn: async () => !!(await api.spotifyLibraryContains([uri.value])).saved[0],
    enabled: computed(() => !!uri.value),
    staleTime: 5 * 60_000,
  });
}

const kept = {
  album: { on: 'Album saved', off: 'Album removed from library' },
  show: { on: 'Show saved', off: 'Show removed from library' },
  artist: { on: 'Following', off: 'Unfollowed' },
  playlist: { on: 'Following', off: 'Unfollowed' },
} as const;

/**
 * Changes what the connected Spotify account keeps: its queue, its Liked Songs and its
 * playlists. Each change toasts its outcome, and on success refreshes the views that show it; a
 * failure toasts the error text and changes nothing.
 */
export function useSpotifyLibrary() {
  const queryClient = useQueryClient();
  const toasts = useToastsStore();
  const spotify = useSpotifyStore();

  async function run(fn: () => Promise<void>, done: string, refresh: () => void) {
    try {
      await fn();
    } catch (e) {
      toasts.push(e instanceof Error ? e.message : String(e), 'error');
      return false;
    }
    toasts.push(done);
    refresh();
    return true;
  }

  /** Liked Songs is keyed by the URI as opened, which carries the account's id: match its kind. */
  const refreshLikedSongs = () =>
    void queryClient.invalidateQueries({
      predicate: (q) =>
        q.queryKey[0] === 'spotify-context' && contextType(String(q.queryKey[1])) === 'collection',
    });

  /**
   * Refreshes the list of playlists (its track counts) and the opened playlist uri, resolving once
   * the opened playlist is fetched again.
   */
  const refreshPlaylist = (uri: string) => {
    void queryClient.invalidateQueries({ queryKey: ['spotify-playlists'] });
    return queryClient.invalidateQueries({
      predicate: (q) =>
        q.queryKey[0] === 'spotify-context' && libraryUri(String(q.queryKey[1])) === uri,
    });
  };
  const addToPlaylist = (playlist: SpotifyPlaylistRef, uri: string) => {
    const canonical = libraryUri(playlist.uri);
    return run(
      () => api.spotifyAddToPlaylist(canonical.split(':')[2] ?? '', [uri]),
      `Added to ${playlist.name}`,
      () => void refreshPlaylist(canonical),
    );
  };

  const fail = (e: unknown) => toasts.push(e instanceof Error ? e.message : String(e), 'error');

  /**
   * Edits the items of the owned playlist opened as contextKey (the URI its context query is keyed
   * by) at the version that query holds, keeping the version Spotify answers for the next edit.
   * Either way the list is fetched again, and the edit resolves once it is. A failure, which may
   * be a version gone stale, puts undo back and toasts the error.
   */
  async function editItems(
    contextKey: string,
    edit: (id: string, snapshotId?: string) => Promise<{ snapshotId: string } | undefined>,
    undo?: SpotifyContext,
  ) {
    const key = ['spotify-context', contextKey];
    const canonical = libraryUri(contextKey);
    const snapshotId = queryClient.getQueryData<SpotifyContext>(key)?.snapshotId;
    try {
      const r = await edit(canonical.split(':')[2] ?? '', snapshotId || undefined);
      if (r?.snapshotId) {
        queryClient.setQueryData<SpotifyContext>(
          key,
          (d) => d && { ...d, snapshotId: r.snapshotId },
        );
      }
    } catch (e) {
      if (undo) queryClient.setQueryData(key, undo);
      fail(e);
      await refreshPlaylist(canonical);
      return false;
    }
    await refreshPlaylist(canonical);
    return true;
  }

  return {
    /**
     * Removes the track or episode uri from the owned playlist opened as contextKey; false,
     * toasted, on failure. The toast waits for the list fetched again, and says so when that list
     * still holds uri: whether Spotify removes every copy is to verify. With no list back (a failed
     * or skipped refetch) it goes by Spotify's answer alone.
     */
    removeFromPlaylist: async (contextKey: string, uri: string, name: string) => {
      const key = ['spotify-context', contextKey];
      const copies = () =>
        (queryClient.getQueryData<SpotifyContext>(key)?.tracks ?? []).filter(
          (t) => (t.linkedFrom || t.uri) === uri,
        ).length;
      const before = copies();
      const ok = await editItems(contextKey, (id, snapshotId) =>
        api.spotifyRemoveFromPlaylist(id, [uri], snapshotId),
      );
      if (!ok) return false;
      // A failed refetch leaves the query in error, one not run (no page shows it) invalidated.
      const state = queryClient.getQueryState(key);
      const back = state?.status === 'success' && !state.isInvalidated;
      const left = back ? copies() : 0;
      if (!left) toasts.push(`Removed from ${name}`);
      else if (left < before)
        toasts.push(`Removed ${before - left} of ${before} copies from ${name}`);
      else toasts.push(`Spotify took the removal, but ${name} still lists the track`);
      return true;
    },
    /**
     * Moves the item at position from of the owned playlist opened as contextKey to position to,
     * shown at once and put back, with the error toasted, when Spotify refuses.
     */
    movePlaylistItem: (contextKey: string, from: number, to: number) => {
      const key = ['spotify-context', contextKey];
      const before = queryClient.getQueryData<SpotifyContext>(key);
      const tracks = [...(before?.tracks ?? [])];
      if (!before || from === to || !tracks[from] || !tracks[to]) return Promise.resolve(false);
      tracks.splice(to, 0, ...tracks.splice(from, 1));
      queryClient.setQueryData<SpotifyContext>(key, { ...before, tracks });
      // Spotify counts insert_before in the order before the move: below its row, past the target.
      const insertBefore = to > from ? to + 1 : to;
      return editItems(
        contextKey,
        (id, snapshotId) =>
          api.spotifyReorderPlaylist(id, { rangeStart: from, insertBefore, snapshotId }),
        before,
      );
    },
    /**
     * Changes the name, description or visibility of the owned playlist uri, then its cover (base64
     * JPEG) when given, with one toast for both. A failed details call is toasted; a failed cover is
     * not (the caller shows it), and textSaved tells whether the details went through before it.
     */
    updatePlaylist: async (
      uri: string,
      changes: { name?: string; description?: string; public?: boolean },
      cover?: string,
    ): Promise<{ ok: boolean; textSaved: boolean; coverError?: string }> => {
      const canonical = libraryUri(uri);
      const id = canonical.split(':')[2] ?? '';
      const hasText = Object.keys(changes).length > 0;
      if (hasText) {
        try {
          await api.spotifyUpdatePlaylist(id, changes);
        } catch (e) {
          toasts.push(e instanceof Error ? e.message : String(e), 'error');
          return { ok: false, textSaved: false };
        }
        void refreshPlaylist(canonical);
      }
      if (cover) {
        try {
          await api.spotifySetPlaylistCover(id, cover);
        } catch (e) {
          return {
            ok: false,
            textSaved: hasText,
            coverError: e instanceof Error ? e.message : String(e),
          };
        }
        void refreshPlaylist(canonical);
      }
      toasts.push(
        cover
          ? 'Playlist updated. Spotify can take a moment to show the cover.'
          : 'Playlist updated',
      );
      return { ok: true, textSaved: hasText };
    },
    /** Removes the owned playlist uri from the account's library, which is how Spotify deletes it. */
    deletePlaylist: (uri: string) => {
      const canonical = libraryUri(uri);
      return run(
        () => api.spotifyLibraryRemove([canonical]),
        'Playlist deleted',
        () => {
          void queryClient.invalidateQueries({ queryKey: ['spotify-playlists'] });
          void queryClient.invalidateQueries({ queryKey: ['spotify-recent'] });
          void queryClient.invalidateQueries({ queryKey: ['spotify-library', canonical] });
          // Dropped, not refetched: the playlist is gone, and a cached copy would reopen it.
          queryClient.removeQueries({
            predicate: (q) =>
              q.queryKey[0] === 'spotify-context' &&
              libraryUri(String(q.queryKey[1])) === canonical,
          });
        },
      );
    },
    /** Adds the track or episode uri to the end of the playlist. */
    addToPlaylist,
    /**
     * Makes a private playlist named name and adds the track or episode uri to it. made is the
     * playlist when it was made, also when the add then failed (the toast says so).
     */
    createPlaylistWith: async (
      name: string,
      uri: string,
    ): Promise<{ added: boolean; made?: SpotifyPlaylistRef }> => {
      let made: SpotifyPlaylistRef;
      try {
        made = await api.spotifyCreatePlaylist(name);
      } catch (e) {
        toasts.push(e instanceof Error ? e.message : String(e), 'error');
        return { added: false };
      }
      let added = true;
      try {
        await api.spotifyAddToPlaylist(libraryUri(made.uri).split(':')[2] ?? '', [uri]);
      } catch (e) {
        const why = e instanceof Error ? e.message : String(e);
        toasts.push(`Created ${made.name}, but adding to it failed: ${why}`, 'error');
        added = false;
      }
      // After the add, so the list shows the new playlist with its track.
      void queryClient.invalidateQueries({ queryKey: ['spotify-playlists'] });
      if (added) toasts.push(`Added to ${made.name}`);
      return { added, made };
    },
    /** Whether the track is in Liked Songs, asked of Spotify now; null, toasted, when it fails. */
    isSaved: (uri: string) =>
      queryClient
        .fetchQuery({
          queryKey: ['spotify-library', uri],
          queryFn: async () => !!(await api.spotifyLibraryContains([uri])).saved[0],
          staleTime: 0,
        })
        .catch((e: unknown) => {
          toasts.push(e instanceof Error ? e.message : String(e), 'error');
          return null;
        }),
    addToQueue: (uri: string) =>
      run(
        () => spotify.addToQueue(uri),
        'Added to queue',
        () => void queryClient.invalidateQueries({ queryKey: ['spotify-queue'] }),
      ),
    /**
     * Saves or removes an album or show, follows or unfollows an artist or playlist, shown at once and put
     * back, with the error toasted, when Spotify refuses.
     */
    setItemSaved: async (uri: string, kind: keyof typeof kept, saved: boolean) => {
      const key = ['spotify-library', uri];
      queryClient.setQueryData(key, saved);
      const ok = await run(
        () => (saved ? api.spotifyLibrarySave([uri]) : api.spotifyLibraryRemove([uri])),
        saved ? kept[kind].on : kept[kind].off,
        () => {
          const keys = {
            album: ['spotify-saved-albums'],
            show: ['spotify-saved-shows'],
            artist: ['spotify-followed-artists'],
            playlist: ['spotify-playlists'],
          };
          void queryClient.invalidateQueries({ queryKey: keys[kind] });
        },
      );
      if (!ok) queryClient.setQueryData(key, !saved);
      return ok;
    },
    setTrackSaved: (uri: string, saved: boolean) =>
      run(
        () => (saved ? api.spotifyLibrarySave([uri]) : api.spotifyLibraryRemove([uri])),
        saved ? 'Saved to Liked Songs' : 'Removed from Liked Songs',
        () => {
          refreshLikedSongs();
          void queryClient.invalidateQueries({ queryKey: ['spotify-library', uri] });
        },
      ),
  };
}
