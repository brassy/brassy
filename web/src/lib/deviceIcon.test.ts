import { Globe, Laptop, MonitorSpeaker, Radio, Smartphone, Speaker } from '@lucide/vue';
import type { Device } from '@/api/types';
import { describe, expect, it } from 'vite-plus/test';
import { deviceIcon, spotifyDeviceIcon } from './deviceIcon';

describe('spotifyDeviceIcon', () => {
  it('maps Spotify device types, whatever their case', () => {
    expect(spotifyDeviceIcon('Smartphone')).toBe(Smartphone);
    expect(spotifyDeviceIcon('AVR')).toBe(Radio);
    expect(spotifyDeviceIcon('speaker')).toBe(Speaker);
    expect(spotifyDeviceIcon('Computer')).toBe(Laptop);
  });

  it('falls back to a generic icon', () => {
    expect(spotifyDeviceIcon('')).toBe(MonitorSpeaker);
    expect(spotifyDeviceIcon('Toaster')).toBe(MonitorSpeaker);
    expect(spotifyDeviceIcon(undefined)).toBe(MonitorSpeaker);
  });
});

describe('deviceIcon', () => {
  const dev = (
    name: string,
    model = '',
    manufacturer = '',
    driver: Device['driver'] = 'slimproto',
  ) => ({
    name,
    model,
    manufacturer,
    driver,
  });

  it('guesses the kind from the name, model and manufacturer', () => {
    expect(deviceIcon(dev('Living room', 'WiiM Player', 'squeezelite'))).toBe(Radio);
    expect(deviceIcon(dev('Office', 'macbook', 'squeezelite'))).toBe(Laptop);
    expect(deviceIcon(dev('Kitchen', 'One', 'Sonos, Inc.', 'upnp'))).toBe(Speaker);
  });

  it('shows a browser tab as a browser', () => {
    expect(deviceIcon(dev('Chrome', 'HTML5 audio', '', 'browser'))).toBe(Globe);
  });

  it('matches whole words only and falls back to a generic icon', () => {
    expect(deviceIcon(dev('Machine room', 'Squeezebox player'))).toBe(MonitorSpeaker);
  });
});
