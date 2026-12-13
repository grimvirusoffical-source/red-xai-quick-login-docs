'use strict';
const {test}=require('node:test'),assert=require('node:assert/strict'),crypto=require('node:crypto');
const fs=require('node:fs/promises'),os=require('node:os'),path=require('node:path'),http=require('node:http');
const {createBridge,normalizeIdentity}=require('../server.cjs');
const native='rxs1.'+'a'.repeat(22)+'.'+'b'.repeat(43);
const origin='https://red-xai.com';
const account={id:'existing-native-account-fixture',username:'existing-user',email:'fixture@example.invalid',activatedMs:1700000000000};
async function fixture(t,{stateFile=null}={}){
 let current=account,available=true,outage=false,calls=0,time=Date.now(),sessionExpires=time+12*60*60*1000;
 const bridge=createBridge({testMode:true,stateFile,now:()=>time,fetchImpl:async(url,opts)=>{
  calls++;assert.equal(url,'http://127.0.0.1:4200/api/accounts/me');assert.equal(opts.redirect,'error');
  assert.equal(opts.headers.cookie,'redx_session='+native);
  if(outage)return new Response(JSON.stringify({error:'temporary'}),{status:503,headers:{'content-type':'application/json'}});
  return new Response(JSON.stringify(available?{account:current,amr:['pwd'],expiresMs:sessionExpires}:{error:'signed_out'}),{status:available?200:401,headers:{'content-type':'application/json'}});
 }});
 const port=await bridge.listen(0);t.after(()=>bridge.close());
 async function req(route,{method='GET',data,headers={}}={}){
  return await new Promise((resolve,reject)=>{
   const r=require('node:http').request({hostname:'127.0.0.1',port,path:'/redxai-connect'+route,method,headers:{host:'red-xai.com',...(data?{'content-type':'application/json'}:{}),...headers}},res=>{
    const chunks=[];res.on('data',b=>chunks.push(b));res.on('end',()=>{const raw=Buffer.concat(chunks).toString();let body;try{body=JSON.parse(raw);}catch{body=raw;}resolve({status:res.statusCode,body,headers:{get:name=>{const v=res.headers[name.toLowerCase()];return Array.isArray(v)?v[0]:v;}}});});
   });r.on('error',reject);r.end(data?JSON.stringify(data):undefined);
  });
 }
 async function start(){const verifier=crypto.randomBytes(32).toString('base64url');const challenge=crypto.createHash('sha256').update(verifier).digest('base64url');const r=await req('/start',{method:'POST',data:{client_id:'gendragoon',code_challenge:challenge,code_challenge_method:'S256'}});assert.equal(r.status,200);return{...r.body,verifier,request:new URL(r.body.verification_uri).hash.slice('#request='.length)};}
 async function context(job,cookie='redx_session='+native){return req('/context',{method:'POST',headers:{origin,cookie},data:{request:job.request}});}
 async function approved(){const j=await start(),c=await context(j);assert.equal(c.status,200);assert.equal(c.body.signedIn,true);const browser=c.headers.get('set-cookie').split(';')[0];const h={origin,cookie:'redx_session='+native+'; '+browser};const a=await req('/approve',{method:'POST',headers:h,data:{request:j.request,csrf:c.body.csrf,account:{id:'attacker'}}});assert.equal(a.status,200);return j;}
 async function redeem(j,verifier=j.verifier){return req('/token',{method:'POST',data:{client_id:'gendragoon',device_code:j.device_code,code_verifier:verifier}});}
 return{req,start,context,approved,redeem,bridge,time:()=>time,setAccount:a=>current=a,revokeNative:()=>available=false,setOutage:v=>outage=v,advance:ms=>time+=ms,calls:()=>calls};
}
test('identity adapter never derives account ID from email or assumes activation',()=>{
 assert.throws(()=>normalizeIdentity({email:'fixture@example.invalid',email_verified:true}),/contract/);
 assert.throws(()=>normalizeIdentity({id:'existing-id',email:'fixture@example.invalid'}),/verification/);
 assert.throws(()=>normalizeIdentity({account:{...account,active:false}}),/inactive/);
 assert.throws(()=>normalizeIdentity({account:{...account,state:'banned'}}),/inactive/);
 assert.equal(normalizeIdentity({account}).sub,account.id);
 assert.equal(normalizeIdentity({id:'verified-id',email_verified:true}).sub,'verified-id');
});
test('fixed upstream prevents forwarding site cookies to other origins',()=>{
 assert.throws(()=>createBridge({upstream:'https://attacker.example/api/accounts/me'}),/Fixed local/);
 assert.throws(()=>createBridge({publicOrigin:'https://attacker.example'}),/Reviewed/);
});
test('metadata describes the existing site, never a ready storage deployment',async t=>{const f=await fixture(t),r=await f.req('/config');assert.equal(r.status,200);assert.equal(r.body.accountSource,'/api/accounts/me');assert.equal(r.body.receiverReady,false);assert.equal(f.calls(),0);});
test('page uses no-store, CSP and no framing',async t=>{const f=await fixture(t),r=await f.req('/');assert.equal(r.status,200);assert.equal(r.headers.get('cache-control'),'no-store');assert.match(r.headers.get('content-security-policy'),/frame-ancestors 'none'/);assert.match(r.body,/same Red-XAI website/);});
test('wrong Host and browser-origin requests to native token issuance are denied',async t=>{const f=await fixture(t);assert.equal((await f.req('/config',{headers:{host:'attacker.example'}})).status,403);assert.equal((await f.req('/start',{method:'POST',headers:{origin},data:{}})).status,403);});
test('unsigned user claims cannot initiate a grant; PKCE is required',async t=>{const f=await fixture(t);assert.equal((await f.req('/start',{method:'POST',data:{client_id:'gendragoon',account}})).status,400);assert.equal(f.calls(),0);});
test('anonymous page context asks for existing site sign-in and cannot approve',async t=>{const f=await fixture(t),j=await f.start(),c=await f.context(j,'');assert.equal(c.body.signedIn,false);assert.equal(c.body.login,'/signin');assert.equal(f.calls(),0);assert.equal((await f.req('/approve',{method:'POST',headers:{origin},data:{request:j.request,csrf:'forged'}})).status,403);});
test('cross-site approval and missing CSRF are rejected',async t=>{const f=await fixture(t),j=await f.start();assert.equal((await f.req('/context',{method:'POST',headers:{origin:'https://attacker.example',cookie:'redx_session='+native},data:{request:j.request}})).status,403);const c=await f.context(j);const cookie='redx_session='+native+'; '+c.headers.get('set-cookie').split(';')[0];assert.equal((await f.req('/approve',{method:'POST',headers:{origin,cookie},data:{request:j.request,csrf:'wrong'}})).status,403);});
test('existing native account ID survives approval without copying its site session',async t=>{const f=await fixture(t),j=await f.approved(),r=await f.redeem(j);assert.equal(r.status,200);assert.equal(r.body.user.sub,account.id);assert.match(r.body.access_token,/^rxca_/);assert.ok(!JSON.stringify(r.body).includes(native));assert.ok(!JSON.stringify(r.body).includes('attacker'));const me=await f.req('/userinfo',{headers:{authorization:'Bearer '+r.body.access_token}});assert.equal(me.status,200);assert.equal(me.body.sub,account.id);assert.equal(me.body.scope,'gendragoon.receiver');assert.ok(f.calls()>=2);});
test('wrong PKCE verifier fails; valid grant is single-use',async t=>{const f=await fixture(t),j=await f.approved();assert.equal((await f.redeem(j,'x'.repeat(43))).status,400);assert.equal((await f.redeem(j)).status,200);assert.equal((await f.redeem(j)).status,400);});
test('switching website accounts before consent cannot silently link a different ID',async t=>{const f=await fixture(t),j=await f.start(),c=await f.context(j);const browser=c.headers.get('set-cookie').split(';')[0];f.setAccount({...account,id:'different-account'});const r=await f.req('/approve',{method:'POST',headers:{origin,cookie:'redx_session='+native+'; '+browser},data:{request:j.request,csrf:c.body.csrf}});assert.equal(r.status,409);});
test('issued native app session survives website sign-out until app revocation',async t=>{const f=await fixture(t),j=await f.approved(),r=await f.redeem(j);f.revokeNative();assert.equal((await f.req('/userinfo',{headers:{authorization:'Bearer '+r.body.access_token}})).status,200);const next=await f.req('/refresh',{method:'POST',data:{client_id:'gendragoon',refresh_token:r.body.refresh_token}});assert.equal(next.status,200);await f.req('/revoke',{method:'POST',data:{token:next.body.refresh_token}});assert.equal((await f.req('/userinfo',{headers:{authorization:'Bearer '+next.body.access_token}})).status,401);});
test('refresh rotates app token and logout does not call shared site logout',async t=>{const f=await fixture(t),j=await f.approved(),r=await f.redeem(j);const next=await f.req('/refresh',{method:'POST',data:{client_id:'gendragoon',refresh_token:r.body.refresh_token}});assert.equal(next.status,200);assert.notEqual(next.body.refresh_token,r.body.refresh_token);assert.equal((await f.req('/refresh',{method:'POST',data:{client_id:'gendragoon',refresh_token:r.body.refresh_token}})).status,401);assert.equal((await f.req('/revoke',{method:'POST',data:{token:next.body.refresh_token}})).status,200);assert.equal((await f.req('/userinfo',{headers:{authorization:'Bearer '+next.body.access_token}})).status,401);});
test('pending requests expire quickly while app access remains bounded to one hour',async t=>{const f=await fixture(t),j=await f.start();f.advance(300001);assert.equal((await f.context(j)).status,410);const a=await f.approved(),r=await f.redeem(a);f.advance(59*60*1000);assert.equal((await f.req('/userinfo',{headers:{authorization:'Bearer '+r.body.access_token}})).status,200);f.advance(2*60*1000);assert.equal((await f.req('/userinfo',{headers:{authorization:'Bearer '+r.body.access_token}})).status,401);});

