'use strict';
const fs=require('node:fs'),fsp=require('node:fs/promises'),path=require('node:path'),os=require('node:os'),cp=require('node:child_process');
const releases=require('./releases.cjs');
const VERSION=require('../package.json').version;
const HELP=`REDXAI ${VERSION} — Red-XAI command line
  REDXAI bridge download [--output DIRECTORY] [--format deb]
  REDXAI bridge install [--allow-unsigned]
  REDXAI update [--download-only] [--output DIRECTORY]
  REDXAI Install-GSSD
  REDXAI help | version | doctor | list-apps

Downloads use the official stable release and verified SHA-256 checksums.
Windows Bridge installers are currently unsigned. Downloading never runs them.
Installing an unsigned Windows build requires your explicit --allow-unsigned.
The CLI requires Node.js 20+. macOS Bridge installers must be published separately.`;
function options(args){
 const out={};for(let i=0;i<args.length;i++){
  const arg=args[i];if(['--allow-unsigned','--download-only'].includes(arg))out[arg.slice(2)]=true;
  else if(['--output','--format'].includes(arg)){if(!args[i+1]||args[i+1].startsWith('--'))throw Error(arg+' needs a value');out[arg.slice(2)]=args[++i];}
  else throw Error('Unknown option: '+arg);
 }if(out.format&&!['deb','appimage'].includes(out.format))throw Error('Format must be appimage or deb');return out;
}
function findNpm(){
 const candidates=[process.env.npm_execpath,path.join(path.dirname(process.execPath),'node_modules/npm/bin/npm-cli.js'),path.join(path.dirname(process.execPath),'../lib/node_modules/npm/bin/npm-cli.js'),path.join(path.dirname(process.execPath),'../node_modules/npm/bin/npm-cli.js')].filter(Boolean);
 for(const file of candidates)if(path.basename(file)==='npm-cli.js'&&fs.existsSync(file))return fs.realpathSync(file);
 throw Error('npm was not found. Install Node.js with npm, then rerun REDXAI update.');
}
function newerVersion(remote,current){
 const a=remote.split('.').map(Number),b=current.split('.').map(Number);
 for(let i=0;i<3;i++){if(a[i]!==b[i])return a[i]>b[i];}return false;
}
async function installBridge(result,opts){
 if(process.platform==='win32'){
  const installer=path.join(__dirname,'../scripts/launch-bridge-windows.ps1');
  const args=['-NoProfile','-NonInteractive','-File',installer,'-Installer',result.file];
  if(opts['allow-unsigned'])args.push('-AllowUnsigned');
  const run=cp.spawnSync('powershell.exe',args,{stdio:'inherit'});if(run.error)throw run.error;if(run.status!==0)throw Error('Bridge installer did not complete successfully (exit '+run.status+')');
 }else if(process.platform==='linux'&&result.name.endsWith('.AppImage')){
  const directory=path.join(os.homedir(),'.local','bin'),destination=path.join(directory,'redxai-bridge');await fsp.mkdir(directory,{recursive:true});
  const existing=await fsp.lstat(destination).catch(e=>{if(e.code!=='ENOENT')throw e;return null;});
  if(existing?.isSymbolicLink())throw Error('Refusing to overwrite an existing symlink at '+destination);
  if(existing)await fsp.copyFile(destination,destination+'.previous-'+Date.now(),fs.constants.COPYFILE_EXCL);
  const next=destination+'.new-'+process.pid;await fsp.copyFile(result.file,next,fs.constants.COPYFILE_EXCL);await fsp.chmod(next,0o755);await fsp.rename(next,destination);
  console.log('Installed '+destination+'. Add ~/.local/bin to PATH if needed.');
 }else if(process.platform==='linux')throw Error('The verified Debian package is downloaded. Install it using your system package manager. No elevation was attempted.');
 else throw Error('This package requires an interactive OS installer. The verified download is ready at '+result.file);
}
async function run(args){
 const action=(args[0]||'help').toLowerCase();
 if(['help','--help','-h'].includes(action)){console.log(HELP);return;}
 if(['version','--version'].includes(action)){console.log('REDXAI '+VERSION);return;}
 if(action==='about'){console.log('Red-XAI command line. Official downloads: https://github.com/'+releases.REPOS.cli+'/releases');return;}
 if(action==='doctor'){console.log('REDXAI '+VERSION+' · '+process.platform+'/'+process.arch+' · Node '+process.version);return;}
 if(action==='list-apps'){console.log('bridge — Red-XAI Bridge (stable Windows/Linux)\ngdssd — GenDragoon SSD (requires signed release)');return;}
 if(action==='bridge'){
  const mode=(args[1]||'download').toLowerCase();if(!['download','install'].includes(mode))throw Error('Use REDXAI bridge download or REDXAI bridge install');
  const opts=options(args.slice(2)),release=await releases.latest('bridge');
  const result=await releases.download(release,releases.bridgeAsset(release,{format:opts.format}),{directory:opts.output||process.cwd()});
  console.log('Verified Bridge '+result.version+': '+result.file);
  if(mode==='install')await installBridge(result,opts);return;
 }
 if(['download-bridge','install-bridge'].includes(action))return run(['bridge',action==='install-bridge'?'install':'download',...args.slice(1)]);
 if(action==='update'){
  const opts=options(args.slice(1)),release=await releases.latest('cli');
  if(!newerVersion(release.version,VERSION)){console.log('REDXAI '+VERSION+' is current; no downgrade will be applied.');return;}
  const directory=opts.output||await fsp.mkdtemp(path.join(os.tmpdir(),'redxai-update-'));
  const result=await releases.download(release,releases.cliAsset(release),{directory});
  console.log('Verified CLI '+result.version+': '+result.file);
  if(!opts['download-only']){
   const child=cp.spawnSync(process.execPath,[findNpm(),'install','--global','--ignore-scripts','--no-audit','--no-fund',result.file],{stdio:'inherit'});
   if(child.error)throw child.error;if(child.status!==0)throw Error('npm could not apply the verified update. No administrator privileges were requested.');
   console.log('Updated REDXAI. Run REDXAI version in a new terminal.');
  }return;
 }
 if(['install-gssd','install-gdssd'].includes(action)){
  const win=process.platform==='win32',file=path.join(__dirname,'../scripts',win?'install-windows.ps1':'install-posix.sh');
  const child=cp.spawnSync(win?'powershell.exe':'bash',win?['-NoProfile','-File',file,'-AppId','gdssd']:[file,'gdssd'],{stdio:'inherit'});
  if(child.error)throw child.error;process.exitCode=child.status??1;return;
 }
 if(['install-gssd-cli','install-gdssd-cli'].includes(action)){console.error('CloudCLI pending: auth issuer and Receiver API are not live.');process.exitCode=3;return;}
 throw Error('Unknown command. Use REDXAI help.');
}
module.exports={run,options,findNpm,installBridge,newerVersion};
