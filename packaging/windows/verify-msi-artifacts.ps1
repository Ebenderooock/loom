#Requires -Version 5.1
[CmdletBinding()]
param(
    [Parameter(Mandatory = $true)][string]$DownloadDirectory,
    [Parameter(Mandatory = $true)][string]$FixtureDirectory,
    [Parameter(Mandatory = $true)][string]$SourceSha
)
Set-StrictMode -Version Latest
$ErrorActionPreference = 'Stop'
function Assert-Hashes([string]$Directory, [string[]]$Names) {
    $lines = @(Get-Content -LiteralPath (Join-Path $Directory 'checksums.txt'))
    foreach ($name in $Names) {
        $hash = (Get-FileHash -LiteralPath (Join-Path $Directory $name) -Algorithm SHA256).Hash.ToLowerInvariant()
        $expected = "$hash  $name"
        if (@($lines | Where-Object { $_ -ceq $expected }).Count -ne 1) {
            throw "Missing or incorrect SHA-256 for $name"
        }
    }
}
if ((Get-Content -LiteralPath (Join-Path $FixtureDirectory 'source.txt') -Raw).Trim() -cne $SourceSha) {
    throw 'Fixture source SHA does not match the workflow source.'
}
$description = Get-Content -LiteralPath (Join-Path $DownloadDirectory 'TEST-BUILD.txt')
if (@($description | Where-Object { $_ -ceq "Source: $SourceSha" }).Count -ne 1) {
    throw 'Download source SHA does not match the workflow source.'
}
$build = (Get-Content -LiteralPath (Join-Path $FixtureDirectory 'build.txt') -Raw).Trim()
if (@($description | Where-Object { $_ -ceq "Build: $build" }).Count -ne 1) {
    throw 'Download and fixtures came from different build attempts.'
}
Assert-Hashes $DownloadDirectory @(
    'loom_0.0.0-pre.1_windows_amd64.msi', 'loom_0.0.0-pre.1_windows_arm64.msi')
Assert-Hashes $FixtureDirectory @(
    'loom-amd64.exe', 'loom-amd64-upgrade.exe', 'loom_0.1.0-pre.2_windows_amd64.msi',
    'loom_0.1.0_windows_amd64.msi', 'duplicate/loom_0.0.0-pre.1_windows_amd64.msi', 'source.txt', 'build.txt')
Write-Host "Verified candidate and fixture SHA-256 hashes for source $SourceSha."
