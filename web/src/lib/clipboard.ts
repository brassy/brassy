/**
 * Copies text to the clipboard. The Clipboard API only exists on secure pages
 * (https or localhost), and Brassy is usually opened over plain http on the LAN,
 * so a hidden text area and execCommand('copy') are the fallback.
 */
export async function copyText(text: string): Promise<boolean> {
  if (navigator.clipboard && window.isSecureContext) {
    try {
      await navigator.clipboard.writeText(text);
      return true;
    } catch {
      // Denied: try the fallback.
    }
  }
  const area = document.createElement('textarea');
  area.value = text;
  area.setAttribute('readonly', '');
  area.style.position = 'fixed';
  area.style.opacity = '0';
  // Inside an open modal dialog, only the dialog can take focus.
  const previous = document.activeElement as HTMLElement | null;
  (document.querySelector('dialog[open]') ?? document.body).appendChild(area);
  area.focus();
  area.select();
  let ok = false;
  try {
    ok = document.execCommand('copy');
  } catch {
    ok = false;
  }
  area.remove();
  previous?.focus();
  return ok;
}
