param([Parameter(Position=0)][string]$Action)
$ErrorActionPreference = 'Stop'
switch ($Action) {
  'Install' { & (Join-Path $PSScriptRoot '..\scripts\install-windows.ps1') -AppId 'gdssd'; exit $LASTEXITCODE }
  'Install-CloudCLI' { Write-Error 'CloudCLI awaits production Red-XAI authorization and Receiver API'; exit 3 }
  default { Write-Host 'Usage: GDSSD Install | GDSSD Install-CloudCLI'; exit 2 }
}
