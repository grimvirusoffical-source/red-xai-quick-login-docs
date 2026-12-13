param([Parameter(ValueFromRemainingArguments=$true)][string[]]$Arguments)
$root=Split-Path -Parent $PSScriptRoot
& node (Join-Path $root 'npm\bin\redxai.cjs') @Arguments
exit $LASTEXITCODE
