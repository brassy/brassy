/**
 * The id of the desktop app's own player ("slimproto:<mac>"), or null in a normal browser.
 * The app's loopback proxy puts it in a meta tag of index.html.
 */
export function desktopPlayerId(): string | null {
  const id = document
    .querySelector<HTMLMetaElement>('meta[name="brassy-desktop-player"]')
    ?.content.trim();
  return id || null;
}

/**
 * The desktop app's own version ("v1.2.0 (abc1234)"), or null in a normal browser or a build of
 * the app without one. The app's loopback proxy puts it in a meta tag of index.html.
 */
export function desktopVersion(): string | null {
  const v = document
    .querySelector<HTMLMetaElement>('meta[name="brassy-desktop-version"]')
    ?.content.trim();
  return v || null;
}

/**
 * Loads a page in the app's window, such as Spotify's consent page. The sign-in comes back to the
 * app's proxy, which sends the window on to Settings.
 */
export function desktopNavigate(url: string) {
  window.location.assign(url);
}
