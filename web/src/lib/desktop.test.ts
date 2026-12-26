import { afterEach, beforeEach, describe, expect, it, vi } from 'vite-plus/test';
import { openLinksInBrowser } from './desktop';

describe('openLinksInBrowser', () => {
  let stop = () => undefined as void;
  const fetchMock = vi.fn(() => Promise.resolve(new Response(null, { status: 204 })));

  beforeEach(() => {
    fetchMock.mockClear();
    vi.stubGlobal('fetch', fetchMock);
    document.body.innerHTML = `
      <div><a id="out" target="_blank" href="https://open.spotify.com/track/1"><span>Out</span></a></div>
      <a id="in" href="#here">In</a>`;
    // As a card does with the clicks on its links.
    document.querySelector('div')!.addEventListener('click', (e) => e.stopPropagation());
  });
  afterEach(() => {
    stop();
    vi.unstubAllGlobals();
    document.body.innerHTML = '';
    document.head.innerHTML = '';
  });

  const inApp = () => {
    document.head.innerHTML = '<meta name="brassy-desktop-player" content="slimproto:x">';
  };
  /** Clicks what selector finds; whether the page still follows the link. */
  const click = (selector: string) =>
    document
      .querySelector(selector)!
      .dispatchEvent(new MouseEvent('click', { bubbles: true, cancelable: true }));

  it('sends an external link to the app and leaves the others', () => {
    inApp();
    stop = openLinksInBrowser(vi.fn());
    expect(click('#out span')).toBe(false);
    expect(fetchMock).toHaveBeenCalledExactlyOnceWith(
      '/desktop/open',
      expect.objectContaining({
        method: 'POST',
        body: JSON.stringify({ url: 'https://open.spotify.com/track/1' }),
      }),
    );
    expect(click('#in')).toBe(true);
    expect(fetchMock).toHaveBeenCalledTimes(1);
  });

  it('leaves links alone in a browser', () => {
    stop = openLinksInBrowser(vi.fn());
    expect(click('#out')).toBe(true);
    expect(fetchMock).not.toHaveBeenCalled();
  });

  it('reports a link that did not open', async () => {
    inApp();
    fetchMock.mockResolvedValueOnce(new Response("The link didn't open\n", { status: 502 }));
    const onError = vi.fn();
    stop = openLinksInBrowser(onError);
    click('#out');
    await vi.waitFor(() => expect(onError).toHaveBeenCalledWith(new Error("The link didn't open")));
  });
});
