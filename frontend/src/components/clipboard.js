// Copy text to the clipboard, and say whether it went. navigator.clipboard
// exists only in secure contexts (HTTPS or localhost), so an install served
// over plain HTTP falls back to execCommand('copy') on a hidden textarea.
// Every copy button goes through here: a direct call does nothing over HTTP.
export const copyToClipboard = async (text) => {
  if (text == null) return false;
  if (navigator.clipboard && window.isSecureContext) {
    try {
      await navigator.clipboard.writeText(text);
      return true;
    } catch {
      // fall through to the legacy path
    }
  }
  try {
    const ta = document.createElement('textarea');
    ta.value = text;
    ta.setAttribute('readonly', '');
    ta.style.position = 'absolute';
    ta.style.left = '-9999px';
    document.body.appendChild(ta);
    ta.select();
    const ok = document.execCommand('copy');
    document.body.removeChild(ta);
    return ok;
  } catch {
    return false;
  }
};
