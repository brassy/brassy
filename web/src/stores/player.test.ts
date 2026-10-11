import { createPinia, setActivePinia } from 'pinia';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vite-plus/test';
import { connected, disconnectedAt } from '@/lib/connection';
import type { Session } from '@/api/types';
import { useDevicesStore } from './devices';
import { usePlayerStore } from './player';

function session(deviceId: string, state: Session['state'], extra: Partial<Session> = {}): Session {
  return {
    deviceId,
    state,
    index: 0,
    positionMs: 0,
    positionAt: 0,
    durationMs: 0,
    volume: 50,
    muted: false,
    shuffle: false,
    repeat: 'off',
    track: null,
    queueLength: 3,
    queueVersion: 1,
    online: true,
    detached: false,
    external: null,
    gapless: false,
    rev: 1,
    ...extra,
  };
}

describe('transferSource', () => {
  beforeEach(() => setActivePinia(createPinia()));

  it("does not offer the WiiM's own UPnP twin as a source", () => {
    const devices = useDevicesStore();
    const player = usePlayerStore();
    const slim = 'slimproto:02:00:00:00:00:01';
    const caps = { gapless: true, volume: true, seek: true, startAt: false };
    devices.setAll([
      {
        id: slim,
        name: 'WiiM',
        driver: 'slimproto',
        online: true,
        lastSeen: 0,
        capabilities: caps,
        settings: { twin: 'uuid:wiim' },
      },
      {
        id: 'uuid:wiim',
        name: 'WiiM',
        driver: 'upnp',
        online: true,
        lastSeen: 0,
        capabilities: caps,
        settings: { twin: slim },
        hidden: true,
      },
    ]);
    devices.select(slim);
    // Its UPnP side reports playing while the Squeezelite side plays.
    player.setAll([session(slim, 'playing'), session('uuid:wiim', 'playing')]);
    expect(player.transferSource(slim)).toBeNull();
    expect(player.transferSource(devices.browserId)).toBe(slim);
  });

  it('never offers to move playback to the device that is already playing', () => {
    const devices = useDevicesStore();
    const player = usePlayerStore();
    devices.select('uuid:wiim');
    player.setAll([
      session('uuid:wiim', 'playing'),
      session(devices.browserId, 'stopped'),
      session('browser:old-tab', 'paused', { online: false }),
    ]);
    expect(player.transferSource('uuid:wiim')).toBeNull();
    expect(player.transferSource(devices.browserId)).toBe('uuid:wiim');
  });

  it('ignores paused sessions of other players', () => {
    const devices = useDevicesStore();
    const player = usePlayerStore();
    devices.select('uuid:wiim');
    player.setAll([
      session('uuid:wiim', 'stopped', { queueLength: 0 }),
      session('browser:old-tab', 'paused', { online: false }),
    ]);
    expect(player.transferSource('uuid:wiim')).toBeNull();
  });

  it('moves what plays elsewhere after the picker was switched to the target', () => {
    const devices = useDevicesStore();
    const player = usePlayerStore();
    devices.select('uuid:wiim');
    player.setAll([
      session('uuid:wiim', 'stopped', { queueLength: 0 }),
      session(devices.browserId, 'playing'),
    ]);
    expect(player.transferSource('uuid:wiim')).toBe(devices.browserId);
  });

  it('can move between two players that are both playing', () => {
    const devices = useDevicesStore();
    const player = usePlayerStore();
    devices.select('uuid:wiim');
    player.setAll([session('uuid:wiim', 'playing'), session(devices.browserId, 'playing')]);
    // From the selected WiiM to the browser, replacing what the browser plays...
    expect(player.transferSource(devices.browserId)).toBe('uuid:wiim');
    // ...and the browser's music onto the WiiM.
    expect(player.transferSource('uuid:wiim')).toBe(devices.browserId);
  });
});

describe('previewTransfer', () => {
  beforeEach(() => setActivePinia(createPinia()));

  it('shows the target loading at the source position until the server reports it', () => {
    const player = usePlayerStore();
    player.setAll([
      session('browser:a', 'paused', { positionMs: 90_000, durationMs: 240_000, volume: 80 }),
      session('uuid:wiim', 'stopped', { index: -1, volume: 30, rev: 7 }),
    ]);
    const restore = player.previewTransfer('browser:a', 'uuid:wiim');
    expect(player.sessions['uuid:wiim']).toMatchObject({
      deviceId: 'uuid:wiim',
      state: 'loading',
      index: 0,
      positionMs: 90_000,
      volume: 30,
    });

    player.set(session('uuid:wiim', 'playing', { positionMs: 91_000, rev: 8 }));
    restore(); // the server has answered, so a late failure must not undo it
    expect(player.sessions['uuid:wiim']?.state).toBe('playing');
  });

  it('restores the target when the move fails', () => {
    const player = usePlayerStore();
    player.setAll([
      session('browser:a', 'playing', { positionMs: 10_000 }),
      session('uuid:wiim', 'stopped', { index: -1, rev: 3 }),
    ]);
    player.previewTransfer('browser:a', 'uuid:wiim')();
    expect(player.sessions['uuid:wiim']).toMatchObject({ state: 'stopped', index: -1 });
  });
});

describe('external playback', () => {
  beforeEach(() => setActivePinia(createPinia()));

  it('shows what another app plays from this server instead of the session', () => {
    const devices = useDevicesStore();
    devices.select('uuid:wiim');
    const player = usePlayerStore();
    const own = { id: 1, title: 'Own' } as Session['track'];
    const other = { id: 2, title: 'Other' } as NonNullable<Session['track']>;
    player.set(
      session('uuid:wiim', 'paused', {
        track: own,
        positionMs: 10_000,
        durationMs: 100_000,
        detached: true,
        external: {
          track: other,
          state: 'paused',
          positionMs: 92_000,
          positionAt: 0,
          durationMs: 200_000,
        },
      }),
    );
    expect(player.track?.title).toBe('Other');
    expect(player.positionMs).toBe(92_000);
    expect(player.durationMs).toBe(200_000);
    expect(player.playing).toBe(false);

    // Taking the player back shows the session again.
    player.set(session('uuid:wiim', 'playing', { track: own, durationMs: 100_000, rev: 2 }));
    expect(player.external).toBeNull();
    expect(player.track?.title).toBe('Own');
    expect(player.durationMs).toBe(100_000);
  });
});

describe('position while disconnected', () => {
  beforeEach(() => setActivePinia(createPinia()));
  afterEach(() => {
    connected.value = false;
    disconnectedAt.value = 0;
    vi.restoreAllMocks();
  });

  it('holds where the connection dropped', () => {
    vi.spyOn(Date, 'now').mockReturnValue(1_000_000);
    const devices = useDevicesStore();
    const player = usePlayerStore();
    devices.select('uuid:wiim');
    // positionAt is rebased to the browser's clock when the session is stored.
    player.setAll([
      session('uuid:wiim', 'playing', { positionMs: 10_000, positionAt: 1, durationMs: 300_000 }),
    ]);
    connected.value = false;
    disconnectedAt.value = Date.now() + 2000; // dropped 2 s after the update
    expect(player.positionMs).toBe(12_000);
  });
});
