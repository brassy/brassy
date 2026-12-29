import { createApp } from 'vue';
import { useSpotifyBrowse } from './useSpotifyBrowse';

/** The shared browse state for a test, outside any component and with no router. */
export const spotifyBrowse = () => createApp({}).runWithContext(() => useSpotifyBrowse());
