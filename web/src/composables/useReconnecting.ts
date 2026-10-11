import { computed } from 'vue';
import { connected, connectedAt } from '@/lib/connection';
import { useDevicesStore } from '@/stores/devices';
import { usePlayerStore } from '@/stores/player';

// How long after musicd comes back a player that is still offline counts as reconnecting
// (a Squeezelite player reconnects a second or two after musicd restarts).
const reconnectGrace = 15_000;

/**
 * Whether playback controls should wait: the event stream is down (musicd restarting),
 * or the selected player has not reconnected since it came back.
 */
export function useReconnecting() {
  const player = usePlayerStore();
  const devices = useDevicesStore();
  return computed(() => {
    const s = player.session;
    return (
      !connected.value ||
      (!!s &&
        !s.online &&
        !devices.isBrowserActive &&
        player.now - connectedAt.value < reconnectGrace)
    );
  });
}
