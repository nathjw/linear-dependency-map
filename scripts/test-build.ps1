#Requires -Version 5.1
# Integration checks for build.ps1; runtime checks require Windows.
[CmdletBinding()]
param([switch] $SkipRuntime)

Set-StrictMode -Version Latest
$ErrorActionPreference = 'Stop'
$root = Split-Path -Parent $PSScriptRoot
$build = Join-Path $PSScriptRoot 'build.ps1'
$temporary = Join-Path ([IO.Path]::GetTempPath()) ('ldm build test ' + [Guid]::NewGuid().ToString('N'))
New-Item -ItemType Directory -Path $temporary | Out-Null
$oldFlags = [Environment]::GetEnvironmentVariable('GOFLAGS', 'Process')
$oldTarget = [Environment]::GetEnvironmentVariable('GOOS', 'Process')
$env:GOFLAGS = '-invalid-caller-flag'
$env:GOOS = 'invalid-caller-target'

function Assert-CallerState {
    if ((Get-Location).Path -ne $temporary -or $env:GOFLAGS -ne '-invalid-caller-flag' -or $env:GOOS -ne 'invalid-caller-target') {
        throw 'Build changed the caller location or environment.'
    }
}

function Assert-RejectedInput([string] $Path, [string] $Contents, [string] $Message) {
    $original = [IO.File]::ReadAllBytes($Path)
    try {
        [IO.File]::WriteAllText($Path, $Contents)
        $failure = $null
        try { & $build } catch { $failure = $_ }
        if (-not $failure -or $failure.ToString() -notlike "*$Message*") {
            throw "Expected build failure containing '$Message'; got '$failure'."
        }
        if ([IO.File]::ReadAllText($Path) -cne $Contents) {
            throw "Rejected input was rewritten: $Path"
        }
        Assert-CallerState
    } finally {
        [IO.File]::WriteAllBytes($Path, $original)
    }
}

