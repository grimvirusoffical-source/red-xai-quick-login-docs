import { has, isStaff } from './ui.js';

// navItems is the header menu for a person. Hiding a link is only a courtesy: the server decides
// what anyone may do, and each page checks its own access too.
export function navItems(me) {
  const items = [['store', 'Store', '#/store'], ['coreplayers', 'Core Players', '#/core-players']];
  if (me) {
    items.push(['music', 'Music', '#/music'], ['ads', 'Advertise', '#/ads'], ['dev', 'Developer', '#/dev'], ['account', 'Account', '#/account']);
    if (isStaff(me)) items.push(['admin', 'Admin', '#/admin']);
    if (has(me, 'owner')) items.push(['owner', 'Owner', '#/owner'], ['ownerPanel', 'Moderation', '#/owner-panel']);
  }
  return items;
}
