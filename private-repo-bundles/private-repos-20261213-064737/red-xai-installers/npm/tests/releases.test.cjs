'use strict';
const {test}=require('node:test'),assert=require('node:assert/strict'),crypto=require('node:crypto'),fs=require('node:fs/promises'),os=require('node:os'),path=require('node:path');
const {latest,bridgeAsset,cliAsset,parseChecksums,canonicalAsset,download,REPOS}=require('../lib/releases.cjs');
const {newerVersion}=require('../lib/cli.cjs');
const bytes=Buffer.from('verified fixture package'),sha=crypto.createHash('sha256').update(bytes).digest('hex');
function asset(name,repo=REPOS.bridge,size=bytes.length){return{name,size,digest:'sha256:'+sha,browser_download_url:'https://github.com/'+repo+'/releases/download/v0.10.16/'+name};}
test('self-update compares numeric versions and never downgrades',()=>{
 assert.equal(newerVersion('0.10.0','0.9.0'),true);assert.equal(newerVersion('0.3.0','0.3.0'),false);assert.equal(newerVersion('0.2.9','0.3.0'),false);
});
test('selects exact platform assets and never substitutes Windows for macOS',()=>{
 const release={version:'0.10.16',assets:[asset('RedXDexAiBridge-0.10.16-windows-x64-setup.exe'),asset('RedXDexAiBridge-0.10.16-linux-x86_64.AppImage'),asset('RedXDexAiBridge-0.10.16-linux-amd64.deb')]};
 assert.match(bridgeAsset(release,{platform:'win32',arch:'x64'}).name,/\.exe$/);
 assert.match(bridgeAsset(release,{platform:'linux',arch:'x64'}).name,/\.AppImage$/);
 assert.match(bridgeAsset(release,{platform:'linux',arch:'x64',format:'deb'}).name,/\.deb$/);
 assert.throws(()=>bridgeAsset(release,{platform:'darwin',arch:'arm64'}),/macOS/);
 assert.throws(()=>bridgeAsset(release,{platform:'linux',arch:'arm64'}),/No Bridge package/);
});
test('rejects unsafe metadata and checksum records',()=>{
 assert.throws(()=>canonicalAsset({...asset('ok.exe'),browser_download_url:'https://example.com/ok.exe'},REPOS.bridge),/origin/);
 assert.throws(()=>canonicalAsset(asset('../bad.exe'),REPOS.bridge),/Invalid/);
 assert.throws(()=>parseChecksums(sha+'  ../bad.exe'),/Invalid/);
 assert.throws(()=>parseChecksums(sha+'  a\n'+sha+'  a'),/duplicate/);
});
test('only stable public releases are accepted',async()=>{
 for(const overrides of [{prerelease:true},{draft:true},{tag_name:'moving'}]){
  await assert.rejects(latest('bridge',{request:async()=>new Response(JSON.stringify({tag_name:'v0.10.16',draft:false,prerelease:false,assets:[],...overrides}))}),/Refusing/);
 }
 await assert.rejects(latest('cli',{request:async()=>new Response('',{status:404})}),/No public stable/);
 const cli={version:'0.3.0',assets:[asset('redxai-cli-0.3.0.tgz',REPOS.cli)]};assert.equal(cliAsset(cli).name,'redxai-cli-0.3.0.tgz');
});
test('CLI package version is independent of the public Bridge release version',async()=>{
 const metadata=[{tag_name:'v0.10.17',draft:false,prerelease:false,assets:[asset('redxai-cli-0.3.0.tgz',REPOS.cli)]},{tag_name:'cli-v0.4.0',draft:false,prerelease:false,assets:[asset('redxai-cli-0.4.0.tgz',REPOS.cli)]},{tag_name:'preview',draft:false,prerelease:true,assets:[asset('redxai-cli-9.0.0.tgz',REPOS.cli)]}];
 const release=await latest('cli',{request:async url=>{assert.match(url,/RedXDexAiBridge\/releases\?per_page=100$/);return new Response(JSON.stringify(metadata));}});
 assert.equal(release.version,'0.4.0');assert.equal(release.tag,'cli-v0.4.0');
});
test('verified download checks digest and size and never overwrites a file',async()=>{
 const directory=await fs.mkdtemp(path.join(os.tmpdir(),'redxai-test-')),packageAsset=asset('fixture.exe'),sums=asset('SHA256SUMS');
 const release={repo:REPOS.bridge,version:'0.10.16',assets:[packageAsset,sums]};
 const request=async url=>new Response(url.endsWith('/SHA256SUMS')?sha+'  fixture.exe\n':bytes);
 try{
  const result=await download(release,packageAsset,{directory,request});assert.equal(result.sha256,sha);assert.deepEqual(await fs.readFile(result.file),bytes);
  await assert.rejects(download(release,packageAsset,{directory,request}),/EEXIST/);
  await assert.rejects(download(release,{...packageAsset,name:'wrong.exe',browser_download_url:packageAsset.browser_download_url.replace('fixture.exe','wrong.exe')},{directory,request:async url=>new Response(url.endsWith('/SHA256SUMS')?'0'.repeat(64)+'  wrong.exe\n':bytes)}),/digest/);
 }finally{await fs.rm(directory,{recursive:true,force:true});}
});
test('corrupt content is refused without publishing a destination',async()=>{
 const directory=await fs.mkdtemp(path.join(os.tmpdir(),'redxai-corrupt-')),packageAsset=asset('fixture.exe'),sums=asset('SHA256SUMS');
 try{
  await assert.rejects(download({repo:REPOS.bridge,version:'0.10.16',assets:[packageAsset,sums]},packageAsset,{directory,request:async url=>new Response(url.endsWith('/SHA256SUMS')?sha+'  fixture.exe\n':Buffer.alloc(bytes.length))}),/checksum/);
  assert.deepEqual(await fs.readdir(directory),[]);
 }finally{await fs.rm(directory,{recursive:true,force:true});}
});
