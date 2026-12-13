# LumiAI portable setup — downloads uv + portable Node (for Red-XAI-Hunt) + Python/PyTorch.
# No large binaries are shipped in the portable zip (<25 MB).
param([switch]$DownloadModels, [string]$Root = "$env:USERPROFILE\LumiAI")
$ErrorActionPreference = "Stop"
$here = Split-Path -Parent $MyInvocation.MyCommand.Path
$appDir = Split-Path -Parent $here
$runtime = Join-Path $Root "runtime"; $venv = Join-Path $runtime "venv"; $data = Join-Path $Root "data"
$tools = Join-Path $appDir "tools"
New-Item -ItemType Directory -Force -Path $runtime, $data, $tools | Out-Null
$env:UV_CACHE_DIR = Join-Path $runtime "uv-cache"; $env:UV_PYTHON_INSTALL_DIR = Join-Path $runtime "python"

$uv = Join-Path $tools "uv.exe"
if (-not (Test-Path $uv)) {
  Write-Host "Downloading uv..." -ForegroundColor Green
  $zip = Join-Path $runtime "uv.zip"
  Invoke-WebRequest "https://github.com/astral-sh/uv/releases/latest/download/uv-x86_64-pc-windows-msvc.zip" -OutFile $zip
  Expand-Archive $zip -DestinationPath $tools -Force; Remove-Item $zip
}

$nodeDir = Join-Path $runtime "node"
$node = Join-Path $nodeDir "node.exe"
if (-not (Test-Path $node)) {
  Write-Host "Downloading portable Node.js 20..." -ForegroundColor Green
  $nzip = Join-Path $runtime "node.zip"
  Invoke-WebRequest "https://nodejs.org/dist/v20.18.0/node-v20.18.0-win-x64.zip" -OutFile $nzip
  Expand-Archive $nzip -DestinationPath $runtime -Force
  Remove-Item $nzip
  $extracted = Get-ChildItem $runtime -Directory -Filter "node-v20*" | Select-Object -First 1
  if (Test-Path $nodeDir) { Remove-Item $nodeDir -Recurse -Force }
  Rename-Item $extracted.FullName $nodeDir
}
$env:LUMIAI_NODE = $node

$index = "cpu"
try {
  $gpu = (& nvidia-smi --query-gpu=name,memory.total,compute_cap --format=csv,noheader,nounits) -split "`n" | Select-Object -First 1
  $parts = $gpu.Split(",") | ForEach-Object { $_.Trim() }
  Write-Host "GPU: $($parts[0])  VRAM: $([math]::Round($parts[1]/1024,1)) GB  compute $($parts[2])" -ForegroundColor Green
  $index = if ([double]$parts[2] -ge 12) { "cu128" } else { "cu126" }
} catch { Write-Warning "No NVIDIA GPU found — CPU PyTorch (slow). Prefer Cloud / Colab notebooks." }

Write-Progress -Activity "LumiAI setup" -Status "Python 3.11" -PercentComplete 2
& $uv python install 3.11
if (-not (Test-Path "$venv\Scripts\python.exe")) { & $uv venv --python 3.11 $venv }
$py = "$venv\Scripts\python.exe"
Write-Progress -Activity "LumiAI setup" -Status "PyTorch ($index)" -PercentComplete 10
& $uv pip install --python $py torch==2.7.1 torchvision==0.22.1 --index-url "https://download.pytorch.org/whl/$index"
if ($LASTEXITCODE) { throw "PyTorch install failed" }
Write-Progress -Activity "LumiAI setup" -Status "AI libraries" -PercentComplete 65
& $uv pip install --python $py -r (Join-Path $appDir "requirements.txt")
if ($LASTEXITCODE) { throw "dependency install failed" }
Write-Progress -Activity "LumiAI setup" -Completed
& $py -c "import torch;print('torch',torch.__version__,'cuda',torch.cuda.is_available())"
if ($DownloadModels) {
  $env:PYTHONPATH = Join-Path $appDir "backend"
  & $py -m toxicai.cli download --home $data
}
Write-Host "`nDone. Start with Start-LumiAI.bat" -ForegroundColor Green
