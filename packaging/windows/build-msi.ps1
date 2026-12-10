#Requires -Version 5.1
<#
Build an unsigned MSI from a separately built Windows release executable.
The canonical release tag, not the executable's embedded build version,
determines the numeric MSI ProductVersion.
#>
[CmdletBinding()]
param(
    [Parameter(Mandatory = $true)][string]$BinaryPath,
    [Parameter(Mandatory = $true)][ValidateSet('amd64', 'arm64')][string]$Architecture,
    [Parameter(Mandatory = $true)][string]$ReleaseTag,
    [Parameter(Mandatory = $true)][string]$MsiVersion,
    [Parameter(Mandatory = $true)][string]$OutputDirectory
)
Set-StrictMode -Version Latest
$ErrorActionPreference = 'Stop'

if ($ReleaseTag -cnotmatch '^v(0|[1-9][0-9]{0,2})\.(0|[1-9][0-9]{0,2})\.(0|[1-9][0-9]{0,2})(?:-pre\.([1-9][0-9]?))?$') {
    throw 'ReleaseTag must be canonical vX.Y.Z or vX.Y.Z-pre.N (N=1..98).'
}
$major = [int]$Matches[1]; $minor = [int]$Matches[2]; $patch = [int]$Matches[3]
$sequence = if ($Matches[4]) { [int]$Matches[4] } else { 99 }
if (($major -gt 255) -or ($minor -gt 255) -or
    ($Matches[4] -and $sequence -gt 98) -or (($patch * 100 + $sequence) -gt 65535)) {
    throw 'Release tag is outside the supported MSI version range.'
}
$expected = '{0}.{1}.{2}' -f $major, $minor, ($patch * 100 + $sequence)
if ($MsiVersion -cne $expected) { throw "MsiVersion must equal $expected for $ReleaseTag." }

$binary = (Resolve-Path -LiteralPath $BinaryPath).ProviderPath
if (-not (Test-Path -LiteralPath $binary -PathType Leaf)) { throw 'BinaryPath must be a file.' }
# Reject mismatched PE architectures without running an untrusted release binary.
$stream = [System.IO.File]::OpenRead($binary)
try {
    $reader = New-Object System.IO.BinaryReader($stream)
    if ($stream.Length -lt 64 -or $reader.ReadUInt16() -ne 0x5a4d) { throw 'Not a PE executable.' }
    $stream.Position = 0x3c
    $offset = $reader.ReadUInt32()
    if ($offset -gt ($stream.Length - 6)) { throw 'Invalid PE header offset.' }
    $stream.Position = $offset
    if ($reader.ReadUInt32() -ne 0x00004550) { throw 'Invalid PE signature.' }
    $machine = $reader.ReadUInt16()
    $expectedMachine = if ($Architecture -eq 'amd64') { 0x8664 } else { 0xaa64 }
    if ($machine -ne $expectedMachine) { throw 'PE architecture does not match Architecture.' }
} finally { $stream.Dispose() }

$wix = Get-Command wix -CommandType Application -ErrorAction Stop
$wixVersion = & $wix.Source --version
if ($LASTEXITCODE -ne 0 -or ($wixVersion -join "`n") -notmatch '^5\.0\.2(?:\+|$)') {
    throw 'WiX CLI 5.0.2 is required.'
}
$ids = if ($Architecture -eq 'amd64') {
    @{
        UpgradeCode = 'd829dbd3-fb71-5284-9484-c044ee742770'
        ExecutableGuid = 'daafb1b8-d61d-58c1-9817-56c6b6a76136'
        TrayGuid = 'da9b09e1-6349-50fc-990b-1a2f549516a8'
        UserActionSuffix = 'X64'
    }
} else {
    @{
        UpgradeCode = '96fef23a-2868-51b6-b366-b083e22a00cb'
        ExecutableGuid = 'e53a281c-4c66-52e6-a67e-87114e358f91'
        TrayGuid = '9e973683-bb77-54c7-9163-59097085c9ee'
        UserActionSuffix = 'A64'
    }
}
New-Item -ItemType Directory -Force -Path $OutputDirectory | Out-Null
$output = Join-Path (Resolve-Path -LiteralPath $OutputDirectory).ProviderPath "loom_$($ReleaseTag.Substring(1))_windows_$Architecture.msi"
if (Test-Path -LiteralPath $output) { throw "Output already exists: $output" }
$temp = Join-Path ([System.IO.Path]::GetTempPath()) ("loom-msi-" + [Guid]::NewGuid().ToString('N'))
$saved = @{}
$names = @('GOOS', 'GOARCH', 'CGO_ENABLED', 'GOFLAGS', 'GOEXPERIMENT', 'GOTOOLCHAIN', 'GOWORK', 'GOENV')
foreach ($name in $names) {
    $item = Get-Item -LiteralPath "Env:$name" -ErrorAction SilentlyContinue
    $saved[$name] = if ($null -eq $item) { $null } else { $item.Value }
}
New-Item -ItemType Directory -Path $temp | Out-Null
try {
    $env:GOOS = 'windows'; $env:GOARCH = $Architecture; $env:CGO_ENABLED = '0'
    $env:GOFLAGS = ''; $env:GOEXPERIMENT = ''; $env:GOTOOLCHAIN = 'local'
    $env:GOWORK = 'off'; $env:GOENV = 'off'
    $go = Get-Command go -CommandType Application -ErrorAction Stop
    $goVersion = & $go.Source env GOVERSION
    if ($LASTEXITCODE -ne 0 -or $goVersion -cne 'go1.26.11') { throw 'Go 1.26.11 is required for the setup helper.' }
    $helper = Join-Path $temp 'loom-msi-setup.exe'
    Push-Location (Join-Path $PSScriptRoot '..\..')
    try {
        & $go.Source build -trimpath -buildvcs=false -mod=readonly -o $helper ./cmd/loom-msi-setup
        if ($LASTEXITCODE -ne 0) { throw 'Native MSI setup helper build failed.' }
    } finally { Pop-Location }
    $definitions = @('-d', "MsiVersion=$MsiVersion", '-d', "BinaryPath=$binary", '-d', "SetupHelperPath=$helper")
    foreach ($key in $ids.Keys) { $definitions += @('-d', "$key=$($ids[$key])") }
    $wixArch = if ($Architecture -eq 'amd64') { 'x64' } else { 'arm64' }
    & $wix.Source build -arch $wixArch -b $PSScriptRoot @definitions `
        -ext WixToolset.UI.wixext/5.0.2 -ext WixToolset.Util.wixext/5.0.2 `
        (Join-Path $PSScriptRoot 'loom.wxs') (Join-Path $PSScriptRoot 'loom-ui.wxs') -o $output
    if ($LASTEXITCODE -ne 0) { throw "WiX build failed ($LASTEXITCODE)." }
    if (-not (Test-Path -LiteralPath $output -PathType Leaf)) { throw 'WiX did not produce the MSI.' }
} finally {
    foreach ($name in $names) {
        if ($null -eq $saved[$name]) { Remove-Item -LiteralPath "Env:$name" -ErrorAction SilentlyContinue }
        else { Set-Item -LiteralPath "Env:$name" -Value $saved[$name] }
    }
    Remove-Item -LiteralPath $temp -Recurse -Force -ErrorAction SilentlyContinue
}
Write-Host "Built unsigned MSI: $output (ProductVersion $MsiVersion)"
