import type { QueryClient } from '@tanstack/vue-query';
import type { Device, Session } from '@/api/types';
import { connected, connectedAt, disconnectedAt } from '@/lib/connection';
import { useDevicesStore } from '@/stores/devices';
import { usePlayerStore } from '@/stores/player';
import { useScanStore, type ScanProgress } from '@/stores/scan';
import { useToastsStore } from '@/stores/toasts';
import { browserName, clientId } from '@/lib/storage';
import { BrowserPlayer, type BrowserCommand } from './useBrowserPlayer';

interface ServerEvent {
  type: string;
  data: unknown;
  ts: number;
}

export { connected, connectedAt, disconnectedAt } from '@/lib/connection';
let socket: WebSocket | null = null;
let player: BrowserPlayer | null = null;

function send(msg: unknown) {
  if (socket?.readyState === WebSocket.OPEN) socket.send(JSON.stringify(msg));
}

/** The browser's own player; exists once the socket has been started. */
export function browserPlayer(): BrowserPlayer | null {
  return player;
}

/**
 * Connects the event stream with exponential-backoff reconnects and fans
 * events out to the stores and the query cache. Call once at start-up.
 */
export function startEventsSocket(queryClient: QueryClient) {
  const devices = useDevicesStore();
  const playerStore = usePlayerStore();
  const scan = useScanStore();
  const toasts = useToastsStore();
  // The version of musicd this page was loaded from, from the first hello.
  let serverVersion: string | null = null;
  player = new BrowserPlayer((status) => send({ type: 'browser.status', data: status }));
  let attempt = 0;

  const handlers: Record<string, (data: never) => void> = {
    hello: (d: { version?: string; devices?: Device[]; sessions?: Session[] }) => {
      if (d.devices) devices.setAll(d.devices);
      if (d.sessions) playerStore.setAll(d.sessions, true);
      // musicd was restarted with another build: this page still runs the old UI.
      if (d.version && serverVersion && d.version !== serverVersion) {
        if (playerStore.sessions[devices.browserId]?.state === 'playing') {
          toasts.push(
            'musicd was updated. Reload the page to use the new version.',
            'info',
            15_000,
          );
        } else {
          location.reload();
          return;
        }
      }
      serverVersion = d.version ?? serverVersion;
    },
    'device.online': (d: Device) => devices.upsert(d),
    'device.updated': (d: Device) => devices.upsert(d),
    'device.offline': (d: Device) => devices.upsert({ ...d, online: false }),
    'player.state': (s: Session) => playerStore.set(s),
    'queue.changed': (d: { deviceId: string }) =>
      void queryClient.invalidateQueries({ queryKey: ['queue', d.deviceId] }),
    'library.changed': () =>
      void queryClient.invalidateQueries({ predicate: (q) => q.queryKey[0] !== 'queue' }),
    'annotations.changed': () =>
      void queryClient.invalidateQueries({ predicate: (q) => q.queryKey[0] !== 'queue' }),
    'scan.progress': (p: ScanProgress) => scan.set(p),
    'browser.command': (c: BrowserCommand) => void player?.handle(c),
  };

  function connect() {
    const proto = location.protocol === 'https:' ? 'wss:' : 'ws:';
    const params = new URLSearchParams({ client: clientId(), player: '1', name: browserName() });
    const ws = new WebSocket(`${proto}//${location.host}/api/v1/events?${params}`);
    socket = ws;
    ws.onopen = () => {
      attempt = 0;
      connected.value = true;
      connectedAt.value = Date.now();
    };
    ws.onmessage = (msg) => {
      let ev: ServerEvent;
      try {
        ev = JSON.parse(msg.data as string);
      } catch {
        return;
      }
      handlers[ev.type]?.(ev.data as never);
    };
    ws.onclose = () => {
      if (connected.value) disconnectedAt.value = Date.now();
      connected.value = false;
      socket = null;
      const delay = Math.min(30000, 500 * 2 ** attempt++) * (0.75 + Math.random() / 2);
      setTimeout(connect, delay);
    };
  }
  connect();
}
