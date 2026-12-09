// Shrinks a picked image to a square JPEG that fits Spotify's playlist cover limit.

/** The most base64 characters the app accepts for a cover (Spotify's 256 KB). */
export const maxCoverBase64 = 262144;

// The widths tried, largest first.
const sizes = [640, 480, 320, 160];
const qualities = [0.85, 0.7, 0.55];

/** The JPEG of the file's centred square, at most size pixels a side, as a Blob. */
function encode(bitmap: ImageBitmap, size: number, quality: number): Promise<Blob | null> {
  const side = Math.min(bitmap.width, bitmap.height);
  const out = Math.min(size, side);
  const canvas = document.createElement('canvas');
  canvas.width = out;
  canvas.height = out;
  const ctx = canvas.getContext('2d');
  if (!ctx) return Promise.resolve(null);
  ctx.drawImage(
    bitmap,
    (bitmap.width - side) / 2,
    (bitmap.height - side) / 2,
    side,
    side,
    0,
    0,
    out,
    out,
  );
  return new Promise((resolve) => canvas.toBlob(resolve, 'image/jpeg', quality));
}

function toBase64(blob: Blob): Promise<string> {
  return new Promise((resolve, reject) => {
    const reader = new FileReader();
    reader.onload = () => resolve(String(reader.result).replace(/^data:[^,]*,/, ''));
    reader.onerror = () => reject(new Error('The image could not be read.'));
    reader.readAsDataURL(blob);
  });
}

/**
 * Reads the image file and re-encodes its centred square as a JPEG, smaller until its base64 fits
 * maxCoverBase64; resolves the base64 (no data: prefix). Rejects with a message fit to show when
 * the file is not an image the browser can read or cannot be shrunk enough.
 */
export async function shrinkToJpegBase64(file: Blob): Promise<string> {
  let bitmap: ImageBitmap;
  try {
    bitmap = await createImageBitmap(file);
  } catch {
    throw new Error('That file could not be read as an image.');
  }
  try {
    for (const size of sizes) {
      for (const quality of qualities) {
        const blob = await encode(bitmap, size, quality);
        if (!blob) throw new Error('That image could not be converted to a JPEG.');
        const b64 = await toBase64(blob);
        if (b64.length <= maxCoverBase64) return b64;
      }
    }
  } finally {
    bitmap.close();
  }
  throw new Error('That image is too large to use as a cover, even shrunk.');
}
