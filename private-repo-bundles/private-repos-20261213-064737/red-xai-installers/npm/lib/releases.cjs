'use strict';
const fs=require('node:fs/promises'),path=require('node:path'),os=require('node:os'),crypto=require('node:crypto');
// Source stays private. Only the selected CLI archive is distributed with a
// public Bridge release; no user or desktop app needs a GitHub credential.
const REPOS={bridge:'grimvirusoffical-source/RedXDexAiBridge',cli:'grimvirusoffical-source/RedXDexAiBridge',cliSource:'grimvirusoffical-source/red-xai-installers'};
const VERSION=/^v?(\d+\.\d+\.\d+)$/;
function canonicalAsset(asset,repo){
 if(!asset||typeof asset.name!=='string'||!/^[-A-Za-z0-9._]+$/.test(asset.name)||path.basename(asset.name)!==asset.name||!Number.isSafeInteger(asset.size)||asset.size<1||asset.size>1024*1024*1024)throw Error('Invalid release asset');
 const url=new URL(asset.browser_download_url||asset.url);
 if(url.protocol!=='https:'||url.hostname!=='github.com'||url.username||url.password||url.search||url.hash||!url.pathname.startsWith('/'+repo+'/releases/download/'))throw Error('Unexpected release download origin');
 return {...asset,url:url.href};
}
async function textResponse(response,max){
 const chunks=[];let size=0;
 for await(const chunk of response.body){size+=chunk.length;if(size>max)throw Error('Release metadata exceeded its size limit');chunks.push(Buffer.from(chunk));}
 return Buffer.concat(chunks).toString('utf8');
}
async function latest(kind,{request=fetch}={}){
 const repo=REPOS[kind];if(!repo)throw Error('Unknown Red-XAI product');
 const endpoint=kind==='cli'?'/releases?per_page=100':'/releases/latest';
 const response=await request('https://api.github.com/repos/'+repo+endpoint,{headers:{accept:'application/vnd.github+json','user-agent':'REDXAI/0.3.0'},redirect:'error',signal:AbortSignal.timeout(20000)});
 if(response.status===404)throw Error('No public stable '+kind+' release is available yet');
 if(!response.ok)throw Error('Release discovery failed (HTTP '+response.status+')');
 let release=JSON.parse(await textResponse(response,1024*1024));
 if(kind==='cli'){
  if(!Array.isArray(release))throw Error('Invalid CLI release metadata');
  const candidates=[];
  for(const r of release){
   if(r.draft||r.prerelease||!Array.isArray(r.assets))continue;
   for(const a of r.assets){const m=/^redxai-cli-(\d+\.\d+\.\d+)\.tgz$/.exec(a.name||'');if(m)candidates.push({release:r,version:m[1]});}
  }
  candidates.sort((a,b)=>{const av=a.version.split('.').map(Number),bv=b.version.split('.').map(Number);return bv[0]-av[0]||bv[1]-av[1]||bv[2]-av[2];});
  if(!candidates.length)throw Error('No public stable CLI package is available yet');
  const chosen=candidates[0];return{version:chosen.version,tag:chosen.release.tag_name,repo,assets:chosen.release.assets.map(a=>canonicalAsset(a,repo))};
 }
 const match=VERSION.exec(release.tag_name||'');
 if(!match||release.draft||release.prerelease||!Array.isArray(release.assets))throw Error('Refusing a draft, preview or invalid release');
 return {version:match[1],tag:release.tag_name,repo,assets:release.assets.map(a=>canonicalAsset(a,repo))};
}
function bridgeAsset(release,{platform=process.platform,arch=process.arch,format=''}={}){
 let name;
 if(platform==='win32'&&arch==='x64')name='RedXDexAiBridge-'+release.version+'-windows-x64-setup.exe';
 else if(platform==='linux'&&arch==='x64')name=format==='deb'?'RedXDexAiBridge-'+release.version+'-linux-amd64.deb':'RedXDexAiBridge-'+release.version+'-linux-x86_64.AppImage';
 else if(platform==='darwin'){
  const candidates=release.assets.filter(a=>new RegExp('^RedXDexAiBridge-'+release.version.replace(/\./g,'\\.')+'-(?:darwin|mac)-'+arch+'\\.dmg$').test(a.name));
  if(candidates.length===1)return candidates[0];
  throw Error('A signed macOS Bridge installer has not been published for '+arch+'. No other OS package will be substituted.');
 }else throw Error('No Bridge package is available for '+platform+'/'+arch);
 const asset=release.assets.find(a=>a.name===name);if(!asset)throw Error('The stable release is missing '+name);return asset;
}
function cliAsset(release){const name='redxai-cli-'+release.version+'.tgz';const asset=release.assets.find(a=>a.name===name);if(!asset)throw Error('The stable CLI release is missing '+name);return asset;}
function checksumAsset(release,asset){
 const platform=asset.name.endsWith('.exe')?'win32-x64':'linux-x64';
 const candidates=asset.name.startsWith('redxai-cli-')?['SHA256SUMS-cli']:['SHA256SUMS','SHA256SUMS-'+platform];
 const file=release.assets.find(a=>candidates.includes(a.name));if(!file)throw Error('The release does not include trusted SHA256SUMS');return file;
}
function parseChecksums(text){
 const result=new Map();for(const line of text.trim().split(/\r?\n/)){
  const match=/^([a-fA-F0-9]{64})\s+\*?([^\r\n]+)$/.exec(line);
  if(!match||path.basename(match[2])!==match[2]||result.has(match[2]))throw Error('Invalid or duplicate checksum record');
  result.set(match[2],match[1].toLowerCase());
 }return result;
}
async function download(release,asset,{directory=process.cwd(),request=fetch}={}){
 asset=canonicalAsset(asset,release.repo);
 const sums=canonicalAsset(checksumAsset(release,asset),release.repo),checksumResponse=await request(sums.url,{redirect:'follow',signal:AbortSignal.timeout(30000)});
 if(!checksumResponse.ok)throw Error('Could not download release checksums');
 const expected=parseChecksums(await textResponse(checksumResponse,65536)).get(asset.name);
 if(!expected)throw Error('No checksum exists for this package');
 if(asset.digest&&asset.digest!=='sha256:'+expected)throw Error('GitHub digest and release checksum disagree');
 const temp=await fs.mkdtemp(path.join(os.tmpdir(),'redxai-download-')),file=path.join(temp,asset.name);
 try{
  const response=await request(asset.url,{redirect:'follow',signal:AbortSignal.timeout(180000)});
  if(!response.ok)throw Error('Package download failed (HTTP '+response.status+')');
  const out=await fs.open(file,'wx',0o600),hash=crypto.createHash('sha256');let size=0;
  try{for await(const chunk of response.body){size+=chunk.length;if(size>asset.size)throw Error('Package exceeded the advertised size');hash.update(chunk);await out.write(chunk);}}finally{await out.close();}
  if(size!==asset.size||hash.digest('hex')!==expected)throw Error('Downloaded package failed checksum verification');
  await fs.mkdir(directory,{recursive:true});const destination=path.resolve(directory,asset.name);
  await fs.copyFile(file,destination,require('node:fs').constants.COPYFILE_EXCL);
  return {file:destination,version:release.version,name:asset.name,sha256:expected};
 }finally{await fs.rm(temp,{recursive:true,force:true});}
}
module.exports={REPOS,latest,bridgeAsset,cliAsset,checksumAsset,parseChecksums,download,canonicalAsset};