Push-Location -LiteralPath $temporary
try {
    & $build
    Assert-CallerState
    $outputs = @((Join-Path $root 'bin/ldm.exe'), (Join-Path $root 'bin/ldm-windows-amd64.zip'))
    $first = @($outputs | ForEach-Object { (Get-FileHash -LiteralPath $_).Hash })
    & $build
    Assert-CallerState
    $second = @($outputs | ForEach-Object { (Get-FileHash -LiteralPath $_).Hash })
    if (($first -join ',') -ne ($second -join ',')) { throw 'Repeat build differs.' }

    # Existing Windows clones can retain CRLF assets after adopting .gitattributes.
    $assetBytes = @{}
    try {
        foreach ($name in @('dagre-1.1.8.min.js', 'dagre-LICENSE', 'graphlib-LICENSE')) {
            $path = Join-Path $root "web/vendor/$name"
            $assetBytes[$path] = [IO.File]::ReadAllBytes($path)
            $text = [IO.File]::ReadAllText($path).Replace("`n", "`r`n")
            [IO.File]::WriteAllText($path, $text, [Text.UTF8Encoding]::new($false))
        }
        & $build
        Assert-CallerState
        foreach ($path in $assetBytes.Keys) {
            if ([Convert]::ToBase64String([IO.File]::ReadAllBytes($path)) -cne [Convert]::ToBase64String($assetBytes[$path])) {
                throw "CRLF repair did not restore the pinned bytes: $path"
            }
        }
        $repaired = @($outputs | ForEach-Object { (Get-FileHash -LiteralPath $_).Hash })
        if (($first -join ',') -ne ($repaired -join ',')) { throw 'CRLF repair changed package outputs.' }
    } finally {
        foreach ($path in $assetBytes.Keys) { [IO.File]::WriteAllBytes($path, $assetBytes[$path]) }
    }

    Expand-Archive -LiteralPath $outputs[1] -DestinationPath $temporary
    $package = Join-Path $temporary 'ldm-windows-amd64'
    foreach ($name in @('ldm.exe', 'README.md', '.go-version', 'go.mod', 'go.sum', 'ASSETS.sha256', 'BUILDINFO.txt', 'docs/third-party-notices.md', 'web/vendor/dagre-LICENSE', 'web/vendor/graphlib-LICENSE')) {
        if (-not (Test-Path -LiteralPath (Join-Path $package $name))) { throw "Missing package file: $name" }
    }
    $checksums = @(Get-Content -LiteralPath (Join-Path $package 'SHA256SUMS'))
    if ($checksums.Count -ne @(Get-ChildItem -LiteralPath $package -Recurse -File -Force).Count - 1) {
        throw 'Checksum manifest does not cover the package.'
    }
    foreach ($line in $checksums) {
        if ($line -notmatch '^([0-9a-f]{64})  \./(.+)$') { throw "Invalid package checksum: $line" }
        $digest, $path = $Matches[1], $Matches[2]
        if ((Get-FileHash -LiteralPath (Join-Path $package $path)).Hash -ne $digest) {
            throw "Package checksum mismatch: $path"
        }
    }
    if ((Get-FileHash -LiteralPath (Join-Path $package 'ldm.exe')).Hash -ne $first[0]) {
        throw 'Packaged executable differs from bin/ldm.exe.'
    }

    $expected = 'go' + (Get-Content -LiteralPath (Join-Path $root '.go-version') -Raw).Trim()
    $toolchain = (Get-Content -LiteralPath (Join-Path $package 'BUILDINFO.txt'))[0] -replace '^Toolchain: ', ''
    if ($toolchain -eq $expected) {
        & $build -ExactToolchain
    } else {
        $failure = $null
        try { & $build -ExactToolchain } catch { $failure = $_ }
        if (-not $failure -or $failure.ToString() -notlike "*Build requires $expected on PATH; found $toolchain*") {
            throw 'Exact toolchain mode did not reject the newer patch release.'
        }
    }
    Assert-CallerState

    Assert-RejectedInput (Join-Path $root '.go-version') '0.0.0' 'Build requires go0.0.0'
    $installedVersion = [version] $toolchain.Substring(2)
    $newerMinimum = "$($installedVersion.Major).$($installedVersion.Minor).$($installedVersion.Build + 1)"
    Assert-RejectedInput (Join-Path $root '.go-version') $newerMinimum "Build requires go$newerMinimum"
    Assert-RejectedInput (Join-Path $root 'web/vendor/dagre-LICENSE') 'damaged asset' 'Asset checksum mismatch'
    $bundle = Join-Path $root 'web/vendor/dagre-1.1.8.min.js'
    $modifiedBundle = [IO.File]::ReadAllText($bundle).Replace("`n", "`r`n") + "`r`n// unexpected edit"
    Assert-RejectedInput $bundle $modifiedBundle 'not just CRLF line endings'
    Assert-RejectedInput (Join-Path $root 'cmd/ldm/main.go') 'invalid Go source' 'go build'
    $afterFailures = @($outputs | ForEach-Object { (Get-FileHash -LiteralPath $_).Hash })
    if (($first -join ',') -ne ($afterFailures -join ',')) { throw 'Failed build replaced valid outputs.' }
    if (@(Get-ChildItem -LiteralPath (Join-Path $root 'bin') -Filter '.package-*' -Force).Count) {
        throw 'Build left staging directories behind.'
    }

    if (-not $SkipRuntime) {
        # Only the executable is present in its working directory.
        $runtime = Join-Path $temporary 'runtime'
        New-Item -ItemType Directory -Path $runtime | Out-Null
        $binary = Join-Path $runtime 'ldm.exe'
        Copy-Item -LiteralPath (Join-Path $package 'ldm.exe') -Destination $binary
        & $binary help
        if ($LASTEXITCODE -ne 0) { throw 'Packaged executable help failed.' }
        $process = New-Object System.Diagnostics.Process
        $process.StartInfo.FileName = $binary
        $process.StartInfo.Arguments = 'serve --fixture reference --port 0 --no-open'
        $process.StartInfo.WorkingDirectory = $runtime
        $process.StartInfo.UseShellExecute = $false
        $process.StartInfo.RedirectStandardOutput = $true
        $started = $false
        try {
            $started = $process.Start()
            if (-not $started) { throw 'Fixture process did not start.' }
            $startup = [Diagnostics.Stopwatch]::StartNew()
            $startupLines = @()
            $url = $null
            while ($startup.ElapsedMilliseconds -lt 15000) {
                $line = $process.StandardOutput.ReadLineAsync()
                $remaining = [Math]::Max(1, 15000 - [int] $startup.ElapsedMilliseconds)
                if (-not $line.Wait($remaining) -or $null -eq $line.Result) { break }
                $startupLines += $line.Result
                if ($line.Result -match '^http://127\.0\.0\.1:[0-9]+$') {
                    $url = $line.Result
                    break
                }
            }
            if (-not $url) {
                throw "Fixture server did not publish a loopback URL. Output: $($startupLines -join ' | ')"
            }
            $response = Join-Path $temporary 'response'
            foreach ($asset in @('index.html', 'app.js', 'graph.js', 'layout-worker.js', 'style.css', 'graph.css', 'vendor/dagre-1.1.8.min.js')) {
                Invoke-WebRequest -UseBasicParsing -Uri "$url/$asset" -OutFile $response -TimeoutSec 10
                if ((Get-FileHash -LiteralPath $response).Hash -ne (Get-FileHash -LiteralPath (Join-Path $root "web/$asset")).Hash) {
                    throw "Embedded asset mismatch: $asset"
                }
            }
            $demo = Invoke-RestMethod -Uri "$url/api/v1/demo" -TimeoutSec 10
            $body = @{ selection = $demo.cases[0].selection } | ConvertTo-Json -Depth 20
            $map = Invoke-RestMethod -Uri "$url/api/v1/map" -Method Post -ContentType 'application/json' -Body $body -TimeoutSec 10
            if ($map.nodes.Count -eq 0 -or $map.edges.Count -eq 0) { throw 'Fixture map is empty.' }
        } finally {
            if ($started -and -not $process.HasExited) { $process.Kill(); $process.WaitForExit() }
            $process.Dispose()
        }
    }
    Write-Output 'PASS: Windows package, repeatability, checksums, input failures and caller state.'
} finally {
    Pop-Location
    [Environment]::SetEnvironmentVariable('GOFLAGS', $oldFlags, 'Process')
    [Environment]::SetEnvironmentVariable('GOOS', $oldTarget, 'Process')
    Remove-Item -LiteralPath $temporary -Recurse -Force
}
