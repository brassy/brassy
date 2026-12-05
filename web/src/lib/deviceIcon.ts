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
// musicd's own players are sorted into the same kinds, so a player shows one icon on both lists.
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

/** The icon for one of musicd's players: a browser tab, or a kind guessed from its names. */
export function deviceIcon(
  d: Pick<Device, 'driver' | 'name' | 'model' | 'manufacturer'>,
): LucideIcon {
  if (d.driver === 'browser') return Globe;
  const words = [d.name, d.model, d.manufacturer].filter(Boolean).join(' ').toLowerCase();
  const kind = kinds.find(([, re]) => re.test(words))?.[0];
  return kind ? icons[kind]! : MonitorSpeaker;
}
