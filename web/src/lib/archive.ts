// Albums can be stored in zip archives, which musicd browses like folders
// ("Album.zip/01 Track.flac"). These helpers let the UI tell them apart.

const zipRe = /\.zip$/i;

/** Whether a folder name is a zip archive. */
export function isArchive(name: string): boolean {
  return zipRe.test(name);
}

/** A folder name for display: archives without their ".zip". */
export function folderLabel(name: string): string {
  return name.replace(zipRe, '');
}

/** Whether a track's path (relative to its music folder) is inside a zip archive. */
export function inArchive(relPath: string | undefined): boolean {
  if (!relPath) return false;
  const parts = relPath.split('/');
  return parts.slice(0, -1).some(isArchive);
}
