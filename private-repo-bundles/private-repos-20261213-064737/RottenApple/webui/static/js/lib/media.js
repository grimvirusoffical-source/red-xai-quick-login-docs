// Protected media (an ad before it runs, an artist's proof) needs the session token, so an
// <img src> cannot fetch it. Elements carry data-media="<api path>"; this loads each one with the
// token and points the element at a blob: URL. Links with data-media-download get a download.
export async function mountMedia(root, api) {
  const nodes = root.querySelectorAll('[data-media]');
  const made = [];
  await Promise.all([...nodes].map(async (el) => {
    try {
      const blob = await api.blob(el.dataset.media);
      const url = URL.createObjectURL(blob);
      made.push(url);
      if (el.tagName === 'A') { el.href = url; el.download = el.dataset.filename || 'file'; } else el.src = url;
      el.removeAttribute('data-media');
    } catch { el.alt = 'Could not load this file.'; }
  }));
  return () => made.forEach((u) => URL.revokeObjectURL(u));
}
