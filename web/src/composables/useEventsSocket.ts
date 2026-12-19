import type { QueryClient } from '@tanstack/vue-query';
import { api, reportUnauthorized } from '@/api/client';
import type { Device, Session } from '@/api/types';
import { connected, connectedAt, disconnectedAt } from '@/lib/connection';
import { useAuthStore } from '@/stores/auth';
import { useDevicesStore } from '@/stores/devices';
import { usePlayerStore } from '@/stores/player';
import { useScanStore, type ScanProgress } from '@/stores/scan';
import { useToastsStore } from '@/stores/toasts';
import { desktopPlayerId } from '@/lib/desktop';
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
/** Starts connecting again after stopEventsSocket; set once the socket has been started. */
let resume: (() => void) | null = null;
let stopped = false;
let retry: ReturnType<typeof setTimeout> | undefined;

// A library or annotation change refetches everything but the queue, and the Spotify queries,
// which the local library doesn't affect and which cost Spotify API calls.
export const refetchesOnLibraryChange = (q: { queryKey: readonly unknown[] }) => {
  const key = q.queryKey[0];
  return key !== 'queue' && !(typeof key === 'string' && key.startsWith('spotify-'));
};

function send(msg: unknown) {
  if (socket?.readyState === WebSocket.OPEN) socket.send(JSON.stringify(msg));
}

/**
 * The browser's own player; exists once the socket has been started, and never in the
 * desktop app, which plays through its own Squeezelite player.
 */
export function browserPlayer(): BrowserPlayer | null {
  return player;
}

/** Closes the event stream and stops reconnecting, for example on logout. */
export function stopEventsSocket() {
  stopped = true;
  clearTimeout(retry);
  socket?.close();
}

/**
 * Connects the event stream with exponential-backoff reconnects and fans
 * events out to the stores and the query cache. Call it once someone may use the API; after
 * stopEventsSocket, calling it again reconnects.
 */
export function startEventsSocket(queryClient: QueryClient) {
  if (resume) {
    resume();
    return;
  }
  stopped = false;
  const auth = useAuthStore();
  const devices = useDevicesStore();
  const playerStore = usePlayerStore();
  const scan = useScanStore();
  const toasts = useToastsStore();
  // The version of Brassy this page was loaded from, from the first hello.
  let serverVersion: string | null = null;
  const desktop = desktopPlayerId() !== null;
  if (!desktop) {
    player = new BrowserPlayer((status) => send({ type: 'browser.status', data: status }), {
      next: () => api.next(devices.browserId),
      previous: () => api.previous(devices.browserId),
      seek: (ms) => api.seek(devices.browserId, ms),
    });
  }
  let attempt = 0;

  const handlers: Record<string, (data: never) => void> = {
    hello: (d: { version?: string; devices?: Device[]; sessions?: Session[] }) => {
      if (d.devices) devices.setAll(d.devices);
      if (d.sessions) playerStore.setAll(d.sessions, true);
      // Brassy was restarted with another build: this page still runs the old UI. The
      // desktop app embeds its own UI, which a reload would not replace.
      if (d.version && serverVersion && d.version !== serverVersion) {
        if (desktop) {
          toasts.push(
            'Brassy was updated. Update the desktop app if something stops working.',
            'info',
            15_000,
          );
        } else if (playerStore.sessions[devices.browserId]?.state === 'playing') {
          toasts.push(
            'Brassy was updated. Reload the page to use the new version.',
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
      void queryClient.invalidateQueries({ predicate: refetchesOnLibraryChange }),
    'annotations.changed': () =>
      void queryClient.invalidateQueries({ predicate: refetchesOnLibraryChange }),
    'scan.progress': (p: ScanProgress) => scan.set(p),
    'browser.command': (c: BrowserCommand) => void player?.handle(c),
  };

  function schedule() {
    const delay = Math.min(30000, 500 * 2 ** attempt++) * (0.75 + Math.random() / 2);
    retry = setTimeout(connect, delay);
  }

  function connect() {
    const proto = location.protocol === 'https:' ? 'wss:' : 'ws:';
    const params = new URLSearchParams({ client: clientId() });
    if (!desktop) {
      params.set('player', '1');
      params.set('name', browserName());
    }
    const ws = new WebSocket(`${proto}//${location.host}/api/v1/events?${params}`);
    let opened = false;
    socket = ws;
    ws.onopen = () => {
      opened = true;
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
      if (stopped) return;
      if (opened) {
        schedule();
        return;
      }
      // A refused upgrade (401) looks like any failed connection: ask whether the login ended.
      auth.load().then(
        () => {
          if (stopped) return;
          if (auth.loggedIn) schedule();
          else {
            stopped = true;
            reportUnauthorized();
          }
        },
        () => !stopped && schedule(), // Brassy is unreachable: keep trying
      );
    };
  }
  resume = () => {
    if (!stopped) return;
    stopped = false;
    clearTimeout(retry);
    attempt = 0;
    connect();
  };
  connect();
}
