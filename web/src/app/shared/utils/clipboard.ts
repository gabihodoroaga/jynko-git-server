/**
 * GITS-30: clipboard helper. Resolves `true` only after the text was actually written, so callers
 * show a "Copied" confirmation only on success (writeText rejects without permission / focus / secure context).
 */
export async function copyToClipboard(
  text: string,
  clipboard: Pick<Clipboard, 'writeText'> | null | undefined = typeof navigator !== 'undefined' ? navigator.clipboard : undefined
): Promise<boolean> {
  if (!clipboard) return false;
  try {
    await clipboard.writeText(text);
    return true;
  } catch {
    return false;
  }
}
