# Install oas on Windows from the latest GitHub release: downloads the binary for this CPU, checks it against the
# release's SHA256SUMS, and puts it in $env:OAS_BIN (default $HOME\.local\bin). With the gh CLI installed it also
# verifies the build's provenance attestation. The Windows counterpart of install.sh.
#   irm https://raw.githubusercontent.com/earakely-scale/OpenAgentSwarm/main/install.ps1 | iex
$ErrorActionPreference = 'Stop'
$ProgressPreference = 'SilentlyContinue'
$repo = 'earakely-scale/OpenAgentSwarm'

$arch = switch ($env:PROCESSOR_ARCHITECTURE) {
  'AMD64' { 'amd64' }
  'ARM64' { 'arm64' }
  default { throw "unsupported CPU $($env:PROCESSOR_ARCHITECTURE)" }
}
$asset = "oas-windows-$arch.exe"

$tag = $env:OAS_VERSION
if (-not $tag) {
  $tag = (Invoke-RestMethod "https://api.github.com/repos/$repo/releases?per_page=1")[0].tag_name
}
if (-not $tag) { throw 'no release found' }

$dir = Join-Path ([IO.Path]::GetTempPath()) ("oas-" + [guid]::NewGuid())
New-Item -ItemType Directory -Path $dir | Out-Null
try {
  $base = "https://github.com/$repo/releases/download/$tag"
  Invoke-WebRequest "$base/$asset" -OutFile (Join-Path $dir 'oas.exe')
  Invoke-WebRequest "$base/SHA256SUMS" -OutFile (Join-Path $dir 'SHA256SUMS')

  $line = Get-Content (Join-Path $dir 'SHA256SUMS') | Where-Object { $_ -match "[\s*]$([regex]::Escape($asset))$" } | Select-Object -First 1
  if (-not $line) { throw "$asset isn't in this release's SHA256SUMS" }
  $want = ($line -split '\s+')[0].ToLower()
  $got = (Get-FileHash (Join-Path $dir 'oas.exe') -Algorithm SHA256).Hash.ToLower()
  if ($want -ne $got) { throw "checksum mismatch for $asset" }

  if (Get-Command gh -ErrorAction SilentlyContinue) {
    & gh attestation verify (Join-Path $dir 'oas.exe') --repo $repo *> $null
    if ($LASTEXITCODE -ne 0) { throw 'provenance attestation failed to verify' }
    Write-Host 'provenance verified'
  }

  $bin = if ($env:OAS_BIN) { $env:OAS_BIN } else { Join-Path $HOME '.local\bin' }
  New-Item -ItemType Directory -Force -Path $bin | Out-Null
  Copy-Item (Join-Path $dir 'oas.exe') (Join-Path $bin 'oas.exe') -Force
  Write-Host "installed oas $tag to $(Join-Path $bin 'oas.exe')"

  $onPath = ($env:PATH -split ';') | Where-Object { $_.TrimEnd('\') -ieq $bin.TrimEnd('\') }
  if (-not $onPath) {
    Write-Host "$bin isn't on your PATH yet. Add it for your user, for example:"
    Write-Host "  [Environment]::SetEnvironmentVariable('Path', `"$bin;`" + [Environment]::GetEnvironmentVariable('Path','User'), 'User')"
  }
} finally {
  Remove-Item -Recurse -Force $dir -ErrorAction SilentlyContinue
}
