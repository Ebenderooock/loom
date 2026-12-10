#Requires -Version 5.1
Set-StrictMode -Version Latest
$ErrorActionPreference = 'Stop'
$build = Join-Path $PSScriptRoot 'build-msi.ps1'
function Expect-VersionFailure([string]$Tag, [string]$Version, [string]$Message) {
    try {
        & $build -BinaryPath 'missing.exe' -Architecture amd64 -ReleaseTag $Tag `
            -MsiVersion $Version -OutputDirectory 'unused'
    } catch {
        if ($_.Exception.Message -like "*$Message*") { return }
        throw "Unexpected error for ${Tag}: $($_.Exception.Message)"
    }
    throw "Expected validation error for $Tag"
}
Expect-VersionFailure 'v1.2.3-pre.1' '0.0.0' 'must equal 1.2.301'
Expect-VersionFailure 'v1.2.3-pre.98' '0.0.0' 'must equal 1.2.398'
Expect-VersionFailure 'v1.2.3' '0.0.0' 'must equal 1.2.399'
Expect-VersionFailure 'v255.255.655-pre.35' '0.0.0' 'must equal 255.255.65535'
Expect-VersionFailure 'v256.1.0' '0.0.0' 'outside the supported'
Expect-VersionFailure 'v1.2.655-pre.36' '0.0.0' 'outside the supported'
Expect-VersionFailure 'v1.2.655' '0.0.0' 'outside the supported'
Expect-VersionFailure 'v1.2.3-pre.99' '0.0.0' 'outside the supported'
Expect-VersionFailure 'v1.2.3-pre.0' '0.0.0' 'must be canonical'
Expect-VersionFailure 'v01.2.3' '0.0.0' 'must be canonical'
Expect-VersionFailure 'v1.2.3-prelease.1' '0.0.0' 'must be canonical'
Write-Host 'PASS: MSI version mapping and limits.'
