import { useQuery, useQueryClient } from '@tanstack/vue-query';
import { api, ApiError } from '@/api/client';
import type { Playlist, QueueSource } from '@/api/types';
import { useToastsStore } from '@/stores/toasts';

/** Playlist queries and changes, keeping cached playlist data up to date. */
export function usePlaylists() {
  const qc = useQueryClient();
  const toasts = useToastsStore();
  const list = useQuery({ queryKey: ['playlists'], queryFn: api.playlists });

  function stored(p: Playlist) {
    qc.setQueryData(['playlist', p.id], p);
    void qc.invalidateQueries({ queryKey: ['playlists'] });
    return p;
  }

  async function run<T>(fn: () => Promise<T>, done?: (v: T) => string): Promise<T | undefined> {
    try {
      const v = await fn();
      if (done) toasts.push(done(v));
      return v;
    } catch (e) {
      toasts.push(e instanceof ApiError || e instanceof Error ? e.message : String(e), 'error');
      return undefined;
    }
  }

  return {
    list,
    create: (name: string, source?: QueueSource) =>
      run(
        async () => stored(await api.createPlaylist(name, source)),
        (p) => (p.trackCount ? `Added to new playlist “${p.name}”` : `Created “${p.name}”`),
      ),
    add: (id: number, source: QueueSource) =>
      run(
        async () => stored(await api.addToPlaylist(id, source)),
        (p) => `Added to “${p.name}”`,
      ),
    rename: (id: number, name: string) =>
      run(async () => stored(await api.renamePlaylist(id, name))),
    move: (id: number, from: number, to: number) =>
      run(async () => stored(await api.moveInPlaylist(id, from, to))),
    remove: (id: number, positions: number[]) =>
      run(async () => stored(await api.removeFromPlaylist(id, positions))),
    destroy: (id: number, name: string) =>
      run(
        async () => {
          await api.deletePlaylist(id);
          qc.removeQueries({ queryKey: ['playlist', id] });
          await qc.invalidateQueries({ queryKey: ['playlists'] });
          return true;
        },
        () => `Deleted “${name}”`,
      ),
  };
}
