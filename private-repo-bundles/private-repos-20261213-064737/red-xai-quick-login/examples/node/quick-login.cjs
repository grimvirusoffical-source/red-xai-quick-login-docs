'use strict';
// Public PKCE example. Usage: RXQL_CLIENT_ID=my-app node quick-login.cjs
// For confidential SERVER clients only, set RXQL_CLIENT_KEY in the server environment.
// Never ship confidential keys to an end-user application.
const crypto=require('node:crypto'),{execFile}=require('node:child_process');
const clientId=process.env.RXQL_CLIENT_ID||'vortex';
const key=process.env.RXQL_CLIENT_KEY||'';
const base='https://red-xai.com/redxai-connect';
const pause=ms=>new Promise(resolve=>setTimeout(resolve,ms));
async function call(route,body,method='POST'){
 const response=await fetch(base+'/'+route,{
  method,redirect:'error',headers:{accept:'application/json',
   ...(method==='POST'?{'content-type':'application/json'}:{}),
   ...(key?{'x-redxai-client-key':key}:{})},
  ...(method==='POST'?{body:JSON.stringify(body)}:{})
 });
 const result=await response.json();
 if(response.status===428||response.status===429)return{pending:true,slow:response.status===429};
 if(!response.ok)throw Error('Quick Login rejected '+route+': '+(result.error||response.status));
 return result;
}
function safeUrl(raw){
 const u=new URL(raw);
 if(u.origin!=='https://red-xai.com'||!['/redxai-connect','/redxai-connect/','/redxai-connectx'].includes(u.pathname)
  ||!/^#request=[A-Za-z0-9_-]{43}$/.test(u.hash))throw Error('Unsafe approval URL');
 return u.href;
}
function openDefault(url){
 let command,args;
 if(process.platform==='darwin'){command='/usr/bin/open';args=[url]}
 else if(process.platform==='win32'){command='rundll32.exe';args=['url.dll,FileProtocolHandler',url]}
 else{command='xdg-open';args=[url]}
 execFile(command,args,{windowsHide:true},err=>{if(err)console.log('Open this URL manually:',url)});
}
async function main(){
 const verifier=crypto.randomBytes(32).toString('base64url');
 const challenge=crypto.createHash('sha256').update(verifier).digest('base64url');
 const job=await call('start',{client_id:clientId,code_challenge:challenge,code_challenge_method:'S256'});
 const approval=safeUrl(job.verification_uri);
 console.log('Compare approval code in browser:',job.user_code);
 openDefault(approval);
 const endsAt=Date.now()+Math.min(job.expires_in,300)*1000;
 let delay=Math.max(2,Math.min(10,job.interval))*1000;
 while(Date.now()<endsAt){
  await pause(delay);
  const result=await call('token',{client_id:clientId,device_code:job.device_code,code_verifier:verifier});
  if(result.pending){if(result.slow)delay=Math.min(delay+1000,10000);continue}
  if(result.issuer!=='https://red-xai.com'||result.client_id!==clientId||!result.user?.email_verified||
     typeof result.user.sub!=='string'||!result.user.sub)throw Error('Invalid account identity');
  console.log('Connected existing Red-XAI account:',result.user.sub);
  console.log('Scope:',result.scope,'Remember device:',result.remember_device,'Trust expires:',result.trusted_until_ms);
  // App implementation: persist refresh token securely ONLY if remember_device=true.
  // This standalone example deliberately keeps it in process memory and does not print tokens.
  return;
 }
 throw Error('Approval request expired');
}
main().catch(error=>{console.error(error.message);process.exitCode=1});
