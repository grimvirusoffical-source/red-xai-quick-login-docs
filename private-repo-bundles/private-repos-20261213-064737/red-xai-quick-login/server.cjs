'use strict';
// App authorization adapter, not another account/password database.
// Only the deployed site's /api/accounts/me can establish an identity.
const http=require('node:http'),crypto=require('node:crypto'),fs=require('node:fs'),path=require('node:path');
const PREFIX='/redxai-connect',COMPAT_PREFIX='/redxai-connectx',PROTOCOL='redx-site-session-v1',ACCESS_TTL_MS=60*60*1000,APP_SESSION_TTL_MS=30*24*60*60*1000;
const token=()=>crypto.randomBytes(32).toString('base64url');
const hash=s=>crypto.createHash('sha256').update(s).digest('hex');
const SESSION=/^rxs1\.[A-Za-z0-9_-]{22}\.[A-Za-z0-9_-]{43}$/;
const CLIENT_ID=/^[a-z][a-z0-9-]{2,49}$/;
const ADMIN_NAMES=new Set(['vortex','gendragoon','bridge']);
const BUILTIN_APPS=[
 {id:'gendragoon',name:'GenDragoon Cloud SSD',scope:'gendragoon.receiver',kind:'public',firstParty:true},
 {id:'vortex',name:'Red-XAI Vortex',scope:'vortex.app',kind:'public',firstParty:true},
 {id:'bridge',name:'Red-XAI Bridge',scope:'bridge.app',kind:'public',firstParty:true}
];
const apiKey=()=> 'rxql_sk_'+token();
const trustMode=b=>{
 if(b===undefined)return {mode:'30days',days:30,remember:true}; // backwards compatible native clients
 if(!b||typeof b!=='object'||Array.isArray(b))throw new AuthError('invalid_device_trust');
 const mode=b.mode;
 if(mode==='no')return{mode,days:0,remember:false};
 if(mode==='indefinitely')return{mode,until:Number.MAX_SAFE_INTEGER,remember:true};
 let days;
 if(mode==='5days')days=5;
 else if(mode==='20days')days=20;
 else if(mode==='30days')days=30;
 else if(mode==='custom'){
  days=b.days;
  if(!Number.isSafeInteger(days)||days<1||days>3650)throw new AuthError('custom_days_out_of_range');
 }else throw new AuthError('invalid_device_trust');
 return{mode,days,remember:true};
};
const validKey=v=> typeof v==='string'&&/^rxql_sk_[A-Za-z0-9_-]{43}$/.test(v);
function keyMatches(app,key){
 if(!app||app.revoked)return false;
 if(app.kind==='public')return key===undefined || key==='';
 if(!validKey(key)||!/^[a-f0-9]{64}$/.test(app.keyHash||''))return false;
 return crypto.timingSafeEqual(Buffer.from(hash(key),'hex'),Buffer.from(app.keyHash,'hex'));
}

