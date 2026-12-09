#Requires -Version 5.1
#Requires -RunAsAdministrator
# Only for a disposable Windows runner without any existing Loom installation.
[CmdletBinding()]
param(
    [Parameter(Mandatory = $true)][string]$Amd64Binary,
    [Parameter(Mandatory = $true)][string]$Amd64UpgradeBinary,
    [Parameter(Mandatory = $true)][string]$Arm64Binary,
    [Parameter(Mandatory = $true)][string]$OutputDirectory
)
Set-StrictMode -Version Latest
$ErrorActionPreference = 'Stop'
$base = Join-Path ([Environment]::GetFolderPath('CommonApplicationData')) 'Loom'
$install = Join-Path ([Environment]::GetFolderPath('ProgramFiles')) 'Loom'
if ((Get-Service Loom, LoomUpdater -ErrorAction SilentlyContinue) -or
    (Test-Path -LiteralPath $base) -or (Test-Path -LiteralPath $install)) {
    throw 'MSI smoke test requires a disposable runner without existing Loom state.'
}
$build = Join-Path $PSScriptRoot 'build-msi.ps1'
foreach ($tag in @('v0.1.0-pre.1', 'v0.1.0-pre.2', 'v0.1.0')) {
    $number = if ($tag -eq 'v0.1.0-pre.1') { '0.1.1' } elseif ($tag -eq 'v0.1.0-pre.2') { '0.1.2' } else { '0.1.99' }
    $payload = if ($tag -eq 'v0.1.0-pre.1') { $Amd64Binary } else { $Amd64UpgradeBinary }
    & $build -BinaryPath $payload -Architecture amd64 -ReleaseTag $tag -MsiVersion $number -OutputDirectory $OutputDirectory
}
& $build -BinaryPath $Arm64Binary -Architecture arm64 -ReleaseTag 'v0.1.0-pre.1' -MsiVersion '0.1.1' -OutputDirectory $OutputDirectory
$duplicateDir = Join-Path $OutputDirectory 'duplicate'
& $build -BinaryPath $Amd64Binary -Architecture amd64 -ReleaseTag 'v0.1.0-pre.1' -MsiVersion '0.1.1' -OutputDirectory $duplicateDir
$duplicate = Join-Path $duplicateDir 'loom_0.1.0-pre.1_windows_amd64.msi'
$first = Join-Path $OutputDirectory 'loom_0.1.0-pre.1_windows_amd64.msi'
$second = Join-Path $OutputDirectory 'loom_0.1.0-pre.2_windows_amd64.msi'
$stable = Join-Path $OutputDirectory 'loom_0.1.0_windows_amd64.msi'
$arm = Join-Path $OutputDirectory 'loom_0.1.0-pre.1_windows_arm64.msi'
$installer = New-Object -ComObject WindowsInstaller.Installer
function Get-MsiProperty([string]$Path, [string]$Name) {
    $db = $installer.OpenDatabase((Resolve-Path -LiteralPath $Path).ProviderPath, 0)
    $view = $db.OpenView("SELECT ``Value`` FROM ``Property`` WHERE ``Property``='$Name'")
    $view.Execute()
    $record = $view.Fetch()
    if ($null -eq $record) { throw "Missing MSI property: $Name" }
    $value = $record.StringData(1)
    $view.Close()
    return $value
}
function Invoke-Msi([string[]]$Arguments, [bool]$ExpectSuccess = $true) {
    $log = Join-Path $OutputDirectory ("msi-" + [Guid]::NewGuid().ToString('N') + '.log')
    $Arguments += @('/L*v', "`"$log`"")
    $result = Start-Process -FilePath "$env:SystemRoot\System32\msiexec.exe" -ArgumentList $Arguments -Wait -PassThru
    if (($result.ExitCode -eq 0) -ne $ExpectSuccess) {
        if (Test-Path -LiteralPath $log) { Get-Content -LiteralPath $log -Tail 80 | Write-Host }
        throw "Unexpected msiexec exit code $($result.ExitCode) for $($Arguments -join ' ')"
    }
}
function Wait-Ready {
    $deadline = [DateTime]::UtcNow.AddSeconds(90)
    while ([DateTime]::UtcNow -lt $deadline) {
        try {
            if ((Invoke-WebRequest -UseBasicParsing -Uri 'http://127.0.0.1:1925/readyz' -TimeoutSec 3).StatusCode -eq 200) { return }
        } catch { Start-Sleep -Seconds 1 }
    }
    throw 'Loom did not become ready in 90 seconds.'
}
function Assert-InstalledService([string]$expectedBinary, [string]$currentProduct, [string]$oldProduct = '') {
    $service = Get-CimInstance Win32_Service -Filter "Name='Loom'"
    if (-not $service -or $service.State -ne 'Running' -or
        $service.StartName -ne 'NT AUTHORITY\LocalService') {
        throw 'Loom service is missing, stopped, or running under an unexpected account.'
    }
    $exe = Join-Path $install 'loom.exe'
    if (-not $service.PathName.StartsWith(('"{0}" service --config "' -f $exe), [StringComparison]::OrdinalIgnoreCase)) {
        throw "Unexpected Loom service executable: $($service.PathName)"
    }
    if ((Get-FileHash -LiteralPath $exe).Hash -ne (Get-FileHash -LiteralPath $expectedBinary).Hash) {
        throw 'Installed Loom executable does not match the expected upgrade payload.'
    }
    if ($installer.ProductState($currentProduct) -ne 5) { throw 'New MSI product is not installed.' }
    if ($oldProduct -and $installer.ProductState($oldProduct) -eq 5) { throw 'Old MSI product remains installed.' }
}
$products = @($first, $second, $stable) | ForEach-Object { Get-MsiProperty $_ 'ProductCode' }
if ((Get-FileHash -LiteralPath $Amd64Binary).Hash -eq (Get-FileHash -LiteralPath $Amd64UpgradeBinary).Hash) {
    throw 'Initial and upgrade payloads must differ to verify file replacement.'
}
if ((Get-MsiProperty $first 'ProductVersion') -ne '0.1.1' -or
    (Get-MsiProperty $stable 'ProductVersion') -ne '0.1.99' -or
    (Get-MsiProperty $arm 'UpgradeCode') -eq (Get-MsiProperty $first 'UpgradeCode')) {
    throw 'Unexpected MSI version or architecture upgrade codes.'
}
try {
    # Existing unmanaged services must never be taken over.
    New-Service -Name Loom -BinaryPathName "`"$Amd64Binary`" service" -StartupType Manual | Out-Null
    try { Invoke-Msi @('/i', "`"$first`"", '/qn', '/norestart') $false }
    finally {
        & "$env:SystemRoot\System32\sc.exe" delete Loom
        if ($LASTEXITCODE -ne 0) { throw 'Failed to remove test-only unmanaged service.' }
    }
    # The candidate marker alone also blocks migration even without a helper service.
    New-Item -ItemType Directory -Path $install -Force | Out-Null
    New-Item -ItemType File -Path (Join-Path $install 'updater-managed') | Out-Null
    Invoke-Msi @('/i', "`"$first`"", '/qn', '/norestart') $false
    Remove-Item -LiteralPath $install -Recurse -Force
    # Never adopt pre-existing ProgramData, even if it looks like an old install.
    New-Item -ItemType Directory -Path $base -Force | Out-Null
    $preexisting = Join-Path $base 'preexisting.txt'
    Set-Content -LiteralPath $preexisting -Value 'must not change'
    Invoke-Msi @('/i', "`"$first`"", '/qn', '/norestart') $false
    if ((Get-Content -LiteralPath $preexisting -Raw).Trim() -ne 'must not change') {
        throw 'Initial installation modified existing ProgramData.'
    }
    Remove-Item -LiteralPath $base -Recurse -Force
    $initialVictim = Join-Path $env:RUNNER_TEMP ("loom-msi-initial-" + [Guid]::NewGuid().ToString('N'))
    New-Item -ItemType Directory -Path $initialVictim | Out-Null
    Set-Content -LiteralPath (Join-Path $initialVictim 'sentinel') -Value 'must not change'
    try {
        New-Item -ItemType Junction -Path $base -Target $initialVictim | Out-Null
        Invoke-Msi @('/i', "`"$first`"", '/qn', '/norestart') $false
        if ((Get-Content -LiteralPath (Join-Path $initialVictim 'sentinel') -Raw).Trim() -ne 'must not change') {
            throw 'Initial installation modified a reparse target.'
        }
    } finally {
        if (Test-Path -LiteralPath $base) { [System.IO.Directory]::Delete($base) }
        Remove-Item -LiteralPath $initialVictim -Recurse -Force
    }
    Invoke-Msi @('/i', "`"$first`"", '/qn', '/norestart')
    Wait-Ready
    Assert-InstalledService $Amd64Binary $products[0]
    Invoke-Msi @('/i', "`"$duplicate`"", '/qn', '/norestart') $false
    $service = Get-CimInstance Win32_Service -Filter "Name='Loom'"
    if ($service.StartName -ne 'NT AUTHORITY\LocalService' -or $service.PathName -notmatch '" service --config "') {
        throw 'Unexpected service identity or executable command.'
    }
    foreach ($path in @($install, $base, (Join-Path $base 'config'), (Join-Path $base 'data'), (Join-Path $base 'logs'))) {
        $acl = Get-Acl -LiteralPath $path
        if (-not $acl.AreAccessRulesProtected) { throw "Unprotected ACL: $path" }
        $ls = $acl.Access | Where-Object { $_.IdentityReference.Translate([System.Security.Principal.SecurityIdentifier]).Value -eq 'S-1-5-19' }
        if (-not $ls) { throw "LocalService ACE missing: $path" }
        if ($path -eq $install -and ($ls.FileSystemRights -band [System.Security.AccessControl.FileSystemRights]::WriteData)) {
            throw 'LocalService can write the executable directory.'
        }
    }
    $exe = Join-Path $install 'loom.exe'
    $exeHash = (Get-FileHash -LiteralPath $exe -Algorithm SHA256).Hash
    $installAcl = Get-Acl -LiteralPath $install
    try {
        $badInstallAcl = Get-Acl -LiteralPath $install
        $everyone = New-Object System.Security.Principal.SecurityIdentifier('S-1-1-0')
        $writeRule = New-Object System.Security.AccessControl.FileSystemAccessRule(
            $everyone, 'Modify', 'ContainerInherit,ObjectInherit', 'None', 'Allow')
        $badInstallAcl.AddAccessRule($writeRule)
        Set-Acl -LiteralPath $install -AclObject $badInstallAcl
        Invoke-Msi @('/fa', "`"$first`"", '/qn', '/norestart') $false
        if ((Get-FileHash -LiteralPath $exe -Algorithm SHA256).Hash -ne $exeHash) {
            throw 'Repair modified the executable under an unsafe installation ACL.'
        }
    } finally { Set-Acl -LiteralPath $install -AclObject $installAcl }
    $config = Join-Path $base 'config\loom.yaml'
    $dbPath = Join-Path $base 'data\loom.db'
    if (-not (Test-Path $config) -or -not (Test-Path $dbPath)) { throw 'First-install config or database missing.' }
    Add-Content -LiteralPath $config -Value '# retention sentinel'
    $configHash = (Get-FileHash $config -Algorithm SHA256).Hash
    $sentinel = Join-Path $base 'data\retention.txt'
    Set-Content -LiteralPath $sentinel -Value 'must survive'
    # Both repair and upgrade must refuse reparse points without touching the
    # target. The test owns both paths and restores the directory in finally.
    $controller = Get-Service Loom
    try {
        $controller.Stop()
        $controller.WaitForStatus('Stopped', [TimeSpan]::FromSeconds(120))
    } finally { $controller.Dispose() }
    $configDir = Join-Path $base 'config'
    $savedDir = Join-Path $base 'config.saved'
    $victim = Join-Path $env:RUNNER_TEMP ("loom-msi-victim-" + [Guid]::NewGuid().ToString('N'))
    New-Item -ItemType Directory -Path $victim | Out-Null
    Set-Content -LiteralPath (Join-Path $victim 'loom.yaml') -Value 'victim must survive'
    Move-Item -LiteralPath $configDir -Destination $savedDir
    try {
        New-Item -ItemType Junction -Path $configDir -Target $victim | Out-Null
        Invoke-Msi @('/fa', "`"$first`"", '/qn', '/norestart') $false
        Invoke-Msi @('/i', "`"$second`"", '/qn', '/norestart') $false
        if ((Get-Content -LiteralPath (Join-Path $victim 'loom.yaml') -Raw).Trim() -ne 'victim must survive') {
            throw 'Repair or upgrade modified the reparse target.'
        }
    } finally {
        if (Test-Path -LiteralPath $configDir) { [System.IO.Directory]::Delete($configDir) }
        Move-Item -LiteralPath $savedDir -Destination $configDir
        Remove-Item -LiteralPath $victim -Recurse -Force
    }
    # An unexpected ACL is rejected rather than being repaired by SYSTEM.
    $originalAcl = Get-Acl -LiteralPath $configDir
    try {
        $badAcl = Get-Acl -LiteralPath $configDir
        $everyone = New-Object System.Security.Principal.SecurityIdentifier('S-1-1-0')
        $rule = New-Object System.Security.AccessControl.FileSystemAccessRule(
            $everyone, 'Modify', 'ContainerInherit,ObjectInherit', 'None', 'Allow')
        $badAcl.AddAccessRule($rule)
        Set-Acl -LiteralPath $configDir -AclObject $badAcl
        Invoke-Msi @('/fa', "`"$first`"", '/qn', '/norestart') $false
    } finally { Set-Acl -LiteralPath $configDir -AclObject $originalAcl }
    Invoke-Msi @('/fa', "`"$first`"", '/qn', '/norestart')
    Wait-Ready
    Assert-InstalledService $Amd64Binary $products[0]
    Invoke-Msi @('/i', "`"$second`"", '/qn', '/norestart')
    Wait-Ready
    Assert-InstalledService $Amd64UpgradeBinary $products[1] $products[0]
    Invoke-Msi @('/i', "`"$first`"", '/qn', '/norestart') $false
    Invoke-Msi @('/i', "`"$stable`"", '/qn', '/norestart')
    Wait-Ready
    Assert-InstalledService $Amd64UpgradeBinary $products[2] $products[1]
    if ((Get-FileHash $config -Algorithm SHA256).Hash -ne $configHash) { throw 'Repair or upgrade changed configuration.' }
    Invoke-Msi @('/x', $products[2], '/qn', '/norestart')
    if (Get-Service Loom -ErrorAction SilentlyContinue) { throw 'Service remains after uninstall.' }
    foreach ($path in @($config, $dbPath, $sentinel, (Join-Path $base 'logs\loom.log'))) {
        if (-not (Test-Path -LiteralPath $path)) { throw "Uninstall removed $path" }
    }
    # A fresh install over preserved data must refuse it without modification.
    Invoke-Msi @('/i', "`"$stable`"", '/qn', '/norestart') $false
    if ((Get-FileHash $config -Algorithm SHA256).Hash -ne $configHash) { throw 'Refused reinstall changed retained configuration.' }
    Write-Host 'PASS: MSI lifecycle, unsafe-path refusal and preserved-data uninstall.'
} finally {
    foreach ($product in $products) {
        $process = Start-Process -FilePath "$env:SystemRoot\System32\msiexec.exe" -ArgumentList @('/x', $product, '/qn', '/norestart') -Wait -PassThru
        if ($process.ExitCode -notin @(0, 1605)) { Write-Warning "MSI cleanup returned $($process.ExitCode)." }
    }
    if (Get-Service Loom -ErrorAction SilentlyContinue) {
        Write-Warning 'Loom service still exists; retaining test directories.'
    } else {
        Remove-Item -LiteralPath $base, $install -Recurse -Force -ErrorAction SilentlyContinue
    }
}
