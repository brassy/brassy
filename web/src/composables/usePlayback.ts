import { api, ApiError } from '@/api/client';
import type { QueueMode, QueueSource } from '@/api/types';
import { useDevicesStore } from '@/stores/devices';
import { useSourceStore } from '@/stores/nowPlayingSource';
import { usePlayerStore } from '@/stores/player';
import { useSpotifyStore } from '@/stores/spotify';
import { useToastsStore } from '@/stores/toasts';

const messages: Record<string, string> = {
  offline: 'The selected player is offline.',
  empty_queue: 'The queue is empty.',
};

/** Playback actions aimed at the active device. */
export function usePlayback() {
  const devices = useDevicesStore();
  const player = usePlayerStore();
  const toasts = useToastsStore();
  const spotify = useSpotifyStore();
  const source = useSourceStore();

  /**
   * Pauses Spotify when it plays, for a start of musicd from this app. Not awaited, and a
   * failure is a toast. Outside the desktop app there is no Spotify.
   */
  function pauseSpotify() {
    const np = spotify.nowPlaying;
    if (!np?.track || !np.playing || np.restricted) return;
    spotify.pause().catch((e) => toasts.push(e instanceof Error ? e.message : String(e), 'error'));
  }

  /**
   * A player's name starting a sentence. nameOf lower-cases the local label and the other
   * browsers' for mid-sentence use; a network player keeps the name its owner gave it.
   */
  function playerName(id: string) {
    const name = devices.nameOf(id);
    if (id !== devices.localId && !id.startsWith('browser:')) return name;
    return name.charAt(0).toUpperCase() + name.slice(1);
  }

  /**
   * Runs a start of musicd on player id. Once it succeeded, Spotify pauses and the bar shows
   * musicd, even if it played already; a failed start leaves both as they were. A start that
   * takes the bar from Spotify says which player it went to, unless announce is false.
   */
  async function start<T>(
    id: string,
    f: () => Promise<T>,
    { announce = true }: { announce?: boolean } = {},
  ): Promise<T> {
    const fromSpotify = source.kind === 'spotify';
    const res = await f();
    if (announce && fromSpotify) toasts.push(`Playing on ${playerName(id)}`);
    pauseSpotify();
    source.select('musicd');
    return res;
  }

  async function run(fn: (id: string) => Promise<unknown>) {
    try {
      const res = await fn(devices.activeId);
      if (res && typeof res === 'object' && 'deviceId' in res) player.set(res as never);
    } catch (e) {
      const msg = e instanceof ApiError ? (messages[e.code] ?? e.message) : String(e);
      toasts.push(msg, 'error');
    }
  }

  const labels: Record<QueueMode, string> = {
    replace: '',
    next: 'Playing next',
    append: 'Added to queue',
  };

  return {
    enqueue: (
      source: QueueSource,
      mode: QueueMode = 'replace',
      play = mode === 'replace',
      startIndex?: number,
    ) =>
      run(async (id) => {
        const go = () => api.enqueue(id, source, mode, play, startIndex);
        const s = await (play ? start(id, go) : go());
        if (labels[mode]) toasts.push(labels[mode]);
        return s;
      }),
    toggle: () =>
      run((id) => {
        const st = player.session?.state;
        if (st === 'playing' || st === 'loading') return api.pause(id);
        return start(id, () => api.play(id));
      }),
    playIndex: (index: number) => run((id) => start(id, () => api.play(id, index))),
    pause: () => run((id) => api.pause(id)),
    next: () => run((id) => api.next(id)),
    previous: () => run((id) => api.previous(id)),
    stop: () => run((id) => api.stop(id)),
    seek: (ms: number) => run((id) => api.seek(id, ms)),
    setVolume: (v: number) => run((id) => api.setVolume(id, v)),
    toggleMute: () => run((id) => api.setMuted(id, !player.session?.muted)),
    toggleShuffle: () => run((id) => api.setMode(id, { shuffle: !player.session?.shuffle })),
    cycleRepeat: () =>
      run((id) => {
        const order = ['off', 'all', 'one'] as const;
        const cur = player.session?.repeat ?? 'off';
        return api.setMode(id, { repeat: order[(order.indexOf(cur) + 1) % order.length] });
      }),
    /**
     * Moves whatever is playing (see transferSource) to target and selects target. The target
     * starts playing, even from a paused queue, so this is a start of musicd like any other.
     */
    transferTo: (target: string) =>
      run(async () => {
        const from = player.transferSource(target);
        if (!from) {
          toasts.push('Nothing is playing that could be moved here.', 'error');
          return;
        }
        // Switch to the target straight away, showing it loading at the current
        // position, rather than the source stopping while the target starts.
        const previous = devices.activeId;
        // The preview shows musicd loading, which takes the bar; a failed move gives it back.
        const shown = source.kind;
        const restore = player.previewTransfer(from, target);
        devices.select(target);
        try {
          return await start(target, () => api.transfer(from, target), { announce: false });
        } catch (e) {
          restore();
          devices.select(previous);
          source.select(shown);
          throw e;
        }
      }),
  };
}
