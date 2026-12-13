'use strict';

self.addEventListener('notificationclick',event=>{
  event.notification.close();
  event.waitUntil(clients.matchAll({type:'window',includeUncontrolled:true}).then(list=>{
    const existing=list.find(client=>new URL(client.url).origin===self.location.origin);
    if(existing)return existing.focus();
    return clients.openWindow('/');
  }));
});
