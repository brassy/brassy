/**
 * The id of the desktop app's own player ("slimproto:<mac>"), or null in a normal browser.
 * The app's loopback proxy puts it in a meta tag of index.html.
 */
export function desktopPlayerId(): string | null {
  const id = document
    .querySelector<HTMLMetaElement>('meta[name="musicd-desktop-player"]')
    ?.content.trim();
  return id || null;
}
