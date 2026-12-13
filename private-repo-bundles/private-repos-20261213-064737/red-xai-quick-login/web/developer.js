'use strict';
const el=id=>document.getElementById(id);
let csrf='',busy=false;
function error(s){el('error').textContent=s;}
async function post(path,data){const response=await fetch('/redxai-connect/developer/'+path,{method:'POST',credentials:'same-origin',redirect:'error',headers:{'content-type':'application/json'},body:JSON.stringify(data)});const result=await response.json();if(!response.ok)throw Error((result.error||'request_failed').replaceAll('_',' '));return result;}
async function loadDevices(){
 const r=await fetch('/redxai-connect/device/list',{method:'POST',credentials:'same-origin',redirect:'error',
  headers:{'content-type':'application/json'},body:'{}'});
 if(!r.ok)throw Error('Could not list trusted devices');
 const data=await r.json();
 const list=el('devices');list.replaceChildren();
 for(const d of data.devices||[]){
  const row=document.createElement('section'),headline=document.createElement('strong'),detail=document.createElement('p');
  headline.textContent=d.client_id+' · '+d.scope;
  detail.textContent=d.expires_ms?('Trusted through '+new Date(d.expires_ms).toLocaleDateString()):'Trusted indefinitely until revoked';
  const revoke=document.createElement('button');revoke.textContent='Sign this device out';
  revoke.addEventListener('click',async()=>{
   if(!confirm('Revoke this '+d.client_id+' session?'))return;
   try{const r=await fetch('/redxai-connect/device/revoke',{method:'POST',credentials:'same-origin',redirect:'error',
     headers:{'content-type':'application/json'},body:JSON.stringify({csrf,device_id:d.device_id})});
     if(!r.ok)throw Error('Could not revoke session');
     await loadDevices();
   }catch(e){error(e.message)}
  });
  row.append(headline,detail,revoke);list.append(row);
 }
 if(!(data.devices||[]).length)list.textContent='No active app sessions.';
}
function showKey(key){el('api-key').value=key;el('secret-area').hidden=!key;}
function render(list){const root=el('apps');root.replaceChildren();for(const a of list){const row=document.createElement('section'),title=document.createElement('strong'),desc=document.createElement('p');title.textContent=a.name+' ('+a.id+')';desc.textContent=a.kind+' · '+a.scope+(a.revoked?' · revoked':'');row.append(title,desc);if(!a.revoked){if(a.kind==='confidential'){const rotate=document.createElement('button');rotate.textContent='Rotate API key';rotate.addEventListener('click',async()=>{if(!confirm('Rotate '+a.id+'? Existing tokens and the old API key will be revoked.'))return;try{const r=await post('rotate',{id:a.id,csrf});showKey(r.api_key);await load(false);}catch(e){error(e.message);}});row.append(rotate);}const revoke=document.createElement('button');revoke.textContent='Revoke app';revoke.addEventListener('click',async()=>{if(!confirm('Revoke '+a.id+' and all of its sessions?'))return;try{await post('revoke',{id:a.id,csrf});await load(false);}catch(e){error(e.message);}});row.append(revoke);}root.append(row);}}
async function load(reset=true){if(busy)return;busy=true;try{const r=await post('session',{});csrf=r.csrf;el('newapp').hidden=false;el('status').textContent='Signed in as '+(r.user.email||r.user.sub)+(r.requires2FA?' · set up 2FA to create confidential API keys':'');render(r.apps);await loadDevices();if(reset)showKey('');error('');}catch(e){error('Sign in on red-xai.com first. '+e.message);el('newapp').hidden=true;}finally{busy=false;}}
el('register').addEventListener('click',async()=>{try{const r=await post('register',{id:el('app-id').value.trim(),name:el('app-name').value.trim(),kind:el('app-kind').value,csrf});showKey(r.api_key||'');await load(false);}catch(e){error(e.message);}});
el('copy-key').addEventListener('click',async()=>{try{await navigator.clipboard.writeText(el('api-key').value);el('status').textContent='API key copied. Store it in a secure server secret manager.';}catch{error('Select and copy the key manually.');}});
load();
