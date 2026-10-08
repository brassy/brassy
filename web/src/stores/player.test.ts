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
