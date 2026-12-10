import { Globe, Laptop, MonitorSpeaker, Radio, Smartphone, Speaker } from '@lucide/vue';
import type { Device } from '@/api/types';
import { describe, expect, it } from 'vite-plus/test';
import { deviceIcon, spotifyDeviceIcon, spotifyDeviceName, spotifyDeviceTitle } from './deviceIcon';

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

describe('spotifyDeviceName', () => {
  const id = '0123456789abcdef0123456789abcdef01234567';

  it('labels a bare id by the device type', () => {
    expect(spotifyDeviceName(id, 'AVR')).toBe('Receiver');
    expect(spotifyDeviceName(id, 'smartphone')).toBe('Phone');
    expect(spotifyDeviceName(id, 'CastAudio')).toBe('Cast device');
  });

  it('counts upper-case hex as an id', () => {
    expect(spotifyDeviceName(id.toUpperCase(), 'Speaker')).toBe('Speaker');
  });

  it('calls an id of an unknown or missing type a Spotify device', () => {
    expect(spotifyDeviceName(id, 'Toaster')).toBe('Spotify device');
    expect(spotifyDeviceName(id, '')).toBe('Spotify device');
    expect(spotifyDeviceName(id, undefined)).toBe('Spotify device');
  });

  it('leaves any other name alone', () => {
    expect(spotifyDeviceName(id.slice(0, 31), 'AVR')).toBe(id.slice(0, 31));
    expect(spotifyDeviceName('Kitchen', 'AVR')).toBe('Kitchen');
    expect(spotifyDeviceName('abc-123', 'AVR')).toBe('abc-123');
    expect(spotifyDeviceName('', 'AVR')).toBe('');
  });

  it('gives the raw id as the tooltip only when it is replaced', () => {
    expect(spotifyDeviceTitle(id)).toBe(id);
    expect(spotifyDeviceTitle('Kitchen')).toBeUndefined();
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