class AuthError extends Error{constructor(code,status=400){super(code);this.code=code;this.status=status;}}
function cookie(headers,name){const parts=(headers.cookie||'').split(';').map(x=>x.trim()).filter(x=>x.startsWith(name+'='));if(parts.length!==1)return '';try{return decodeURIComponent(parts[0].slice(name.length+1));}catch{return '';}}
function normalizeIdentity(data,nowMs=Date.now()){
 const a=data&&(data.account||data);
 if(!a||typeof a!=='object'||Array.isArray(a)||typeof a.id!=='string'||!a.id||a.id.length>200||/[\x00-\x20]/.test(a.id))throw new AuthError('identity_contract_unverified',503);
 if(data.active===false||a.active===false||a.disabled===true||a.banned===true||a.deleted===true||(a.state!==undefined&&!['active','activated'].includes(a.state))||(a.status!==undefined&&!['active','activated'].includes(a.status)))throw new AuthError('account_inactive',401);
 // Explicit negative verification always wins. The live built-in RedX /api/accounts/me
 // intentionally omits emailVerified, but only returns an account for a valid site
 // session. Treat that active, unexpired session as verification evidence rather than
 // falsely rejecting every real user just because the privacy-reduced profile omits it.
 if(a.email_verified===false||a.emailVerified===false)throw new AuthError('email_verification_required_or_unknown',403);
 const explicit=a.email_verified===true||a.emailVerified===true||(Number.isSafeInteger(a.activatedMs)&&a.activatedMs>0);
 const activeSiteSession=data.account===a&&Array.isArray(data.amr)&&Number.isFinite(data.expiresMs)&&data.expiresMs>nowMs;
 if(!explicit&&!activeSiteSession)throw new AuthError('email_verification_required_or_unknown',403);
 const user={sub:a.id,email_verified:true};for(const key of ['email','username'])if(typeof a[key]==='string'&&a[key].length<=254)user[key]=a[key];
 if(Number.isFinite(data.expiresMs)&&data.expiresMs>nowMs)Object.defineProperty(user,'__siteSessionExpiresMs',{value:data.expiresMs,enumerable:false,writable:false});
 return user;
}
async function boundedJSON(response,max=32768){
 if(!(response.headers.get('content-type')||'').toLowerCase().includes('application/json'))throw new AuthError('upstream_not_json',503);
 const chunks=[];let size=0;for await(const b of response.body){size+=b.length;if(size>max)throw new AuthError('upstream_too_large',503);chunks.push(Buffer.from(b));}
 try{return JSON.parse(Buffer.concat(chunks).toString('utf8'));}catch{throw new AuthError('invalid_json');}
}
async function body(req){
 if(!String(req.headers['content-type']||'').toLowerCase().startsWith('application/json'))throw new AuthError('json_required',415);
 const chunks=[];let size=0;for await(const b of req){size+=b.length;if(size>8192)throw new AuthError('body_too_large',413);chunks.push(b);}
 try{const d=JSON.parse(Buffer.concat(chunks).toString());if(!d||typeof d!=='object'||Array.isArray(d))throw Error();return d;}catch{throw new AuthError('invalid_json');}
}
function createBridge({publicOrigin='https://red-xai.com',upstream='http://127.0.0.1:4200/api/accounts/me',fetchImpl=fetch,now=Date.now,testMode=false,stateFile=null}={}){
 const origin=new URL(publicOrigin);
 if(origin.origin!==publicOrigin||origin.username||origin.password||(!testMode&&publicOrigin!=='https://red-xai.com'))throw new Error('Reviewed public origin required');
 if(upstream!=='http://127.0.0.1:4200/api/accounts/me')throw new Error('Fixed local website account API required');
 if(!testMode&&!stateFile)throw new Error('REDXAI_QUICK_STATE is required in production: persistent app registration and sessions');
 const jobs=new Map(),publicJobs=new Map(),access=new Map(),refresh=new Map(),sessions=new Set();
 const apps=new Map(BUILTIN_APPS.map(app=>[app.id,{...app}]));
 const developerCSRF=new Map();
 const browserCookie=testMode?'redx_cli_browser':'__Host-redx_cli_browser';
 const persistentPath=stateFile?path.resolve(stateFile):null;
 let startBudget={at:now(),count:0},persisting=false;
 const assets=new Map(['index.html','app.js','style.css','developer.html','developer.js','ux.js','ux.css','notifications-sw.js'].map(n=>[n,fs.readFileSync(path.join(__dirname,'web',n))]));
 function safeUser(user){const out={sub:user.sub,email_verified:true};for(const key of ['email','username'])if(typeof user[key]==='string'&&user[key].length<=254)out[key]=user[key];return out;}
 function prepareStateFile(){
  if(!persistentPath)return;
  const dir=path.dirname(persistentPath);fs.mkdirSync(dir,{recursive:true,mode:0o700});
  const dst=fs.lstatSync(dir);if(!dst.isDirectory()||dst.isSymbolicLink()||(!testMode&&(dst.mode&0o077)))throw new Error('Unsafe app-session state directory');
  try{const st=fs.lstatSync(persistentPath);if(!st.isFile()||st.isSymbolicLink()||(!testMode&&(st.mode&0o077)))throw new Error('Unsafe app-session state file');}
  catch(e){if(e.code!=='ENOENT')throw e;}
 }
 function persist(){
  if(!persistentPath||persisting)return;
  persisting=true;
  try{
   const grants=[];for(const [key,s] of refresh)if(!s.revoked&&s.remember!==false&&s.until>now()&&/^[a-f0-9]{64}$/.test(key))grants.push({hash:key,user:safeUser(s.user),until:s.until,clientID:s.clientID,scope:s.scope,sessionID:s.id});
   const registered=[...apps.values()].filter(a=>!a.firstParty).map(a=>({id:a.id,name:a.name,scope:a.scope,kind:a.kind,owner:a.owner,keyHash:a.keyHash||'',revoked:!!a.revoked}));
   const tmp=persistentPath+'.'+crypto.randomBytes(8).toString('hex')+'.tmp';
   const fd=fs.openSync(tmp,'wx',0o600);
   try{fs.writeFileSync(fd,JSON.stringify({schema:2,grants,apps:registered})+'\n');fs.fsyncSync(fd);}finally{fs.closeSync(fd);}
   fs.renameSync(tmp,persistentPath);
   // The file is fsynced before rename. Only POSIX permits a directory fsync;
   // Windows rejects opening a directory with EPERM, otherwise failing login.
   if(process.platform!=='win32'){
    const dd=fs.openSync(path.dirname(persistentPath),'r');try{fs.fsyncSync(dd);}finally{fs.closeSync(dd);}
   }
  }finally{persisting=false;}
 }
 function restorePersistent(){
  if(!persistentPath)return;
  prepareStateFile();
  let parsed;try{parsed=JSON.parse(fs.readFileSync(persistentPath,'utf8'));}catch(e){if(e.code==='ENOENT')return;throw new Error('Invalid app-session state file');}
  if(![1,2].includes(parsed?.schema)||!Array.isArray(parsed.grants))throw new Error('Invalid app-session state schema');
  if(parsed.schema===2){
   if(!Array.isArray(parsed.apps))throw new Error('Invalid registered apps state');
   for(const a of parsed.apps){
    if(!a||!CLIENT_ID.test(a.id)||ADMIN_NAMES.has(a.id)||typeof a.owner!=='string'||!a.owner||typeof a.name!=='string'||a.name.length>80||a.scope!=='profile.read'||!['public','confidential'].includes(a.kind)||a.kind==='confidential'&&!/^[a-f0-9]{64}$/.test(a.keyHash||'')){
     throw new Error('Invalid persisted developer app');
    }
    if(apps.has(a.id))throw new Error('Duplicate persisted app');
    apps.set(a.id,{id:a.id,name:a.name,scope:a.scope,kind:a.kind,owner:a.owner,keyHash:a.keyHash||'',revoked:a.revoked===true,firstParty:false});
   }
  }
  for(const g of parsed.grants){
   if(!g||!/^[a-f0-9]{64}$/.test(g.hash||'')||!Number.isSafeInteger(g.until)||g.until<=now()||g.until>Number.MAX_SAFE_INTEGER)continue;
   if(!g.user||typeof g.user.sub!=='string'||!g.user.sub||g.user.email_verified!==true)continue;
   const clientID=g.clientID||'gendragoon',app=apps.get(clientID);
   if(!app||app.revoked||g.scope&&g.scope!==app.scope)continue;
   const sess={id:g.sessionID||token(),user:safeUser(g.user),until:g.until,revoked:false,clientID,scope:app.scope,remember:true};
   refresh.set(g.hash,sess);sessions.add(sess);
  }
 }
 function tidy(){
  const time=now();let changed=false;for(const [k,t] of developerCSRF)if(t.until<=time)developerCSRF.delete(k);
  for(const [k,j] of jobs)if(j.until<=time){j.cookie='';jobs.delete(k);publicJobs.delete(j.id);}
  for(const [k,t] of access)if(t.until<=time||t.session.revoked)access.delete(k);
  for(const [k,s] of refresh)if(s.until<=time||s.revoked){refresh.delete(k);changed=true;}
  for(const s of sessions)if(s.until<=time||s.revoked){s.revoked=true;sessions.delete(s);}
  if(changed)persist();
 }
 restorePersistent();
 const timer=setInterval(tidy,30000);timer.unref();
 async function identify(session){
  if(!SESSION.test(session))throw new AuthError('sign_in_required',401);
  let r;try{r=await fetchImpl(upstream,{headers:{accept:'application/json',cookie:'redx_session='+encodeURIComponent(session)},redirect:'error',signal:AbortSignal.timeout(8000)});}catch{throw new AuthError('existing_account_service_unavailable',503);}
  if(r.status===401||r.status===403)throw new AuthError('sign_in_required',401);
  if(!r.ok)throw new AuthError('existing_account_service_unavailable',503);
  const data=await boundedJSON(r);
  const user=normalizeIdentity(data,now());
  Object.defineProperty(user,'__secondFactor',{value:Array.isArray(data.amr)&&data.amr.some(m=>['otp','sms','totp','call','mfa'].includes(m)),enumerable:false});
  return user;
 }
 function send(res,status,data){res.writeHead(status,{'content-type':'application/json; charset=utf-8'});res.end(JSON.stringify(data));}
 function requireBrowser(req){if(req.headers.origin!==publicOrigin)throw new AuthError('cross_origin_refused',403);if(req.headers['sec-fetch-site']&&req.headers['sec-fetch-site']!=='same-origin')throw new AuthError('cross_site_refused',403);}
 function requireNative(req){if(req.headers.origin)throw new AuthError('native_request_required',403);}
 function issue(s){const a='rxca_'+token(),r='rxcr_'+token(),until=Math.min(now()+ACCESS_TTL_MS,s.until);
  access.set(hash(a),{session:s,until});refresh.set(hash(r),s);persist();
  return{access_token:a,refresh_token:r,token_type:'Bearer',expires_in:Math.max(0,Math.floor((until-now())/1000)),remember_device:s.remember!==false,
   scope:s.scope,client_id:s.clientID,issuer:publicOrigin,protocol:PROTOCOL,user:safeUser(s.user)};}
 async function revalidate(s){
  if(!s||s.revoked||s.until<=now())throw new AuthError('invalid_token',401);
  const app=apps.get(s.clientID);
  if(!app||app.revoked||app.scope!==s.scope)throw new AuthError('client_revoked',401);
  return s.user;
 }
 function revokeApp(appID){
  for(const j of jobs.values())if(j.clientID===appID)j.until=0;
  for(const sess of sessions)if(sess.clientID===appID)sess.revoked=true;
  for(const [k,v] of access)if(v.session.clientID===appID)access.delete(k);
  for(const [k,v] of refresh)if(v.clientID===appID)refresh.delete(k);
  tidy();persist();
 }
 function developerSession(req){
  const userHash=hash(cookie(req.headers,'redx_session'));
  const csrf=developerCSRF.get(userHash);
  if(!csrf||csrf.until<=now())throw new AuthError('developer_session_expired',401);
  return csrf;
 }
 async function authorizeDeveloper(req, b){
  requireBrowser(req);
  const state=developerSession(req);
  if(typeof b.csrf!=='string'||!crypto.timingSafeEqual(Buffer.from(hash(b.csrf),'hex'),Buffer.from(state.csrfHash,'hex')))throw new AuthError('csrf_invalid',403);
  const user=await identify(cookie(req.headers,'redx_session'));
  if(user.sub!==state.owner)throw new AuthError('account_changed',403);
  return user;
 }
 function cleanApp(a){return{id:a.id,name:a.name,scope:a.scope,kind:a.kind,revoked:!!a.revoked,firstParty:!!a.firstParty};}
 function authorizedSession(req){
  const cookieValue=cookie(req.headers,'redx_session');
  if(!SESSION.test(cookieValue))throw new AuthError('sign_in_required',401);
  return hash(cookieValue);
 }
 function secureSessionHint(req){
  const v=cookie(req.headers,'redx_session');
  return SESSION.test(v)?hash(v).slice(0,24):'';
 }
 const server=http.createServer(async(req,res)=>{
  res.setHeader('cache-control','no-store');res.setHeader('pragma','no-cache');res.setHeader('x-content-type-options','nosniff');res.setHeader('referrer-policy','no-referrer');res.setHeader('x-frame-options','DENY');
  res.setHeader('content-security-policy',"default-src 'none'; script-src 'self'; style-src 'self'; img-src 'self'; connect-src 'self'; frame-ancestors 'none'; base-uri 'none'; form-action 'none'");
  try{
   tidy();if(req.headers.host!==origin.host)throw new AuthError('wrong_host',403);
   if(req.url.length>2048||req.url.includes('%')||req.url.includes('\\')||req.url.includes('..'))throw new AuthError('invalid_path');
   const u=new URL(req.url,publicOrigin),route=u.pathname;if(u.search)throw new AuthError('query_not_supported');
   if(req.method==='GET'&&[PREFIX,PREFIX+'/',COMPAT_PREFIX,COMPAT_PREFIX+'/',PREFIX+'/app.js',PREFIX+'/style.css'].includes(route)){
    const f=route.endsWith('.js')?'app.js':route.endsWith('.css')?'style.css':'index.html';res.writeHead(200,{'content-type':f.endsWith('.js')?'text/javascript; charset=utf-8':f.endsWith('.css')?'text/css; charset=utf-8':'text/html; charset=utf-8'});return res.end(assets.get(f));
   }
   if(req.method==='GET'&&route===PREFIX+'/config')return send(res,200,{
     service:'Red-XAI Quick Login',protocol:PROTOCOL,issuer:publicOrigin,client_id:'gendragoon',
     supported_clients:['gendragoon','vortex','bridge'],accountSource:'/api/accounts/me',
     siteLogin:'/signin',siteRegistration:'/signup',receiverReady:false,scope:'gendragoon.receiver'});
   if(req.method==='GET'&&route===PREFIX+'/healthz')return send(res,200,{ok:true,service:'red-xai-quick-login'});
   if(req.method==='GET'&&route===PREFIX+'/ux.js'){
    res.writeHead(200,{'content-type':'text/javascript; charset=utf-8'});
    return res.end(assets.get('ux.js'));
   }
   if(req.method==='GET'&&route===PREFIX+'/ux.css'){
    res.writeHead(200,{'content-type':'text/css; charset=utf-8'});
    return res.end(assets.get('ux.css'));
   }
   if(req.method==='POST'&&route===PREFIX+'/session/status'){
    requireBrowser(req);
    await body(req);
    try {
     const current=await identify(cookie(req.headers,'redx_session'));
     return send(res,200,{signedIn:true,user:safeUser(current),loginId:secureSessionHint(req),
       cookieRequired:'essential website session cookies',optionalCookies:false});
    }catch(e){
     if(e instanceof AuthError&&e.status===401)return send(res,200,{signedIn:false});
     throw e;
    }
   }
   if(req.method==='POST'&&route===PREFIX+'/device/list'){
    requireBrowser(req);await body(req);
    const current=await identify(cookie(req.headers,'redx_session'));
    const list=[...sessions].filter(x=>!x.revoked&&x.user.sub===current.sub).map(x=>({
      device_id:x.id,client_id:x.clientID,scope:x.scope,
      expires_ms:x.until===Number.MAX_SAFE_INTEGER?null:x.until,
      remember_device:x.remember!==false
    }));
    return send(res,200,{devices:list});
   }
   if(req.method==='POST'&&route===PREFIX+'/device/revoke'){
    const b=await body(req);
    const current=await authorizeDeveloper(req,b);
    if(typeof b.device_id!=='string'||b.device_id.length<10||b.device_id.length>60)throw new AuthError('invalid_device');
    let count=0;for(const x of sessions)if(x.id===b.device_id&&x.user.sub===current.sub){x.revoked=true;count++;}
    if(!count)throw new AuthError('device_not_found',404);
    tidy();persist();return send(res,200,{ok:true});
   }
   if(req.method==='GET'&&route===PREFIX+'/developer') {
    res.writeHead(200,{'content-type':'text/html; charset=utf-8'});
    return res.end(assets.get('developer.html'));
   }
   if(req.method==='GET'&&route===PREFIX+'/developer/app.js'){
    res.writeHead(200,{'content-type':'text/javascript; charset=utf-8'});
    return res.end(assets.get('developer.js'));
   }
   if(req.method==='POST'&&route===PREFIX+'/developer/session'){
    requireBrowser(req);
    await body(req);
    const user=await identify(cookie(req.headers,'redx_session'));
    const csrf=token(), until=now()+10*60*1000;
    developerCSRF.set(hash(cookie(req.headers,'redx_session')),{owner:user.sub,csrfHash:hash(csrf),until});
    const own=[...apps.values()].filter(a=>a.owner===user.sub).map(cleanApp);
    return send(res,200,{csrf,user:safeUser(user),requires2FA:!user.__secondFactor,apps:own});
   }
   if(req.method==='POST'&&route===PREFIX+'/developer/register'){
    const b=await body(req),user=await authorizeDeveloper(req,b);
    if(typeof b.id!=='string'||!CLIENT_ID.test(b.id)||ADMIN_NAMES.has(b.id)||apps.has(b.id)||typeof b.name!=='string'||b.name.trim().length<3||b.name.length>80||!['public','confidential'].includes(b.kind))throw new AuthError('invalid_app_registration');
    if([...apps.values()].filter(a=>a.owner===user.sub&&!a.revoked).length>=10)throw new AuthError('app_quota_exceeded',429);
    if(b.kind==='confidential'&&!user.__secondFactor)throw new AuthError('mfa_required_for_keys',403);
    const secret=b.kind==='confidential'?apiKey():null;
    const app={id:b.id,name:b.name.trim(),kind:b.kind,scope:'profile.read',owner:user.sub,keyHash:secret?hash(secret):'',revoked:false,firstParty:false};
    apps.set(app.id,app);persist();return send(res,201,{app:cleanApp(app),api_key:secret});
   }
   if(req.method==='POST'&&route===PREFIX+'/developer/rotate'){
    const b=await body(req),user=await authorizeDeveloper(req,b),app=apps.get(b.id);
    if(!app||app.owner!==user.sub||app.revoked||app.firstParty||app.kind!=='confidential')throw new AuthError('app_not_found',404);
    if(!user.__secondFactor)throw new AuthError('mfa_required_for_keys',403);
    const secret=apiKey();app.keyHash=hash(secret);revokeApp(app.id);persist();
    return send(res,200,{app:cleanApp(app),api_key:secret});
   }
   if(req.method==='POST'&&route===PREFIX+'/developer/revoke'){
    const b=await body(req),user=await authorizeDeveloper(req,b),app=apps.get(b.id);
    if(!app||app.owner!==user.sub||app.revoked||app.firstParty)throw new AuthError('app_not_found',404);
    app.revoked=true;revokeApp(app.id);persist();return send(res,200,{ok:true,app:cleanApp(app)});
   }
   if(req.method==='POST'&&route===PREFIX+'/start'){
    requireNative(req);const b=await body(req);
    if(!apps.has(b.client_id)||apps.get(b.client_id).revoked||b.code_challenge_method!=='S256'||typeof b.code_challenge!=='string'||!/^[A-Za-z0-9_-]{43}$/.test(b.code_challenge))throw new AuthError('invalid_client_or_pkce');
    if(now()-startBudget.at>60000)startBudget={at:now(),count:0};if(++startBudget.count>30||jobs.size>=100||sessions.size>=1000)throw new AuthError('rate_limited',429);
    const device=token(),id=token(),code=crypto.randomBytes(4).toString('hex').toUpperCase();
    const app=apps.get(b.client_id);const j={id,challenge:b.code_challenge,until:now()+300000,approved:false,poll:0,code,clientID:app.id,scope:app.scope,clientName:app.name};jobs.set(hash(device),j);publicJobs.set(id,j);
    const nativeCompat=!/^REDXAI-Auth-CLI\//i.test(String(req.headers['user-agent']||''));
    const verifyPath=nativeCompat?COMPAT_PREFIX:PREFIX+'/';
    return send(res,200,{device_code:device,user_code:code,verification_uri:publicOrigin+verifyPath+'#request='+id,expires_in:300,interval:3,protocol:PROTOCOL});
   }
   if(req.method==='POST'&&route===PREFIX+'/context'){
    requireBrowser(req);const b=await body(req),j=publicJobs.get(b.request);if(!j||j.until<=now()||j.approved)throw new AuthError('request_expired',410);
    let bc=cookie(req.headers,browserCookie);if(!/^[A-Za-z0-9_-]{43}$/.test(bc)){bc=token();res.setHeader('set-cookie',browserCookie+'='+bc+'; Path=/; HttpOnly; SameSite=Strict; Max-Age=300'+(testMode?'':'; Secure'));}
    if(j.browser&&j.browser!==hash(bc))throw new AuthError('request_in_another_browser',409);j.browser=hash(bc);j.csrf=token();
    let user;try{user=await identify(cookie(req.headers,'redx_session'));}catch(e){if(e.status===401)return send(res,200,{signedIn:false,code:j.code,clientName:j.clientName,scope:j.scope,login:'/signin',register:'/signup'});throw e;}
    j.subject=user.sub;return send(res,200,{signedIn:true,user,code:j.code,clientName:j.clientName,csrf:j.csrf,scope:j.scope});
   }
   if(req.method==='POST'&&route===PREFIX+'/approve'){
    requireBrowser(req);const b=await body(req),j=publicJobs.get(b.request);if(!j||j.until<=now()||j.approved)throw new AuthError('request_expired',410);
    if(!j.browser||j.browser!==hash(cookie(req.headers,browserCookie))||typeof b.csrf!=='string'||b.csrf!==j.csrf)throw new AuthError('csrf_invalid',403);
    const nativeCookie=cookie(req.headers,'redx_session'),user=await identify(nativeCookie);if(!j.subject||user.sub!==j.subject)throw new AuthError('account_changed_reload',409);
    const trust=trustMode(b.trust);
    const until=trust.mode==='indefinitely'?Number.MAX_SAFE_INTEGER
      :(trust.mode==='no'?now()+ACCESS_TTL_MS:now()+trust.days*24*60*60*1000);
    j.trust={mode:trust.mode,until,remember:trust.remember};
    j.cookie=nativeCookie;j.user=user;j.approved=true;j.until=Math.min(j.until,now()+60000);return send(res,200,{approved:true,clientName:j.clientName});
   }
   if(req.method==='POST'&&route===PREFIX+'/token'){
    requireNative(req);const b=await body(req);if(!apps.has(b.client_id)||typeof b.device_code!=='string'||!/^[A-Za-z0-9_-]{43}$/.test(b.device_code)||typeof b.code_verifier!=='string'||!/^[A-Za-z0-9._~-]{43,128}$/.test(b.code_verifier))throw new AuthError('invalid_grant');
    const key=hash(b.device_code),j=jobs.get(key),app=apps.get(b.client_id);
    if(!j||j.until<=now()||j.redeeming||j.clientID!==b.client_id||!keyMatches(app,req.headers['x-redxai-client-key']))throw new AuthError('expired_or_used_grant');
    if(crypto.createHash('sha256').update(b.code_verifier).digest('base64url')!==j.challenge)throw new AuthError('invalid_grant');
    if(!j.approved){if(j.poll&&now()-j.poll<2000)throw new AuthError('slow_down',429);j.poll=now();return send(res,428,{error:'authorization_pending'});}
    j.redeeming=true;try{const user=await identify(j.cookie);if(user.sub!==j.user.sub)throw new AuthError('account_changed',401);const trust=j.trust||{mode:'30days',remember:true,until:now()+APP_SESSION_TTL_MS};
    const s={id:token(),user:safeUser(user),until:trust.until,remember:trust.remember,revoked:false,clientID:j.clientID,scope:j.scope};
    sessions.add(s);
    return send(res,200,{...issue(s),remember_device:s.remember,
      trusted_until_ms:s.until===Number.MAX_SAFE_INTEGER?null:s.until,trust_mode:trust.mode});}finally{j.cookie='';jobs.delete(key);publicJobs.delete(j.id);}
   }
   if(req.method==='GET'&&route===PREFIX+'/userinfo'){
    requireNative(req);const bearer=req.headers.authorization||'';if(!/^Bearer rxca_[A-Za-z0-9_-]{43}$/.test(bearer))throw new AuthError('invalid_token',401);
    const a=access.get(hash(bearer.slice(7)));if(!a||a.until<=now())throw new AuthError('invalid_token',401);const user=await revalidate(a.session);
    return send(res,200,{...user,issuer:publicOrigin,client_id:a.session.clientID,scope:a.session.scope,protocol:PROTOCOL});
   }
   if(req.method==='POST'&&route===PREFIX+'/refresh'){
    requireNative(req);const b=await body(req);if(!apps.has(b.client_id)||typeof b.refresh_token!=='string'||!/^rxcr_[A-Za-z0-9_-]{43}$/.test(b.refresh_token))throw new AuthError('invalid_grant');
    const key=hash(b.refresh_token),s=refresh.get(key),app=apps.get(b.client_id);
    if(!s||s.refreshing||s.clientID!==b.client_id||!keyMatches(app,req.headers['x-redxai-client-key']))throw new AuthError('invalid_grant',401);s.refreshing=true;
    try{await revalidate(s);refresh.delete(key);s.refreshing=false;return send(res,200,issue(s));}
    catch(e){s.refreshing=false;if(!(e instanceof AuthError&&e.status===503))refresh.delete(key);throw e;}
   }
   if(req.method==='POST'&&route===PREFIX+'/revoke'){
    requireNative(req);const b=await body(req);if(typeof b.token==='string'&&b.token.length<100){const key=hash(b.token),s=refresh.get(key)||access.get(key)?.session;if(s){s.revoked=true;}if(refresh.delete(key))persist();tidy();}return send(res,200,{ok:true});
   }
   throw new AuthError('not_found',404);
  }catch(e){if(!res.headersSent)send(res,e instanceof AuthError?e.status:503,{error:e instanceof AuthError?e.code:'service_unavailable'});else res.destroy();}
 });
 server.requestTimeout=15000;server.headersTimeout=10000;server.maxHeadersCount=30;
 return{server,async listen(port=17774){await new Promise((ok,bad)=>{server.once('error',bad);server.listen(port,'127.0.0.1',ok);});return server.address().port;},async close(){clearInterval(timer);server.closeIdleConnections?.();await new Promise(ok=>server.close(ok));}};
}
if(require.main===module){const b=createBridge({stateFile:process.env.REDXAI_QUICK_STATE||process.env.REDX_SITE_BRIDGE_STATE||undefined});b.listen(Number(process.env.REDXAI_QUICK_PORT||process.env.REDX_SITE_BRIDGE_PORT||17774)).then(()=>console.log('Red-XAI existing-account adapter listening on loopback; the account source is the existing website.'));for(const s of ['SIGTERM','SIGINT'])process.once(s,()=>b.close().then(()=>process.exit(0)));}
module.exports={createBridge,normalizeIdentity,AuthError,PROTOCOL,PREFIX,COMPAT_PREFIX};