test('explicit unverified email overrides old activation; ambiguous verification flags are insufficient',()=>{
 assert.throws(()=>normalizeIdentity({account:{...account,email_verified:false}}),/verification/);
 assert.throws(()=>normalizeIdentity({account:{...account,emailVerified:false}}),/verification/);
 assert.throws(()=>normalizeIdentity({id:'native-id',verified:true}),/verification/);
});

test('live privacy-reduced account session proves activation when verification field is omitted',()=>{
 const now=1800000000000;
 const live={account:{id:'live-session-id',email:'live@example.invalid',username:'live-user'},amr:['pwd'],expiresMs:now+60000};
 const user=normalizeIdentity(live,now);
 assert.equal(user.sub,'live-session-id');assert.equal(user.email_verified,true);
 assert.throws(()=>normalizeIdentity({...live,expiresMs:now-1},now),/verification/);
 assert.throws(()=>normalizeIdentity({account:{...live.account,emailVerified:false},amr:['pwd'],expiresMs:now+60000},now),/verification/);
 assert.throws(()=>normalizeIdentity({account:{...live.account,email_verified:false},amr:['pwd'],expiresMs:now+60000},now),/verification/);
});

test('app refresh survives website-session expiry and has its own bounded lifetime',async t=>{
 const f=await fixture(t),j=await f.approved(),r=await f.redeem(j);
 f.advance(12*60*60*1000+1);
 const afterWebsiteExpiry=await f.req('/refresh',{method:'POST',data:{client_id:'gendragoon',refresh_token:r.body.refresh_token}});
 assert.equal(afterWebsiteExpiry.status,200);
 f.advance(30*24*60*60*1000+1);
 const expired=await f.req('/refresh',{method:'POST',data:{client_id:'gendragoon',refresh_token:afterWebsiteExpiry.body.refresh_token}});
 assert.equal(expired.status,401);
});

