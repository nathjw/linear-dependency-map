#Requires -Version 5.1
# Windows amd64 package; no frontend toolchain or generated assets.
[CmdletBinding()]
param([switch] $ExactToolchain)

Set-StrictMode -Version Latest
$ErrorActionPreference = 'Stop'

# Native command failures do not throw in Windows PowerShell 5.1.
function Invoke-Go {
    & go @args
    if ($LASTEXITCODE -ne 0) {
        throw "go $($args -join ' ') failed (exit $LASTEXITCODE)."
    }
}

function Get-SHA256([string] $Path) {
    (Get-FileHash -LiteralPath $Path -Algorithm SHA256).Hash.ToLowerInvariant()
}

function Restore-AssetLineEndings([string] $Path, [string] $ExpectedHash) {
    $fullPath = (Get-Item -LiteralPath $Path).FullName
    $original = [IO.File]::ReadAllBytes($fullPath)
    # Latin-1 maps bytes one-to-one: only CRLF pairs change, even for non-ASCII data.
    $encoding = [Text.Encoding]::GetEncoding(28591)
    $normalized = $encoding.GetBytes($encoding.GetString($original).Replace("`r`n", "`n"))
    $sha = [Security.Cryptography.SHA256]::Create()
    try {
        $hash = [BitConverter]::ToString($sha.ComputeHash($normalized)).Replace('-', '').ToLowerInvariant()
    } finally {
        $sha.Dispose()
    }
    if ($hash -ne $ExpectedHash) {
        throw "Asset checksum mismatch: $Path (not just CRLF line endings; inspect or restore the original asset)."
    }
    # Repair older Windows checkouts only after proving the exact pinned bytes.
    [IO.File]::WriteAllBytes($fullPath, $normalized)
    Write-Host "Restored pinned LF line endings: $Path"
}

