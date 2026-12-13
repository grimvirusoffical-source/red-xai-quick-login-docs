'use strict';
const test=require('node:test'),assert=require('node:assert/strict');
const crypto=require('node:crypto'),http=require('node:http');
const fs=require('node:fs/promises'),os=require('node:os'),path=require('node:path');
const {createBridge}=require('../server.cjs');
const siteCookie='redx_session=rxs1.'+'A'.repeat(22)+'.'+'B'.repeat(43),origin='https://red-xai.com';
const account={account:{id:'trusted-redx-id',email:'trusted@example.invalid',emailVerified:true},
 amr:['pwd','otp'],expiresMs:Date.now()+86400000};
async function fixture(t,stateFile){
 const bridge=createBridge({testMode:true,stateFile,fetchImpl:async()=>new Response(JSON.stringify(account),
  {status:200,headers:{'content-type':'application/json'}})});
 const port=await bridge.listen(0);t.after(()=>bridge.close());
 async function req(route,{method='GET',body,headers={}}={}){
  return new Promise((resolve,reject)=>{
   const r=http.request({hostname:'127.0.0.1',port,method,path:'/redxai-connect'+route,
      headers:{host:'red-xai.com',...(body?{'content-type':'application/json'}:{}),...headers}},res=>{
     let data='';res.on('data',b=>data+=b);res.on('end',()=>{let parsed;try{parsed=JSON.parse(data)}catch{parsed=data};resolve({status:res.statusCode,body:parsed,headers:res.headers});});
   });r.on('error',reject);r.end(body?JSON.stringify(body):undefined);
  });
 }
 async function authorize(trust,client_id='vortex'){
  const verifier=crypto.randomBytes(32).toString('base64url');
  const code_challenge=crypto.createHash('sha256').update(verifier).digest('base64url');
  const start=await req('/start',{method:'POST',body:{client_id,code_challenge,code_challenge_method:'S256'}});
  assert.equal(start.status,200);
  const request=new URL(start.body.verification_uri).hash.slice(9);
  const ctx=await req('/context',{method:'POST',headers:{origin,cookie:siteCookie},body:{request}});
  assert.equal(ctx.status,200);
  const browserCookie=ctx.headers['set-cookie'][0].split(';')[0];
  const appr=await req('/approve',{method:'POST',headers:{origin,cookie:siteCookie+'; '+browserCookie},
    body:{request,csrf:ctx.body.csrf,...(trust===undefined?{}:{trust})}});
  if(appr.status!==200)return appr;
  return req('/token',{method:'POST',body:{client_id,device_code:start.body.device_code,code_verifier:verifier}});
 }
 return {req,authorize};
}
test('device trust modes include no, 5,20,30 days, indefinite and custom duration',async t=>{
 const f=await fixture(t);
 const cases=[{mode:'no',ttl:3600000,remember:false},{mode:'5days',ttl:5*86400000,remember:true},
 {mode:'20days',ttl:20*86400000,remember:true},{mode:'30days',ttl:30*86400000,remember:true},
 {mode:'custom',days:14,ttl:14*86400000,remember:true},{mode:'indefinitely',ttl:null,remember:true}];
 for(const c of cases){
  const before=Date.now(),r=await f.authorize({mode:c.mode,...(c.days?{days:c.days}:{})});
  assert.equal(r.status,200,JSON.stringify(r.body));
  assert.equal(r.body.remember_device,c.remember,c.mode);
  assert.equal(r.body.trust_mode,c.mode);
  if(c.ttl===null)assert.equal(r.body.trusted_until_ms,null);
  else assert.ok(r.body.trusted_until_ms>=before+c.ttl-5000&&r.body.trusted_until_ms<=Date.now()+c.ttl+5000,c.mode);
 }
});
test('no trust is memory only and unavailable after restarting the service',async t=>{
 const dir=await fs.mkdtemp(path.join(os.tmpdir(),'rxql-no-trust-'));t.after(()=>fs.rm(dir,{recursive:true,force:true}));
 const stateFile=path.join(dir,'state.json'),f=await fixture(t,stateFile);
 const r=await f.authorize({mode:'no'});assert.equal(r.status,200);
 const payload=JSON.parse(await fs.readFile(stateFile,'utf8'));
 assert.equal(payload.grants.length,0);
 const active=await f.req('/refresh',{method:'POST',body:{client_id:'vortex',refresh_token:r.body.refresh_token}});
 assert.equal(active.status,200);
 const restarted=await fixture(t,stateFile);
 const denied=await restarted.req('/refresh',{method:'POST',body:{client_id:'vortex',refresh_token:active.body.refresh_token}});
 assert.equal(denied.status,401);
});
test('out of range or invalid custom trust cannot approve a device',async t=>{
 const f=await fixture(t);
 for(const trust of [{mode:'custom',days:0},{mode:'custom',days:3651},{mode:'custom',days:'100'}, {mode:'arbitrary'}]){
  const r=await f.authorize(trust);assert.equal(r.status,400);assert.ok(r.body.error);
 }
});
test('user can list and revoke their app sessions, including indefinite trust',async t=>{
 const f=await fixture(t);
 const issued=await f.authorize({mode:'indefinitely'});
 assert.equal(issued.status,200);
 const list=await f.req('/device/list',{method:'POST',headers:{origin,cookie:siteCookie},body:{}});
 assert.equal(list.status,200);assert.equal(list.body.devices.length,1);
 const device=list.body.devices[0];
 assert.equal(device.client_id,'vortex');assert.equal(device.expires_ms,null);
 const logged=await f.req('/developer/session',{method:'POST',headers:{origin,cookie:siteCookie},body:{}});
 const revoked=await f.req('/device/revoke',{method:'POST',headers:{origin,cookie:siteCookie},
  body:{csrf:logged.body.csrf,device_id:device.device_id}});
 assert.equal(revoked.status,200,JSON.stringify(revoked.body));
 assert.equal((await f.req('/refresh',{method:'POST',body:{client_id:'vortex',refresh_token:issued.body.refresh_token}})).status,401);
 assert.equal((await f.req('/userinfo',{headers:{authorization:'Bearer '+issued.body.access_token}})).status,401);
});
test('session status provides login marker, never returns the website cookie',async t=>{
 const f=await fixture(t);
 const r=await f.req('/session/status',{method:'POST',headers:{origin,cookie:siteCookie},body:{}});
 assert.equal(r.status,200);assert.equal(r.body.signedIn,true);
 assert.match(r.body.loginId,/^[a-f0-9]{24}$/);
 assert.equal(r.body.user.sub,account.account.id);
 assert.ok(!JSON.stringify(r.body).includes('rxs1.'));
});
test('website UI includes analytics consent and functional notification prompts',()=>{
 const base=path.join(__dirname,'../web');
 const ux=require('node:fs').readFileSync(path.join(base,'ux.js'),'utf8');
 const css=require('node:fs').readFileSync(path.join(base,'ux.css'),'utf8');
 const html=require('node:fs').readFileSync(path.join(base,'index.html'),'utf8');
 assert.match(ux,/requestPermission/);
 assert.match(ux,/rxql\.analyticsConsent/);
 assert.match(ux,/Allow optional analytics/);
 assert.match(ux,/notificationAsked/);
 assert.match(ux,/serviceWorker\.register/);
 assert.match(ux,/showNotification/);
 assert.match(css,/@keyframes rxql-enter/);
 assert.match(css,/prefers-reduced-motion/);
 for(const value of ['no','5days','20days','30days','indefinitely','custom']){
  assert.match(html,new RegExp('value="'+value+'"'));
 }
 assert.match(html,/src="\/redxai-connect\/ux.js"/);
});

test('unauthenticated browser returns to the existing website sign-in, without losing pending approval',()=>{
 const fs=require('node:fs'),path=require('node:path');
 const js=fs.readFileSync(path.join(__dirname,'../web/app.js'),'utf8');
 assert.match(js,/sessionStorage\.setItem\('rxql\.pendingApproval'/);
 assert.match(js,/location\.assign\('\/signin\?next='/);
 assert.match(js,/clientName/);
 assert.match(js,/window\.opener\?\.focus/);
 assert.match(js,/window\.close\(\)/);
});

test('consent prompts respond to real SPA route changes without asking on re-renders',()=>{
 const body=require('node:fs').readFileSync(require('node:path').join(__dirname,'../web/ux.js'),'utf8');
 assert.match(body,/history\[method\]=function/);
 assert.match(body,/previous\.apply\(this,args\)/);
 assert.match(body,/addEventListener\('popstate',onPageVisit\)/);
 assert.match(body,/const next=routeNow\(\)/);
 assert.match(body,/if\(next===lastRoute\)return/);
 assert.match(body,/if\(epoch!==checkEpoch\)return/);
 assert.match(body,/if\(!root\.querySelector\('link\[href="/);
 assert.match(body,/window\.__rxqlUxInitialized===true/);
});
