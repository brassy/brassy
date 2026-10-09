import { createPinia, setActivePinia } from 'pinia';
import { beforeEach, describe, expect, it } from 'vite-plus/test';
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
    gapless: false,
    rev: 1,
    ...extra,
  };
}

describe('transferSource', () => {
  beforeEach(() => setActivePinia(createPinia()));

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
