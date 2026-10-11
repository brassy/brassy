import { createPinia, setActivePinia } from 'pinia';
import { nextTick } from 'vue';
import { beforeEach, describe, expect, it } from 'vite-plus/test';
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
