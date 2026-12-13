$ErrorActionPreference = 'Stop'
$repo = Split-Path -Parent $PSScriptRoot
$dest = Join-Path $env:LOCALAPPDATA 'Red-XAI\CLI'
$bin = Join-Path $dest 'bin'
$scripts = Join-Path $dest 'scripts'
New-Item -ItemType Directory -Force $bin,$scripts,(Join-Path $dest 'npm') | Out-Null
foreach($part in @('bin','lib','scripts','package.json','README.md')){
  Copy-Item -LiteralPath (Join-Path $repo "npm\$part") -Destination (Join-Path $dest 'npm') -Recurse -Force
}
Copy-Item (Join-Path $repo 'bin\REDXAI.cmd') $bin -Force
Copy-Item (Join-Path $repo 'bin\REDXAI.ps1') $bin -Force
Copy-Item (Join-Path $repo 'scripts\install-windows.ps1') $scripts -Force
$userPath = [Environment]::GetEnvironmentVariable('PATH','User')
if (($userPath -split ';') -notcontains $bin) {
  [Environment]::SetEnvironmentVariable('PATH', (($userPath,$bin | Where-Object { $_ }) -join ';'), 'User')
}
Write-Host 'REDXAI installed. Open a new CMD/PowerShell and run REDXAI help.'
