import { api, ApiError } from '@/api/client';
import type { QueueMode, QueueSource } from '@/api/types';
import { useDevicesStore } from '@/stores/devices';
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

  /**
   * Pauses Spotify when it plays, for a start of musicd from this app. Not awaited: the start
   * doesn't wait for it, and a failure is a toast. Outside the desktop app there is no Spotify.
   */
  function pauseSpotify() {
    const np = spotify.nowPlaying;
    if (!np?.track || !np.playing || np.restricted) return;
    spotify.pause().catch((e) => toasts.push(e instanceof Error ? e.message : String(e), 'error'));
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
        if (play) pauseSpotify();
        const s = await api.enqueue(id, source, mode, play, startIndex);
        if (labels[mode]) toasts.push(labels[mode]);
        return s;
      }),
    toggle: () =>
      run((id) => {
        const st = player.session?.state;
        if (st === 'playing' || st === 'loading') return api.pause(id);
        pauseSpotify();
        return api.play(id);
      }),
    playIndex: (index: number) =>
      run((id) => {
        pauseSpotify();
        return api.play(id, index);
      }),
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
    /** Moves whatever is playing (see transferSource) to target and selects target. */
    transferTo: (target: string) =>
      run(async () => {
        const source = player.transferSource(target);
        if (!source) {
          toasts.push('Nothing is playing that could be moved here.', 'error');
          return;
        }
        // Switch to the target straight away, showing it loading at the current
        // position, rather than the source stopping while the target starts.
        const previous = devices.activeId;
        const restore = player.previewTransfer(source, target);
        devices.select(target);
        try {
          return await api.transfer(source, target);
        } catch (e) {
          restore();
          devices.select(previous);
          throw e;
        }
      }),
  };
}
