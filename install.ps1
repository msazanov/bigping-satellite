param([string]$Version = 'latest', [string]$BinDir = "$env:LOCALAPPDATA\BigPing\bin")
$ErrorActionPreference = 'Stop'
$arch = [System.Runtime.InteropServices.RuntimeInformation]::OSArchitecture.ToString()
switch ($arch) {
    'X64' { $asset = 'satellite-windows-amd64.exe' }
    'Arm64' { $asset = 'satellite-windows-arm64.exe' }
    default { throw 'Unsupported Windows architecture' }
}
$root = 'https://github.com/msazanov/bigping-satellite/releases'
if ($Version -eq 'latest') { $base = "$root/latest/download" }
elseif ($Version -match '^v[0-9][a-zA-Z0-9.-]*$') { $base = "$root/download/$Version" }
else { throw 'Invalid version' }
$null = New-Item -Type Directory -Force -Path $BinDir
$tmp = Join-Path $BinDir ([guid]::NewGuid().ToString() + '.exe')
try {
    $sums = (Invoke-WebRequest -UseBasicParsing "$base/SHA256SUMS").Content
    if ($sums -is [byte[]]) { $sums = [Text.Encoding]::ASCII.GetString($sums) }
    $pattern = '(?m)^([0-9a-f]{64})  ' + [regex]::Escape($asset) + '\r?$'
    if ($sums -notmatch $pattern) { throw 'No checksum in manifest' }
    $expected = $Matches[1]
    Invoke-WebRequest -UseBasicParsing "$base/$asset" -OutFile $tmp
    if ((Get-FileHash -Algorithm SHA256 -LiteralPath $tmp).Hash -ne $expected) { throw 'SHA256 mismatch' }
    & $tmp version
    if ($LASTEXITCODE -ne 0) { throw 'Startup check failed' }
    Move-Item -Force -LiteralPath $tmp -Destination (Join-Path $BinDir 'satellite.exe')
} finally {
    if (Test-Path -LiteralPath $tmp) { Remove-Item -LiteralPath $tmp }
}
