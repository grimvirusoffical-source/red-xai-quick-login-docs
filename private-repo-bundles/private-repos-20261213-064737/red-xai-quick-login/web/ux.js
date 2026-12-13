'use strict';
/*
 * Embed <script src="/redxai-connect/ux.js" defer></script> in authenticated
 * Red-XAI website pages. This never writes a cookie, reads the HttpOnly login
 * cookie, or attempts browser permissions without a user gesture.
 */
(()=>{
const root=document;
const unique='rxql-mascot-consents';
if(window.__rxqlUxInitialized===true)return;
window.__rxqlUxInitialized=true;
let siteLoginId='',checkEpoch=0,lastRoute='';
let cssInstalled=false;
const routeNow=()=>location.pathname+location.search;

const saved=(k)=>{try{return localStorage.getItem(k)}catch{return null}};
const save=(k,v)=>{try{localStorage.setItem(k,v);return true}catch{return false}};
const temp=(k,v)=>{try{if(v!==undefined)sessionStorage.setItem(k,v);return sessionStorage.getItem(k)}catch{return null}};
const dismiss=()=>{root.getElementById(unique)?.remove()};
function frame(title,body,yes,no,onYes,onNo){
 dismiss();
 const panel=root.createElement('section');panel.id=unique;panel.setAttribute('role','dialog');
 panel.setAttribute('aria-modal','true');panel.setAttribute('aria-label',title);
 const mascot=root.createElement('div');mascot.className='rxql-mascot';mascot.setAttribute('aria-hidden','true');
 const mark=root.createElement('span');mark.className='rxql-red-x';mark.textContent='×';mascot.append(mark);
 const bubble=root.createElement('div');bubble.className='rxql-speech';
 const heading=root.createElement('strong');heading.textContent=title;
 const text=root.createElement('p');text.textContent=body;
 const buttons=root.createElement('div');buttons.className='rxql-choices';
 const approve=root.createElement('button');approve.type='button';approve.textContent=yes;approve.className='rxql-primary';
 const decline=root.createElement('button');decline.type='button';decline.textContent=no;
 buttons.append(approve,decline);bubble.append(heading,text,buttons);panel.append(mascot,bubble);
 approve.addEventListener('click',()=>{dismiss();onYes()});
 decline.addEventListener('click',()=>{dismiss();onNo()});
 root.body.append(panel);approve.focus({preventScroll:true});
}
function analyticsChoice(loginId){
 const key='rxql.analyticsConsent.'+loginId;
 const existing=saved(key);
 if(existing==='yes'||existing==='no'){
  window.__redxaiAnalyticsConsent=existing;
  try{window.dispatchEvent(new CustomEvent('redxai-analytics-consent',{detail:{allowed:existing==='yes'}}))}catch{}
  return existing;
 }
 return null;
}
function setAnalytics(loginId,value){
 const key='rxql.analyticsConsent.'+loginId;
 save(key,value);
 temp(key,value);
 window.__redxaiAnalyticsConsent=value;
 try{window.dispatchEvent(new CustomEvent('redxai-analytics-consent',{detail:{allowed:value==='yes'}}))}catch{}
}
async function showNotificationTest(){
 if(typeof Notification==='undefined')throw new Error('This browser does not support web notifications.');
 let permission=Notification.permission;
 if(permission==='default')permission=await Notification.requestPermission();
 if(permission!=='granted')throw new Error('Notification permission was not granted. You can change it later in your browser settings.');
 if('serviceWorker' in navigator){
  const reg=await navigator.serviceWorker.register('/redxai-connect/notifications-sw.js',{scope:'/redxai-connect/'});
  await reg.showNotification('Red-XAI notifications enabled',{
   body:'This browser is ready to receive Red-XAI notifications.',
   tag:'redxai-notifications-test'
  });
  return;
 }
 new Notification('Red-XAI notifications enabled',{body:'This browser is ready to receive Red-XAI notifications.'});
}
function askNotifications(loginId){
 const key='rxql.notificationAsked.'+loginId;
 if(saved(key)==='yes'||temp(key)==='yes')return;
 const mark=()=>{save(key,'yes');temp(key,'yes')};
 frame('Turn on notifications?',
  'Allow Red-XAI to notify you about account activity, app approvals, builds, and important service updates. You can change this permission in your browser settings.',
  'Enable & test','Not now',async()=>{
    try{
      await showNotificationTest();
      mark();
    }catch(error){
      mark();
      frame('Notifications need attention',error?.message||'Notifications could not be enabled on this browser.','Got it','Close',()=>{},()=>{});
    }
  },()=>{mark()});
}
function askAnalytics(loginId){
 const existing=analyticsChoice(loginId);
 if(existing){askNotifications(loginId);return}
 frame('Help improve Red-XAI',
  'May we collect optional usage analytics and diagnostic information to understand how Red-XAI is used, identify errors, and improve performance and usability? Your choice will not affect your ability to use Red-XAI.',
  'Allow optional analytics','Decline',
  ()=>{setAnalytics(loginId,'yes');askNotifications(loginId)},
  ()=>{setAnalytics(loginId,'no');askNotifications(loginId)});
}
async function begin(){
 const epoch=++checkEpoch;
 if(!cssInstalled){
  cssInstalled=true;
  if(!root.querySelector('link[href="/redxai-connect/ux.css"]')){
   const css=root.createElement('link');css.rel='stylesheet';
   css.href='/redxai-connect/ux.css';root.head.append(css);
  }
 }
 let result;
 try{
  const resp=await fetch('/redxai-connect/session/status',{
   method:'POST',credentials:'same-origin',redirect:'error',
   headers:{'content-type':'application/json'},body:'{}',cache:'no-store'
  });
  if(!resp.ok)return;
  result=await resp.json();
 }catch{return}
 if(epoch!==checkEpoch)return;
 if(!result?.signedIn||!/^([a-f0-9]{24})$/.test(result.loginId||'')){
  dismiss();siteLoginId='';return;
 }
 siteLoginId=result.loginId;
 askAnalytics(siteLoginId);
}
function onPageVisit(){
 const next=routeNow();
 if(next===lastRoute)return;
 lastRoute=next;
 begin();
}
// React client-side routing does not reload document; a declined optional
// cookie prompt must reappear on the next page, not every render or keystroke.
// Do not intercept actual clicks, change location, or store the denied choice.
for(const method of ['pushState','replaceState']){
 const previous=history[method];
 if(typeof previous!=='function')continue;
 history[method]=function(...args){
  const out=previous.apply(this,args);
  onPageVisit();
  return out;
 };
}
window.addEventListener('popstate',onPageVisit);
window.addEventListener('hashchange',onPageVisit);
if(document.readyState==='loading'){
 document.addEventListener('DOMContentLoaded',onPageVisit,{once:true});
}else onPageVisit();
})();
