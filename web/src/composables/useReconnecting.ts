import { computed } from 'vue';
import { connected, connectedAt } from '@/lib/connection';
import { spotifyOnly } from '@/lib/spotifyOnly';
import { useDevicesStore } from '@/stores/devices';
import { usePlayerStore } from '@/stores/player';

// How long after Brassy comes back a player that is still offline counts as reconnecting
// (a Squeezelite player reconnects a second or two after Brassy restarts).
const reconnectGrace = 15_000;

/**
 * Whether playback controls should wait: the event stream is down (Brassy restarting),
 * or the selected player has not reconnected since it came back.
 */
export function useReconnecting() {
  const player = usePlayerStore();
  const devices = useDevicesStore();
  return computed(() => {
    if (spotifyOnly.value) return false;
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
