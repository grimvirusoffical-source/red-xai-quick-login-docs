// Service worker. Deliberately tiny: the extension has no content scripts and does nothing in the
// background. It opens the settings page on first install and when the stored store is removed.
chrome.runtime.onInstalled.addListener(async (d) => {
  if (d.reason !== 'install') return;
  const { store } = await chrome.storage.local.get('store');
  if (!store) chrome.runtime.openOptionsPage();
});
