import { createPinia, setActivePinia } from 'pinia';
import { nextTick } from 'vue';
import { afterEach, beforeEach, describe, expect, it } from 'vite-plus/test';
import type { Device } from '@/api/types';
import { useDevicesStore } from './devices';

const caps = { gapless: true, volume: true, seek: true, startAt: false };
const wiim = (driver: 'upnp' | 'slimproto', hidden: boolean): Device => ({
  id: driver === 'upnp' ? 'uuid:wiim' : 'slimproto:02:00:00:00:00:01',
  name: 'WiiM Pro Plus',
  driver,
  online: true,
  lastSeen: 0,
  capabilities: caps,
  settings: { twin: driver === 'upnp' ? 'slimproto:02:00:00:00:00:01' : 'uuid:wiim' },
  hidden,
  endpoints: [
    { id: 'uuid:wiim', driver: 'upnp', online: true },
    { id: 'slimproto:02:00:00:00:00:01', driver: 'slimproto', online: true },
  ],
});

describe('devices store', () => {
  beforeEach(() => setActivePinia(createPinia()));

  it('lists a player with a twin once', () => {
    const s = useDevicesStore();
    s.setAll([wiim('upnp', true), wiim('slimproto', false)]);
    expect(s.pickable.map((d) => d.id)).toEqual(['slimproto:02:00:00:00:00:01']);
  });

  it('follows the selection to the twin in use', async () => {
    const s = useDevicesStore();
    s.setAll([wiim('upnp', false), wiim('slimproto', true)]);
    s.select('uuid:wiim');
    await nextTick();
    s.setAll([wiim('upnp', true), wiim('slimproto', false)]);
    await nextTick();
    expect(s.activeId).toBe('slimproto:02:00:00:00:00:01');
  });
});

const desktopId = 'slimproto:02:00:00:00:00:02';
const speaker = (id: string, name: string, driver: Device['driver'] = 'slimproto'): Device => ({
  id,
  name,
  driver,
  online: true,
  lastSeen: 0,
  capabilities: caps,
  settings: {},
});

describe('devices store, local player', () => {
  beforeEach(() => {
    localStorage.clear();
    setActivePinia(createPinia());
  });
  afterEach(() => document.head.querySelector('meta[name="brassy-desktop-player"]')?.remove());

  function desktopMode(id = desktopId) {
    const meta = document.createElement('meta');
    meta.name = 'brassy-desktop-player';
    meta.content = id;
    document.head.append(meta);
  }

  it('is this browser in a browser', () => {
    const s = useDevicesStore();
    s.setAll([speaker(s.browserId, 'Firefox on macOS', 'browser'), speaker(desktopId, 'Mac')]);
    expect(s.localId).toBe(s.browserId);
    expect(s.activeId).toBe(s.browserId);
    expect(s.isLocalActive).toBe(true);
    expect(s.pickable.map((d) => d.id)).toEqual([desktopId]);
    expect(s.nameOf(s.browserId)).toBe('this browser');
  });

  it("is the desktop app's player in the app", () => {
    desktopMode();
    const s = useDevicesStore();
    s.setAll([speaker(desktopId, 'Mac'), speaker('uuid:wiim', 'WiiM Pro Plus', 'upnp')]);
    expect(s.localId).toBe(desktopId);
    expect(s.localLabel).toBe('This computer');
    expect(s.activeId).toBe(desktopId);
    expect(s.isLocalActive).toBe(true);
    expect(s.isBrowserActive).toBe(false);
    expect(s.local?.name).toBe('Mac');
    expect(s.pickable.map((d) => d.id)).toEqual(['uuid:wiim']);
    expect(s.nameOf(desktopId)).toBe('this computer');
    expect(s.nameOf(s.browserId)).toBe('another browser');
  });

  it("selects the app's player before it has connected", () => {
    desktopMode();
    const s = useDevicesStore();
    expect(s.activeId).toBe(desktopId);
    expect(s.active).toBeUndefined();
    expect(s.local).toBeUndefined();
    expect(s.nameOf(desktopId)).toBe('this computer');
  });

  it('keeps a saved selection in the app', () => {
    localStorage.setItem('brassy.activeDevice', 'uuid:wiim');
    desktopMode();
    expect(useDevicesStore().activeId).toBe('uuid:wiim');
  });

  it('ignores a blank meta tag', () => {
    desktopMode('  ');
    const s = useDevicesStore();
    expect(s.localId).toBe(s.browserId);
    expect(s.localLabel).toBe('This browser');
  });
});
