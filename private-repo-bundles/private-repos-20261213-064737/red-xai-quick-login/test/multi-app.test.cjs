'use strict';
const {test}=require('node:test'),assert=require('node:assert/strict');
const crypto=require('node:crypto'),http=require('node:http');
const fs=require('node:fs/promises'),os=require('node:os'),path=require('node:path');
const {createBridge}=require('../server.cjs');
const origin='https://red-xai.com';
const sessionCookie='redx_session=rxs1.'+'a'.repeat(22)+'.'+'b'.repeat(43);
const user={account:{id:'shared-subject-01',username:'member',email:'member@example.invalid',emailVerified:true},amr:['pwd','otp'],expiresMs:Date.now()+36e5};
async function fixture(t,{stateFile=null,amr=['pwd','otp']}={}){
 const account={...user,amr};
 const bridge=createBridge({testMode:true,stateFile,fetchImpl:async(endpoint,opt)=>{
   assert.equal(endpoint,'http://127.0.0.1:4200/api/accounts/me');
   assert.equal(opt.headers.cookie,sessionCookie);
   return new Response(JSON.stringify(account),{status:200,headers:{'content-type':'application/json'}});
 }});
 const port=await bridge.listen(0);t.after(async()=>bridge.close());
 async function req(route,{method='GET',headers={},data}={}){
   return await new Promise((resolve,reject)=>{
    const r=http.request({hostname:'127.0.0.1',port,method,path:'/redxai-connect'+route,
      headers:{host:'red-xai.com',...(data?{'content-type':'application/json'}:{}),...headers}},res=>{
      const parts=[];res.on('data',c=>parts.push(c));res.on('end',()=>{
       const raw=Buffer.concat(parts).toString();let body;try{body=JSON.parse(raw)}catch{body=raw}
       resolve({status:res.statusCode,body,headers:res.headers});
      });
    });r.on('error',reject);r.end(data?JSON.stringify(data):undefined);
   });
 }
 async function start(client_id){
  const verifier=crypto.randomBytes(32).toString('base64url');
  const code_challenge=crypto.createHash('sha256').update(verifier).digest('base64url');
  const v=await req('/start',{method:'POST',data:{client_id,code_challenge,code_challenge_method:'S256'}});
  assert.equal(v.status,200,JSON.stringify(v.body));
  return {...v.body,verifier,request:new URL(v.body.verification_uri).hash.slice('#request='.length)};
 }
 async function approval(j,extra={}){
  const ctx=await req('/context',{method:'POST',headers:{origin,cookie:sessionCookie},data:{request:j.request}});
  assert.equal(ctx.status,200,JSON.stringify(ctx.body));
  const bc=ctx.headers['set-cookie'][0].split(';')[0];
  const approved=await req('/approve',{method:'POST',headers:{origin,cookie:sessionCookie+'; '+bc},data:{request:j.request,csrf:ctx.body.csrf,...extra}});
  return {ctx:ctx.body,approved};
 }
 async function redeem(client_id,j,headers={}){
  return req('/token',{method:'POST',headers,data:{client_id,device_code:j.device_code,code_verifier:j.verifier}});
 }
 async function login(){
  const r=await req('/developer/session',{method:'POST',headers:{origin,cookie:sessionCookie},data:{}});
  assert.equal(r.status,200,JSON.stringify(r.body));return r.body;
 }
 async function developer(op,data,csrf){
  return req('/developer/'+op,{method:'POST',headers:{origin,cookie:sessionCookie},data:{...data,csrf}});
 }
 return {req,start,approval,redeem,login,developer};
}
test('GenDragoon and Vortex share the exact Red-XAI subject but cannot swap grants',async t=>{
 const f=await fixture(t),v=await f.start('vortex'),g=await f.start('gendragoon');
 const vc=await f.approval(v),gc=await f.approval(g);
 assert.equal(vc.ctx.clientName,'Red-XAI Vortex');assert.equal(gc.ctx.clientName,'GenDragoon Cloud SSD');
 assert.equal(vc.ctx.scope,'vortex.app');assert.equal(gc.ctx.scope,'gendragoon.receiver');
 assert.equal(vc.approved.status,200);assert.equal(gc.approved.status,200);
 assert.equal((await f.redeem('gendragoon',v)).status,400);
 const vt=await f.redeem('vortex',v),gt=await f.redeem('gendragoon',g);
 assert.equal(vt.status,200);assert.equal(gt.status,200);
 assert.equal(vt.body.user.sub,gt.body.user.sub);
 assert.equal(vt.body.scope,'vortex.app');assert.equal(gt.body.scope,'gendragoon.receiver');
 assert.notEqual(vt.body.refresh_token,gt.body.refresh_token);
 const cross=await f.req('/refresh',{method:'POST',data:{client_id:'gendragoon',refresh_token:vt.body.refresh_token}});
 assert.equal(cross.status,401);
 const token=await f.req('/userinfo',{headers:{authorization:'Bearer '+vt.body.access_token}});
 assert.equal(token.body.client_id,'vortex');
});
test('unknown clients and reserved client IDs are denied',async t=>{
 const f=await fixture(t),s=await f.login();
 for(const id of ['other-app','../bad','']){
  const challenge=crypto.randomBytes(32).toString('base64url');
  const r=await f.req('/start',{method:'POST',data:{client_id:id,code_challenge:challenge,code_challenge_method:'S256'}});
  assert.equal(r.status,400);
 }
 for(const id of ['vortex','gendragoon','A','../bad']){
  const r=await f.developer('register',{id,name:'Other App',kind:'public'},s.csrf);
  assert.equal(r.status,400);
 }
});
test('developer registration requires signed-in website session and CSRF',async t=>{
 const f=await fixture(t);
 assert.equal((await f.req('/developer/session',{method:'POST',headers:{origin},data:{}})).status,401);
 assert.equal((await f.req('/developer/session',{method:'POST',headers:{cookie:sessionCookie},data:{}})).status,403);
 const s=await f.login();
 assert.equal((await f.developer('register',{id:'alpha-app',name:'Example App',kind:'public'},'wrong')).status,403);
 const r=await f.developer('register',{id:'alpha-app',name:'Example App',kind:'public'},s.csrf);
 assert.equal(r.status,201);assert.equal(r.body.app.scope,'profile.read');assert.equal(r.body.api_key,null);
 assert.equal((await f.developer('register',{id:'alpha-app',name:'Duplicate',kind:'public'},s.csrf)).status,400);
});
test('confidential API key is shown once and bound to its own app',async t=>{
 const f=await fixture(t),s=await f.login();
 const r=await f.developer('register',{id:'api-example',name:'API Example',kind:'confidential'},s.csrf);
 assert.equal(r.status,201);assert.match(r.body.api_key,/^rxql_sk_[A-Za-z0-9_-]{43}$/);
 const list=await f.login();assert(!JSON.stringify(list).includes(r.body.api_key));
 const j=await f.start('api-example');const ok=await f.approval(j);assert.equal(ok.approved.status,200);
 assert.equal((await f.redeem('api-example',j)).status,400);
 assert.equal((await f.redeem('api-example',j,{'x-redxai-client-key':'bad'})).status,400);
 const token=await f.redeem('api-example',j,{'x-redxai-client-key':r.body.api_key});
 assert.equal(token.status,200);assert.equal(token.body.scope,'profile.read');
 assert.equal((await f.req('/refresh',{method:'POST',data:{client_id:'api-example',refresh_token:token.body.refresh_token}})).status,401);
 const rotated=await f.req('/refresh',{method:'POST',headers:{'x-redxai-client-key':r.body.api_key},data:{client_id:'api-example',refresh_token:token.body.refresh_token}});
 assert.equal(rotated.status,200);
});
test('API key registration/rotation requires site 2FA and revokes previous sessions',async t=>{
 const f=await fixture(t),s=await f.login();
 const r=await f.developer('register',{id:'key-example',name:'Key Example',kind:'confidential'},s.csrf);assert.equal(r.status,201);
 const j=await f.start('key-example');await f.approval(j);
 const token=await f.redeem('key-example',j,{'x-redxai-client-key':r.body.api_key});assert.equal(token.status,200);
 const rotated=await f.developer('rotate',{id:'key-example'},s.csrf);
 assert.equal(rotated.status,200);assert.notEqual(rotated.body.api_key,r.body.api_key);
 assert.equal((await f.req('/userinfo',{headers:{authorization:'Bearer '+token.body.access_token}})).status,401);
 const g=await f.start('gendragoon');await f.approval(g);
 assert.equal((await f.redeem('gendragoon',g)).status,200);
 const weak=await fixture(t,{amr:['pwd']}), weakSession=await weak.login();
 assert.equal(weakSession.requires2FA,true);
 assert.equal((await weak.developer('register',{id:'unsafe-backend',name:'Unsafe Backend',kind:'confidential'},weakSession.csrf)).status,403);
 assert.equal((await weak.developer('register',{id:'safe-mobile',name:'Safe Mobile',kind:'public'},weakSession.csrf)).status,201);
});
test('developer revoke invalidates only that registered app and preserves builtins',async t=>{
 const f=await fixture(t),s=await f.login();
 const r=await f.developer('register',{id:'revoke-example',name:'Revoke Example',kind:'public'},s.csrf);assert.equal(r.status,201);
 const j=await f.start('revoke-example');await f.approval(j);
 const token=await f.redeem('revoke-example',j);assert.equal(token.status,200);
 assert.equal((await f.developer('revoke',{id:'gendragoon'},s.csrf)).status,404);
 assert.equal((await f.developer('revoke',{id:'revoke-example'},s.csrf)).status,200);
 assert.equal((await f.req('/userinfo',{headers:{authorization:'Bearer '+token.body.access_token}})).status,401);
 assert.equal((await f.req('/refresh',{method:'POST',data:{client_id:'revoke-example',refresh_token:token.body.refresh_token}})).status,401);
 assert.equal((await f.start('vortex')).user_code.length,8);
});
test('app registration survives restart hashed, and existing Red-XAI user ID stays exact',async t=>{
 const dir=await fs.mkdtemp(path.join(os.tmpdir(),'redx-quick-state-'));
 t.after(()=>fs.rm(dir,{recursive:true,force:true}));
 const stateFile=path.join(dir,'state.json');
 const f=await fixture(t,{stateFile}),s=await f.login();
 const created=await f.developer('register',{id:'persist-example',name:'Persist Example',kind:'confidential'},s.csrf);
 assert.equal(created.status,201);
 const saved=await fs.readFile(stateFile,'utf8');
 assert(!saved.includes(created.body.api_key));
 const parsed=JSON.parse(saved);
 assert.equal(parsed.schema,2);
 assert.equal(parsed.apps[0].owner,'shared-subject-01');
 assert.match(parsed.apps[0].keyHash,/^[a-f0-9]{64}$/);
 const restored=createBridge({testMode:true,stateFile,fetchImpl:async()=>{throw Error('No website access needed on startup')}});
 await restored.listen(0);t.after(()=>restored.close());
 const v=await f.start('persist-example');assert.equal(v.user_code.length,8);
});

