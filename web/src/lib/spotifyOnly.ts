import { ref } from 'vue';
import { desktopPlayerId } from './desktop';

/**
 * Whether the desktop app shows the UI without a Brassy server, for Spotify only. Set once, before
 * the app mounts; a server that answers later reloads the page.
 */
export const spotifyOnly = ref(false);

/** The routes that work without a server; every other one goes to Spotify. */
export const spotifyOnlyRoutes: readonly string[] = ['spotify', 'queue', 'search', 'settings'];

/** Where the app's own page to connect to a server is. */
export const connectPage = '/desktop/connect';

// Status checks, then retries and how many before the connect page takes over.
const pollEvery = 2_000;
const retryEvery = 15_000;
const maxTries = 5;

interface DesktopStatus {
  state: 'searching' | 'failed' | 'connected';
  spotifyOnly?: boolean;
}

async function desktopStatus(): Promise<DesktopStatus | null> {
  try {
    const r = await fetch('/desktop/status', { cache: 'no-store' });
    return r.ok ? ((await r.json()) as DesktopStatus) : null;
  } catch {
    return null;
  }
}

/**
 * Reads the mode from the desktop app, and while in it, looks for the server until it answers or
 * maxTries attempts have failed.
 */
export async function loadSpotifyOnly() {
  if (!desktopPlayerId()) return;
  const s = await desktopStatus();
  spotifyOnly.value = !!s?.spotifyOnly && s.state !== 'connected';
  if (spotifyOnly.value) watchServer();
}

function watchServer() {
  let lastTry = Date.now();
  let tries = 0;
  const timer = setInterval(async () => {
    const s = await desktopStatus();
    if (s?.state === 'connected') return window.location.reload();
    if (s?.state !== 'failed') return;
    if (tries >= maxTries) return clearInterval(timer);
    if (Date.now() - lastTry >= retryEvery) {
      lastTry = Date.now();
      tries++;
      // An empty request tries the saved server; a 409 means an attempt is already running.
      await fetch('/desktop/connect', {
        method: 'POST',
        headers: { 'Content-Type': 'application/json' },
        body: '{}',
      }).catch(() => undefined);
    }
  }, pollEvery);
}