# Keep the caller's environment and location intact, including on failure.
$buildEnvironment = @{
    GOENV = 'off'; GOWORK = 'off'; GOTOOLCHAIN = 'local'
    GOFLAGS = ''; GOEXPERIMENT = ''; GOFIPS140 = 'off'
    GOOS = 'windows'; GOARCH = 'amd64'; GOAMD64 = 'v1'; CGO_ENABLED = '0'
}
$previousEnvironment = @{}
foreach ($name in $buildEnvironment.Keys) {
    $previousEnvironment[$name] = [Environment]::GetEnvironmentVariable($name, 'Process')
}
$stage = $null
Push-Location -LiteralPath (Join-Path $PSScriptRoot '..')
try {
    foreach ($name in $buildEnvironment.Keys) {
        [Environment]::SetEnvironmentVariable($name, $buildEnvironment[$name], 'Process')
    }
    $expected = 'go' + (Get-Content -LiteralPath '.go-version' -Raw).Trim()
    $minimum = [version] $expected.Substring(2)
    $actual = Invoke-Go env GOVERSION
    if ($ExactToolchain -and $actual -ne $expected) {
        throw "Build requires $expected on PATH; found $actual. See docs/build.md."
    }
    $actualVersion = if ($actual -match '^go[0-9]+\.[0-9]+\.[0-9]+$') { [version] $actual.Substring(2) } else { $null }
    if (-not $actualVersion -or $actualVersion.Major -ne $minimum.Major -or
        $actualVersion.Minor -ne $minimum.Minor -or $actualVersion -lt $minimum) {
        throw "Build requires $expected or a newer patch in Go $($minimum.Major).$($minimum.Minor) on PATH; found $actual. See docs/build.md."
    }

    $moduleHashes = @{}
    foreach ($path in @('go.mod', 'go.sum')) {
        $moduleHashes[$path] = Get-SHA256 $path
    }
    Invoke-Go mod download
    Invoke-Go mod verify
    foreach ($path in $moduleHashes.Keys) {
        if ((Get-SHA256 $path) -ne $moduleHashes[$path]) {
            throw 'Module inputs changed; restore/review go.mod and go.sum before building.'
        }
    }
    foreach ($line in Get-Content -LiteralPath 'scripts/assets.sha256') {
        if ($line -notmatch '^([0-9a-f]{64})  (.+)$') {
            throw "Invalid asset checksum entry: $line"
        }
        $digest, $path = $Matches[1], $Matches[2]
        if ((Get-SHA256 $path) -ne $digest) {
            Restore-AssetLineEndings $path $digest
        }
    }

    $bin = New-Item -ItemType Directory -Path 'bin' -Force
    $stage = Join-Path $bin.FullName ('.package-' + [Guid]::NewGuid().ToString('N'))
    $packageName = 'ldm-windows-amd64'
    $package = Join-Path $stage $packageName
    $vendor = Join-Path $package 'web/vendor'
    New-Item -ItemType Directory -Path $vendor -Force | Out-Null
    $binary = Join-Path $package 'ldm.exe'
    Invoke-Go build -mod=readonly -trimpath -buildvcs=false -ldflags=-buildid= -o $binary ./cmd/ldm
    Copy-Item -LiteralPath 'README.md', 'go.mod', 'go.sum', '.go-version' -Destination $package
    Copy-Item -LiteralPath 'docs' -Destination $package -Recurse
    Copy-Item -LiteralPath 'web/vendor/README.md', 'web/vendor/dagre-LICENSE', 'web/vendor/graphlib-LICENSE' -Destination $vendor
    Copy-Item -LiteralPath 'scripts/assets.sha256' -Destination (Join-Path $package 'ASSETS.sha256')

    # Use stable paths and UTF-8 without a BOM on both PowerShell editions.
    Push-Location -LiteralPath $package
    try {
        $buildInfo = @(
            "Toolchain: $actual"
            'Target: windows/amd64, GOAMD64=v1, CGO_ENABLED=0'
            'Build: go build -mod=readonly -trimpath -buildvcs=false -ldflags=-buildid= -o ldm.exe ./cmd/ldm'
            'VCS metadata and build ID omitted; verify the source revision separately.'
            ''
            (Invoke-Go version -m ldm.exe)
        )
    } finally {
        Pop-Location
    }
    $utf8 = New-Object System.Text.UTF8Encoding($false)
    [IO.File]::WriteAllText((Join-Path $package 'BUILDINFO.txt'), ($buildInfo -join "`n") + "`n", $utf8)
    [string[]] $files = @(Get-ChildItem -LiteralPath $package -Recurse -File -Force | ForEach-Object { $_.FullName })
    [Array]::Sort($files, [StringComparer]::Ordinal)
    $checksums = foreach ($file in $files) {
        $relative = $file.Substring($package.Length + 1).Replace('\', '/')
        "$(Get-SHA256 $file)  ./$relative"
    }
    [IO.File]::WriteAllText((Join-Path $package 'SHA256SUMS'), ($checksums -join "`n") + "`n", $utf8)

    # ZIP has a 1980 epoch. Normalize entry order, timestamps and attributes.
    Add-Type -AssemblyName System.IO.Compression
    Add-Type -AssemblyName System.IO.Compression.FileSystem
    $archivePath = Join-Path $stage "$packageName.zip"
    $archive = [IO.Compression.ZipFile]::Open($archivePath, [IO.Compression.ZipArchiveMode]::Create)
    try {
        [string[]] $files = @(Get-ChildItem -LiteralPath $package -Recurse -File -Force | ForEach-Object { $_.FullName })
        [Array]::Sort($files, [StringComparer]::Ordinal)
        foreach ($file in $files) {
            $relative = $file.Substring($package.Length + 1).Replace('\', '/')
            $entry = $archive.CreateEntry("$packageName/$relative", [IO.Compression.CompressionLevel]::Optimal)
            $entry.LastWriteTime = [DateTimeOffset]::new(1980, 1, 1, 0, 0, 0, [TimeSpan]::Zero)
            $entry.ExternalAttributes = 0
            $destination = $entry.Open()
            try {
                $source = [IO.File]::OpenRead($file)
                try { $source.CopyTo($destination) } finally { $source.Dispose() }
            } finally {
                $destination.Dispose()
            }
        }
    } finally {
        $archive.Dispose()
    }
    Copy-Item -LiteralPath $binary -Destination (Join-Path $bin.FullName 'ldm.exe') -Force
    Move-Item -LiteralPath $archivePath -Destination (Join-Path $bin.FullName "$packageName.zip") -Force
    foreach ($path in @('bin/ldm.exe', "bin/$packageName.zip")) {
        Write-Output "$(Get-SHA256 $path)  $path"
    }
} finally {
    try {
        if ($stage -and (Test-Path -LiteralPath $stage)) {
            Remove-Item -LiteralPath $stage -Recurse -Force
        }
    } finally {
        foreach ($name in $previousEnvironment.Keys) {
            [Environment]::SetEnvironmentVariable($name, $previousEnvironment[$name], 'Process')
        }
        Pop-Location
    }
}
