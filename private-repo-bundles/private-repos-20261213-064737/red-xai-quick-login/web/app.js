'use strict';
const el=id=>document.getElementById(id);
const requestFromLink=new URLSearchParams(location.hash.slice(1)).get('request');
let request=requestFromLink;
try {
 if(/^[A-Za-z0-9_-]{43}$/.test(requestFromLink||''))sessionStorage.setItem('rxql.pendingApproval',requestFromLink);
 else request=sessionStorage.getItem('rxql.pendingApproval');
} catch {}
history.replaceState(null,'',location.pathname);

let csrf='',busy=false;
const messages={sign_in_required:'Sign in on the existing Red-XAI website first.',email_verification_required_or_unknown:'Verify your Red-XAI email before approving this app.',identity_contract_unverified:'The site could not verify your account.',request_expired:'This connection expired. Start quick login in your application again.',request_in_another_browser:'Open the request in the same browser.',account_changed_reload:'Your account changed. Reload this request before approving.'};
async function post(route,data){const r=await fetch('/redxai-connect/'+route,{method:'POST',credentials:'same-origin',redirect:'error',headers:{'content-type':'application/json'},body:JSON.stringify(data)});const d=await r.json();if(!r.ok)throw Error(messages[d.error]||'Approval failed ('+(d.error||r.status)+').');return d;}
async function check(){if(busy)return;busy=true;el('error').textContent='';el('approve').hidden=true;el('device-trust').hidden=true;try{if(!/^[A-Za-z0-9_-]{43}$/.test(request||''))throw Error('Open this page from Quick Login in a connected app.');const d=await post('context',{request});el('code').textContent=d.code;el('check').hidden=false;el('signin').hidden=d.signedIn;el('status').textContent=d.signedIn?'Compare the displayed code with your app before approving.':'Sign in or register on Red-XAI first.';el('identity').textContent=d.signedIn?'Account: '+(d.user.username||d.user.email||d.user.sub):'';el('permissions').textContent='Application: '+d.clientName+' · Permission: '+(d.scope||'profile.read');csrf=d.csrf||'';
 if(!d.signedIn){
  // First browser visit with no Red-XAI login goes to the existing website
  // sign-in/registration page, not a new Quick Login account system.
  // Keep the unguessable request fragment in tab-scoped temporary storage,
  // never in a server log or URL query.
  let redirect=true;
  try{
   const key='rxql.redirected.'+request;
   if(sessionStorage.getItem(key)==='yes')redirect=false;
   else sessionStorage.setItem(key,'yes');
  }catch{redirect=false}
  if(redirect){location.assign('/signin?next='+encodeURIComponent('/redxai-connect/'));return}
 }el('approve').hidden=!d.signedIn;el('device-trust').hidden=!d.signedIn;el('approve').textContent='Approve '+d.clientName;}catch(e){el('error').textContent=e.message;}finally{busy=false;}}
el('check').addEventListener('click',check);
document.querySelectorAll('input[name="rxql-trust"]').forEach(input=>{
 input.addEventListener('change',()=>{
  el('custom-days-label').hidden=document.querySelector('input[name="rxql-trust"]:checked')?.value!=='custom';
 });
});
function selectedTrust(){
 const mode=document.querySelector('input[name="rxql-trust"]:checked')?.value||'no';
 if(mode!=='custom')return{mode};
 const days=Number(el('custom-days').value);
 if(!Number.isSafeInteger(days)||days<1||days>3650)throw Error('Choose 1 to 3650 custom days.');
 return{mode,days};
}
el('approve').addEventListener('click',async()=>{if(busy)return;busy=true;el('approve').disabled=true;try{await post('approve',{request,csrf,trust:selectedTrust()});el('status').textContent='Approved! Returning to your app…';el('device-trust').hidden=true;el('approve').hidden=true;el('check').hidden=true;el('signin').hidden=true;el('error').textContent='';
  try{window.opener?.focus();window.close();}catch{}
  if(!window.closed){el('status').textContent='Approved! Return to your app; this browser tab can be closed.';}
 }catch(e){el('error').textContent=e.message;}finally{busy=false;el('approve').disabled=false;}});
check();
