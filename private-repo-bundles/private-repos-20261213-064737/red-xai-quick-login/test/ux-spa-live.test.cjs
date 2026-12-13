'use strict';
const test=require('node:test'),assert=require('node:assert/strict'),vm=require('node:vm');
const fs=require('node:fs'),path=require('node:path');

const script=fs.readFileSync(path.join(__dirname,'../web/ux.js'),'utf8');
class Element {
 constructor(tag){this.tag=tag;this.children=[];this.events={};this.removed=false;this.textContent='';this.id='';this.className='';this.href='';}
 append(...items){this.children.push(...items)}
 setAttribute(name,val){this[name]=val}
 addEventListener(name,cb){this.events[name]=cb}
 focus(){}
 remove(){this.removed=true}
 click(){this.events.click?.()}
}
const tick=()=>new Promise(resolve=>setImmediate(resolve));
function fakeSite({signedIn=true}={}){
 const elements=[],panels=[],head=new Element('head'),body=new Element('body');
 body.append=(...items)=>{panels.push(...items);elements.push(...items)};
 const keys=new Map(),session=new Map();
 const storage=m=>({getItem:k=>m.has(k)?m.get(k):null,setItem:(k,v)=>m.set(k,String(v))});
 const location={pathname:'/db',search:''},events={};let active=signedIn,calls=0;
 const doc={readyState:'complete',head,body,
  getElementById:id=>elements.find(x=>x.id===id&&!x.removed)||null,
  querySelector:selector=>selector.includes('ux.css')?head.children.find(x=>x.href==='/redxai-connect/ux.css')||null:null,
  createElement:tag=>new Element(tag)};
 const history={pushState:(state,title,url)=>{location.pathname=String(url)},
  replaceState:(state,title,url)=>{location.pathname=String(url)}};
 const win={addEventListener:(name,cb)=>events[name]=cb};
 win.dispatchEvent=()=>{};
 const context={window:win,document:doc,location,history,CustomEvent:function(){},
  Notification:{permission:'default',requestPermission:async()=> 'granted'},
  navigator:{serviceWorker:{register:async()=>({showNotification:async()=>{}})}},
  localStorage:storage(keys),sessionStorage:storage(session),
  fetch:async()=>{calls++;return{ok:true,json:async()=>active?
   {signedIn:true,loginId:'a'.repeat(24),user:{sub:'id'}}:{signedIn:false}}}};
 vm.runInNewContext(script,context,{timeout:3000});
 function titleOf(panel){
  const bubble=panel.children.find(x=>x.className==='rxql-speech');
  return bubble?.children.find(x=>x.tag==='strong')?.textContent;
 }
 function current(){return panels.filter(x=>!x.removed).at(-1)||null}
 function click(label){
  const bubble=current()?.children.find(x=>x.className==='rxql-speech');
  const buttons=bubble?.children.find(x=>x.className==='rxql-choices');
  const b=buttons?.children.find(x=>x.textContent===label);
  assert.ok(b,'missing button '+label);b.click();
 }
 return{win,context,location,history,events,panels,current,titleOf,click,setSignedIn:v=>{active=v},
   get calls(){return calls},get css(){return head.children.length}};
}
test('analytics decline persists and notifications are asked once',async()=>{
 const s=fakeSite();
 await tick();await tick();
 assert.equal(s.titleOf(s.current()),'Help improve Red-XAI');
 s.click('Decline');
 assert.equal(s.titleOf(s.current()),'Turn on notifications?');
 s.click('Not now');
 const count=s.panels.length;
 s.history.pushState({},'','/hosting');await tick();await tick();
 assert.equal(s.panels.length,count);
 assert.equal(s.context.window.__redxaiAnalyticsConsent,'no');
});
test('analytics opt-in persists and notification enable performs a test',async()=>{
 const s=fakeSite();await tick();await tick();
 assert.equal(s.titleOf(s.current()),'Help improve Red-XAI');
 s.click('Allow optional analytics');
 assert.equal(s.titleOf(s.current()),'Turn on notifications?');
 s.click('Enable & test');
 await tick();await tick();
 const count=s.panels.length;
 s.history.pushState({},'','/host');await tick();await tick();
 assert.equal(s.panels.length,count);
 assert.equal(s.context.window.__redxaiAnalyticsConsent,'yes');
 assert.equal(s.css,1);
});
test('anonymous browser waits until sign-in before showing optional prompts',async()=>{
 const s=fakeSite({signedIn:false});
 await tick();await tick();assert.equal(s.panels.length,0);
 s.setSignedIn(true);s.history.replaceState({},'','/host');
 await tick();await tick();
 assert.equal(s.titleOf(s.current()),'Help improve Red-XAI');
 vm.runInNewContext(script,s.context,{timeout:3000});
 assert.equal(s.css,1); // singleton script bootstrap across redundant imports
});