test('Bridge has its own first-party login grant and cannot borrow Vortex or GenDragoon tokens',async t=>{
 const f=await fixture(t),b=await f.start('bridge'),v=await f.start('vortex');
 const approval=await f.approval(b);
 assert.equal(approval.ctx.clientName,'Red-XAI Bridge');
 assert.equal(approval.ctx.scope,'bridge.app');
 assert.equal(approval.approved.status,200);
 assert.equal((await f.redeem('vortex',b)).status,400);
 const result=await f.redeem('bridge',b);
 assert.equal(result.status,200);
 assert.equal(result.body.scope,'bridge.app');
 assert.equal(result.body.client_id,'bridge');
 const profile=await f.req('/userinfo',{headers:{authorization:'Bearer '+result.body.access_token}});
 assert.equal(profile.status,200);
 assert.equal(profile.body.sub,'shared-subject-01');
 assert.equal(profile.body.client_id,'bridge');
 assert.equal((await f.req('/refresh',{method:'POST',data:{client_id:'vortex',refresh_token:result.body.refresh_token}})).status,401);
 const registration=await f.login();
 assert.equal((await f.developer('register',{id:'bridge',name:'Fake Bridge',kind:'public'},registration.csrf)).status,400);
 assert.equal(v.user_code.length,8);
});