test('temporary website-account outage blocks approval without changing the pending browser request',async t=>{
 const f=await fixture(t),j=await f.start();f.setOutage(true);const down=await f.context(j);assert.equal(down.status,503);const browser=down.headers.get('set-cookie').split(';')[0];f.setOutage(false);const c=await f.context(j,'redx_session='+native+'; '+browser);assert.equal(c.status,200);assert.equal(c.body.signedIn,true);
});

test('hashed refresh grant survives a bridge restart without browser approval',async t=>{
 const dir=await fs.mkdtemp(path.join(os.tmpdir(),'redx-bridge-state-'));
 const stateFile=path.join(dir,'app-grants.json');
 t.after(()=>fs.rm(dir,{recursive:true,force:true}));
 const first=await fixture(t,{stateFile});
 const job=await first.approved(),issued=await first.redeem(job);
 assert.equal(issued.status,200);assert.match(issued.body.refresh_token,/^rxcr_/);
 const stored=JSON.parse(await fs.readFile(stateFile,'utf8'));
 assert.equal(stored.schema,2);assert.equal(stored.grants.length,1);
 assert.ok(!JSON.stringify(stored).includes(issued.body.refresh_token));
 assert.ok(!JSON.stringify(stored).includes(native));
 const second=createBridge({testMode:true,stateFile,fetchImpl:async()=>{throw new Error('website must not be called for refresh');}});
 const port=await second.listen(0);t.after(()=>second.close());
 const response=await new Promise((resolve,reject)=>{
  const req=http.request({hostname:'127.0.0.1',port,path:'/redxai-connect/refresh',method:'POST',
   headers:{host:'red-xai.com','content-type':'application/json'}},res=>{
    const chunks=[];res.on('data',b=>chunks.push(b));res.on('end',()=>{const raw=Buffer.concat(chunks).toString();resolve({status:res.statusCode,body:JSON.parse(raw)});});
  });req.on('error',reject);req.end(JSON.stringify({client_id:'gendragoon',refresh_token:issued.body.refresh_token}));
 });
 assert.equal(response.status,200);assert.equal(response.body.user.sub,account.id);
 assert.notEqual(response.body.refresh_token,issued.body.refresh_token);
 const after=JSON.parse(await fs.readFile(stateFile,'utf8'));
 assert.equal(after.grants.length,1);assert.ok(!JSON.stringify(after).includes(response.body.refresh_token));
});

test('verification URL stays standard for Auth CLI and uses native compatibility path otherwise',async t=>{
 const f=await fixture(t);
 const verifier=crypto.randomBytes(32).toString('base64url');
 const challenge=crypto.createHash('sha256').update(verifier).digest('base64url');
 const payload={client_id:'gendragoon',code_challenge:challenge,code_challenge_method:'S256'};
 const cli=await f.req('/start',{method:'POST',headers:{'user-agent':'REDXAI-Auth-CLI/0.3'},data:payload});
 assert.equal(cli.status,200);
 assert.equal(new URL(cli.body.verification_uri).pathname,'/redxai-connect/');
 const native=await f.req('/start',{method:'POST',headers:{'user-agent':'GenDragoon Cloud SSD/0.18'},data:payload});
 assert.equal(native.status,200);
 assert.equal(new URL(native.body.verification_uri).pathname,'/redxai-connectx');
 assert.equal((await f.req('/../redxai-connectx')).status,400);
});
