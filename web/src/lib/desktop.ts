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

/**
 * In the desktop app, opens a clicked external link in the user's browser: the app's window ignores
 * links that ask for a new one. onError gets a failure. Returns what removes it.
 */
export function openLinksInBrowser(onError: (e: unknown) => void): () => void {
  if (!desktopPlayerId()) return () => undefined;
  const onClick = (e: MouseEvent) => {
    const link = (e.target as Element | null)?.closest?.<HTMLAnchorElement>('a[target="_blank"]');
    if (!link || new URL(link.href, location.href).protocol !== 'https:') return;
    e.preventDefault();
    fetch('/desktop/open', {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify({ url: link.href }),
    })
      .then(async (r) => {
        if (!r.ok) throw new Error((await r.text()).trim());
      })
      .catch(onError);
  };
  // Captured, since a row or card may stop the click from bubbling.
  document.addEventListener('click', onClick, true);
  return () => document.removeEventListener('click', onClick, true);
}
