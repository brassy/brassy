import {
  Car,
  Cast,
  Gamepad2,
  Globe,
  Laptop,
  MonitorSpeaker,
  Radio,
  Smartphone,
  Speaker,
  Tablet,
  Tv,
  Usb,
  type LucideIcon,
} from '@lucide/vue';
import type { Device } from '@/api/types';

// Spotify's Connect device types, lowercased: the Web API sends them as "Computer", "AVR", ….
// Brassy's own players are sorted into the same kinds, so a player shows one icon on both lists.
const icons: Record<string, LucideIcon> = {
  computer: Laptop,
  smartphone: Smartphone,
  tablet: Tablet,
  speaker: Speaker,
  avr: Radio,
  tv: Tv,
  stb: Tv,
  castvideo: Cast,
  castaudio: Cast,
  audiodongle: Usb,
  gameconsole: Gamepad2,
  automobile: Car,
};

/** The icon for a Spotify Connect device type; an unknown or missing type gets a generic one. */
export function spotifyDeviceIcon(type: string | undefined): LucideIcon {
  return icons[(type ?? '').toLowerCase()] ?? MonitorSpeaker;
}

// What a device with no usable name is called, by Spotify type (lowercased, as above).
const typeLabels: Record<string, string> = {
  computer: 'Computer',
  smartphone: 'Phone',
  tablet: 'Tablet',
  speaker: 'Speaker',
  avr: 'Receiver',
  tv: 'TV',
  stb: 'Set-top box',
  castvideo: 'Cast device',
  castaudio: 'Cast device',
  audiodongle: 'Audio adapter',
  gameconsole: 'Game console',
  automobile: 'Car',
};

// Spotify's Web API sometimes sends a Connect device's id where its name should be: a long run of
// hex digits, which no person picks as a name.
const idName = /^[0-9a-f]{32,}$/i;

/**
 * The name to show for a Spotify device: its own, or, when that is still a bare id, a label from
 * its type ("Receiver"), or "Spotify device" for an unknown one.
 */
export function spotifyDeviceName(name: string, type: string | undefined): string {
  if (!idName.test(name)) return name;
  return typeLabels[(type ?? '').toLowerCase()] ?? 'Spotify device';
}

/** The tooltip for a shown Spotify device name: the raw id when a label stands in for it. */
export function spotifyDeviceTitle(name: string): string | undefined {
  return idName.test(name) ? name : undefined;
}

// UPnP and Slimproto say no device kind, so it's guessed from the words in the player's name,
// model and manufacturer; the first kind with a match wins.
const kinds: [string, RegExp][] = [
  [
    'avr',
    /\b(wiim|bluesound|node|arylic|denon|marantz|yamaha|onkyo|pioneer|cambridge|naim|receiver|avr|streamer)\b/,
  ],
  ['tv', /\b(tv|bravia|shield)\b/],
  ['tablet', /\b(ipad|tablet)\b/],
  ['smartphone', /\b(iphone|android|phone|pixel)\b/],
  ['computer', /\b(mac|macbook|imac|mac ?mini|laptop|pc|desktop|computer)\b/],
  ['speaker', /\b(sonos|speaker|homepod|soundbar|echo)\b/],
];

/** The icon for one of Brassy's players: a browser tab, or a kind guessed from its names. */
export function deviceIcon(
  d: Pick<Device, 'driver' | 'name' | 'model' | 'manufacturer'>,
): LucideIcon {
  if (d.driver === 'browser') return Globe;
  const words = [d.name, d.model, d.manufacturer].filter(Boolean).join(' ').toLowerCase();
  const kind = kinds.find(([, re]) => re.test(words))?.[0];
  return kind ? icons[kind]! : MonitorSpeaker;
}
