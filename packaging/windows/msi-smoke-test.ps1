#Requires -Version 5.1
#Requires -RunAsAdministrator
# Only for a disposable Windows runner without any existing Loom installation.
[CmdletBinding()]
param(
    [Parameter(Mandatory = $true)][string]$DownloadDirectory,
    [Parameter(Mandatory = $true)][string]$FixtureDirectory,
    [Parameter(Mandatory = $true)][string]$OutputDirectory,
    [Parameter(Mandatory = $true)][ValidateSet('virtual', 'localservice', 'tray', 'core', 'accounts')][string]$Suite
)
Set-StrictMode -Version Latest
$ErrorActionPreference = 'Stop'
$script:MsiTimedOut = $false
$base = Join-Path ([Environment]::GetFolderPath('CommonApplicationData')) 'Loom'
$install = Join-Path ([Environment]::GetFolderPath('ProgramFiles')) 'Loom'
$testSuffix = [Guid]::NewGuid().ToString('N')
$downloads = Join-Path ([IO.Path]::GetPathRoot($install)) "LoomMsiDownloads-$testSuffix"
$library = Join-Path ([IO.Path]::GetPathRoot($install)) "LoomMsiLibrary-$testSuffix"
if ((Get-Service Loom, LoomUpdater -ErrorAction SilentlyContinue) -or
    (Test-Path -LiteralPath $base) -or (Test-Path -LiteralPath $install)) {
    throw 'MSI smoke test requires a disposable runner without existing Loom state.'
}
New-Item -ItemType Directory -Force -Path $OutputDirectory | Out-Null
$Amd64Binary = Join-Path $FixtureDirectory 'loom-amd64.exe'
$Amd64UpgradeBinary = Join-Path $FixtureDirectory 'loom-amd64-upgrade.exe'
$duplicate = Join-Path $FixtureDirectory 'duplicate\loom_0.0.0-pre.1_windows_amd64.msi'
# Install the exact downloadable bytes, not a separately authored equivalent.
$first = Join-Path $DownloadDirectory 'loom_0.0.0-pre.1_windows_amd64.msi'
$second = Join-Path $FixtureDirectory 'loom_0.1.0-pre.2_windows_amd64.msi'
$stable = Join-Path $FixtureDirectory 'loom_0.1.0_windows_amd64.msi'
$arm = Join-Path $DownloadDirectory 'loom_0.0.0-pre.1_windows_arm64.msi'
$installer = New-Object -ComObject WindowsInstaller.Installer
function Get-MsiProperty([string]$Path, [string]$Name) {
    $db = $null; $view = $null; $record = $null
    try {
        $db = $installer.OpenDatabase((Resolve-Path -LiteralPath $Path).ProviderPath, 0)
        $view = $db.OpenView("SELECT ``Value`` FROM ``Property`` WHERE ``Property``='$Name'")
        # COM methods must not leak return values into this function's pipeline.
        $null = $view.Execute()
        $record = $view.Fetch()
        if ($null -eq $record) { throw "Missing MSI property: $Name in $Path" }
        return [string]$record.StringData(1)
    } finally {
        if ($null -ne $view) { $null = $view.Close() }
        foreach ($com in @($record, $view, $db)) {
            if ($null -ne $com) { $null = [Runtime.InteropServices.Marshal]::FinalReleaseComObject($com) }
        }
    }
}
Add-Type -TypeDefinition @'
using System;
using System.IO;
using System.Runtime.InteropServices;
public static class LoomMsiBinary {
    [DllImport("msi.dll", CharSet = CharSet.Unicode)] static extern uint MsiOpenDatabaseW(string path, IntPtr persist, out IntPtr db);
    [DllImport("msi.dll", CharSet = CharSet.Unicode)] static extern uint MsiDatabaseOpenViewW(IntPtr db, string query, out IntPtr view);
    [DllImport("msi.dll")] static extern uint MsiViewExecute(IntPtr view, IntPtr record);
    [DllImport("msi.dll")] static extern uint MsiViewFetch(IntPtr view, out IntPtr record);
    [DllImport("msi.dll")] static extern uint MsiRecordReadStream(IntPtr record, uint field, byte[] buffer, ref uint size);
    [DllImport("msi.dll")] static extern uint MsiCloseHandle(IntPtr handle);
    public static void Extract(string msi, string name, string destination) {
        IntPtr db = IntPtr.Zero, view = IntPtr.Zero, record = IntPtr.Zero;
        try {
            Check(MsiOpenDatabaseW(msi, IntPtr.Zero, out db));
            Check(MsiDatabaseOpenViewW(db, "SELECT `Data` FROM `Binary` WHERE `Name`='" + name + "'", out view));
            Check(MsiViewExecute(view, IntPtr.Zero));
            Check(MsiViewFetch(view, out record));
            using (var output = File.Create(destination)) {
                var buffer = new byte[65536];
                while (true) {
                    uint size = (uint)buffer.Length;
                    Check(MsiRecordReadStream(record, 1, buffer, ref size));
                    if (size == 0) { break; }
                    output.Write(buffer, 0, (int)size);
                }
            }
        } finally {
            foreach (var h in new[] { record, view, db }) { if (h != IntPtr.Zero) { MsiCloseHandle(h); } }
        }
    }
    static void Check(uint status) { if (status != 0) { throw new InvalidOperationException("MSI API error " + status); } }
}
'@
# Custom-action stderr never reaches the MSI log. Rerun a failed read-only
# preflight helper command directly so CI shows the actual refusal reason.
function Show-HelperRefusal([string]$Log) {
    if (-not (Test-Path -LiteralPath $Log)) { return }
    $match = Select-String -LiteralPath $Log -Pattern 'Error 1722\..*command: (preflight-(?:new|existing) .+)$' | Select-Object -Last 1
    if ($null -eq $match) { return }
    $command = $match.Matches[0].Groups[1].Value.Trim()
    $helper = Join-Path $OutputDirectory ("loom-msi-setup-" + [Guid]::NewGuid().ToString('N') + '.exe')
    $stderr = "$helper.stderr"
    try {
        [LoomMsiBinary]::Extract((Resolve-Path -LiteralPath $first).ProviderPath, 'SetupHelper', $helper)
        $process = Start-Process -FilePath $helper -ArgumentList $command -NoNewWindow -Wait -PassThru -RedirectStandardError $stderr
        Write-Host ("Setup helper rerun '{0}' exited {1}: {2}" -f $command, $process.ExitCode, (Get-Content -LiteralPath $stderr -Raw))
    } catch {
        Write-Host "Setup helper diagnostic unavailable: $($_.Exception.Message)"
    } finally {
        Remove-Item -LiteralPath $helper, $stderr -Force -ErrorAction SilentlyContinue
    }
    foreach ($path in @($install, (Join-Path $install 'loom.exe'))) {
        if (Test-Path -LiteralPath $path) { Write-Host ("{0}: {1}" -f $path, (Get-Acl -LiteralPath $path).Sddl) }
    }
}
# Prints only error excerpts; never property dumps, command lines or any line
# containing the secret, even though LOOM_PASSWORD is a hidden property.
function Show-CredentialLogErrors([string]$Log, [string]$Secret) {
    if (-not (Test-Path -LiteralPath $Log)) { Write-Host 'Real-user MSI log unavailable.'; return }
    $lines = @(Get-Content -LiteralPath $Log)
    $safe = {
        param([string]$Line)
        -not ($Line.Contains($Secret) -or $Line -match 'PASSWORD|Property\(|Command Line|CustomActionData|Wix4CreateUser|Wix4RemoveUser')
    }
    for ($i = 0; $i -lt $lines.Count; $i++) {
        if ($lines[$i] -notmatch 'Return value 3|Error \d{4}|Note: 1: \d{4}|ErrorCode|failed') { continue }
        for ($j = [Math]::Max(0, $i - 6); $j -le $i; $j++) {
            if (& $safe $lines[$j]) { Write-Host $lines[$j] }
        }
    }
}
function Invoke-Msi([string[]]$Arguments, [bool]$ExpectSuccess = $true) {
    $log = Join-Path $OutputDirectory ("msi-" + [Guid]::NewGuid().ToString('N') + '.log')
    $Arguments += @('/L*v', "`"$log`"")
    Write-Host ("MSI {0} {1}: starting (expected success: {2}); log: {3}" -f $Arguments[0], $Arguments[1], $ExpectSuccess, $log)
    $result = Start-Process -FilePath "$env:SystemRoot\System32\msiexec.exe" -ArgumentList $Arguments -PassThru
    if (-not $result.WaitForExit(180000)) {
        $script:MsiTimedOut = $true
        throw "MSI exceeded three minutes; preserve the disposable runner's diagnostics: $log"
    }
    Write-Host ("MSI completed with exit code {0}" -f $result.ExitCode)
    if (($result.ExitCode -eq 0) -ne $ExpectSuccess) {
        if (Test-Path -LiteralPath $log) {
            Select-String -LiteralPath $log -Pattern 'Return value 3' -Context 14, 2 | Out-String | Write-Host
        }
        if ($ExpectSuccess) { Show-HelperRefusal $log }
        Get-WinEvent -FilterHashtable @{
            LogName = 'System'; ProviderName = 'Service Control Manager'
            StartTime = (Get-Date).AddMinutes(-10)
        } -ErrorAction SilentlyContinue | Where-Object { $_.Message -like '*Loom*' } |
            Select-Object TimeCreated, Id, Message | Format-List | Out-String | Write-Host
        $serviceLog = Join-Path $base 'logs\loom.log'
        if (Test-Path -LiteralPath $serviceLog) {
            Select-String -LiteralPath $serviceLog -Pattern '"level"\s*:\s*"(error|fatal)"' |
                Select-Object -Last 10 | Out-String | Write-Host
        }
        throw "Unexpected msiexec exit code $($result.ExitCode); see $log"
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
function Assert-InstalledService([string]$expectedBinary, [string]$currentProduct, [string]$oldProduct = '',
                                 [string]$expectedAccount = 'NT SERVICE\Loom') {
    $service = Get-CimInstance Win32_Service -Filter "Name='Loom'"
    if (-not $service -or $service.State -ne 'Running' -or
        $service.StartName -ne $expectedAccount) {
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
$testUsers = @()
if ((Get-FileHash -LiteralPath $Amd64Binary).Hash -eq (Get-FileHash -LiteralPath $Amd64UpgradeBinary).Hash) {
    throw 'Initial and upgrade payloads must differ to verify file replacement.'
}
$observed = foreach ($path in @($first, $second, $stable, $arm)) {
    [pscustomobject]@{
        File = [IO.Path]::GetFileName($path)
        ProductVersion = Get-MsiProperty $path 'ProductVersion'
        ProductCode = Get-MsiProperty $path 'ProductCode'
        UpgradeCode = Get-MsiProperty $path 'UpgradeCode'
    }
}
Write-Host ('Observed MSI metadata: ' + ($observed | ConvertTo-Json -Compress))
if ($observed[0].ProductVersion -cne '0.0.1' -or
    $observed[1].ProductVersion -cne '0.1.2' -or
    $observed[2].ProductVersion -cne '0.1.99' -or
    $observed[3].ProductVersion -cne '0.0.1' -or
    [Guid]$observed[0].UpgradeCode -ne [Guid]'d829dbd3-fb71-5284-9484-c044ee742770' -or
    [Guid]$observed[3].UpgradeCode -ne [Guid]'96fef23a-2868-51b6-b366-b083e22a00cb') {
    throw ('Unexpected MSI metadata (exact observed values above): ' + ($observed | ConvertTo-Json -Compress))
}
try {
  if ($Suite -in @('virtual', 'localservice', 'tray')) {
    # These independent lanes exercise the actual download before any lengthy
    # lifecycle/security cases, without media paths or pre-created folders.
    Invoke-Msi @('/i', "`"$first`"", '/qn', '/norestart', "LOOM_MODE=$Suite")
    if ($Suite -eq 'tray') {
        if ((Get-Service Loom -ErrorAction SilentlyContinue) -or (Test-Path -LiteralPath $base)) {
            throw 'Tray MSI provisioned a service or ProgramData.'
        }
        $shortcut = Join-Path ([Environment]::GetFolderPath('CommonPrograms')) 'Loom.lnk'
        $shell = New-Object -ComObject WScript.Shell
        $link = $shell.CreateShortcut($shortcut)
        if ($link.TargetPath -ne (Join-Path $install 'loom.exe') -or $link.Arguments -cne 'tray') {
            throw 'Tray Start Menu shortcut does not target loom.exe tray.'
        }
    } else {
        Wait-Ready
        $account = if ($Suite -eq 'localservice') { 'NT AUTHORITY\LocalService' } else { 'NT SERVICE\Loom' }
        Assert-InstalledService $Amd64Binary $products[0] '' $account
    }
    Invoke-Msi @('/x', $products[0], '/qn', '/norestart')
    if (Get-Service Loom -ErrorAction SilentlyContinue) { throw 'Service remains after uninstall.' }
    Write-Host "PASS: downloaded candidate $Suite install and uninstall."
  }
  if ($Suite -eq 'core') {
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
    $refusalLog = Get-ChildItem -LiteralPath $OutputDirectory -Filter 'msi-*.log' |
        Sort-Object LastWriteTime -Descending | Select-Object -First 1
    if (-not (Select-String -LiteralPath $refusalLog.FullName -SimpleMatch 'Existing Loom data found at')) {
        throw 'Existing data did not produce an actionable installer error.'
    }
    if ((Get-Service Loom -ErrorAction SilentlyContinue) -or (Test-Path -LiteralPath $install)) {
        throw 'Existing-data refusal occurred after installation changes.'
    }
    Invoke-Msi @('/i', "`"$first`"", '/qn', '/norestart', 'LOOM_MODE=tray')
    if (Get-Service Loom -ErrorAction SilentlyContinue) {
        throw 'Tray installation with retained service data created a service.'
    }
    Invoke-Msi @('/x', $products[0], '/qn', '/norestart')
    if ((Get-Content -LiteralPath $preexisting -Raw).Trim() -ne 'must not change') {
        throw 'Tray installation or removal modified retained service data.'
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
    # This test MSI deliberately leaves media access to the administrator.
    # Include a protected child and require every media descriptor unchanged.
    $mediaChild = Join-Path $library 'Series'
    $mediaFile = Join-Path $mediaChild 'episode.mkv'
    New-Item -ItemType Directory -Path $downloads, $library, $mediaChild -Force | Out-Null
    Set-Content -LiteralPath $mediaFile -Value 'existing media must survive'
    $protectedMediaAcl = Get-Acl -LiteralPath $mediaChild
    $protectedMediaAcl.SetAccessRuleProtection($true, $true)
    Set-Acl -LiteralPath $mediaChild -AclObject $protectedMediaAcl
    $mediaBefore = @{}
    foreach ($path in @($downloads, $library, $mediaChild, $mediaFile)) {
        $mediaBefore[$path] = (Get-Acl -LiteralPath $path).Sddl
    }
    $mediaHash = (Get-FileHash -LiteralPath $mediaFile).Hash
    Invoke-Msi @('/i', "`"$first`"", '/qn', '/norestart')
    Wait-Ready
    Assert-InstalledService $Amd64Binary $products[0]
    Invoke-Msi @('/i', "`"$duplicate`"", '/qn', '/norestart') $false
    $service = Get-CimInstance Win32_Service -Filter "Name='Loom'"
    if ($service.StartName -ne 'NT SERVICE\Loom' -or $service.PathName -notmatch '" service --config "') {
        throw 'Unexpected service identity or executable command.'
    }
    $virtualSID = (New-Object System.Security.Principal.NTAccount('NT SERVICE\Loom')).Translate([System.Security.Principal.SecurityIdentifier]).Value
    foreach ($path in @($install, $base, $downloads, $library, $mediaChild, $mediaFile, (Join-Path $base 'config'), (Join-Path $base 'data'), (Join-Path $base 'logs'))) {
        $acl = Get-Acl -LiteralPath $path
        if ($mediaBefore.ContainsKey($path)) {
            if ($mediaBefore[$path] -cne $acl.Sddl) { throw 'Installer changed a media descriptor.' }
            continue
        }
        if (-not $acl.AreAccessRulesProtected) { throw "Unprotected ACL: $path" }
        $expectedSID = if ($path -eq $install) { 'S-1-5-11' } else { $virtualSID }
        $ls = $acl.Access | Where-Object { $_.IdentityReference.Translate([System.Security.Principal.SecurityIdentifier]).Value -eq $expectedSID }
        if (-not $ls) { throw "Selected identity ACE missing: $path" }
        if ($path -eq $install -and ($ls.FileSystemRights -band [System.Security.AccessControl.FileSystemRights]::WriteData)) {
            throw 'Ordinary users can write the executable directory.'
        }
    }
    if ((Get-FileHash -LiteralPath $mediaFile).Hash -ne $mediaHash) { throw 'Installer changed existing media content.' }
    # Maintenance must also leave media and outside link targets untouched.
    $outsideMedia = Join-Path ([IO.Path]::GetPathRoot($library)) ("LoomMsiOutside-$testSuffix")
    New-Item -ItemType Directory -Path $outsideMedia | Out-Null
    $outsideFile = Join-Path $outsideMedia 'outside.txt'
    Set-Content -LiteralPath $outsideFile -Value 'unapproved media sentinel'
    $outsideFolderSD = (Get-Acl -LiteralPath $outsideMedia).Sddl
    $outsideFileSD = (Get-Acl -LiteralPath $outsideFile).Sddl
    $escape = Join-Path $downloads 'escape'
    $hardlink = Join-Path $library 'outside-hardlink.txt'
    try {
        New-Item -ItemType Junction -Path $escape -Target $outsideMedia | Out-Null
        Invoke-Msi @('/fa', "`"$first`"", '/qn', '/norestart')
        [IO.Directory]::Delete($escape)
        New-Item -ItemType HardLink -Path $hardlink -Target $outsideFile | Out-Null
        Invoke-Msi @('/fa', "`"$first`"", '/qn', '/norestart')
        Remove-Item -LiteralPath $hardlink
        if ((Get-Acl -LiteralPath $outsideMedia).Sddl -cne $outsideFolderSD -or
            (Get-Acl -LiteralPath $outsideFile).Sddl -cne $outsideFileSD) {
            throw 'Maintenance changed permissions on a media link target.'
        }
    } finally {
        if (Test-Path -LiteralPath $escape) { [IO.Directory]::Delete($escape) }
        Remove-Item -LiteralPath $hardlink -Force -ErrorAction SilentlyContinue
        Remove-Item -LiteralPath $outsideMedia -Recurse -Force
    }
    # Refuse mode changes instead of silently adopting them.
    # /f ignores command-line properties; /i applies the attempted mode change.
    Invoke-Msi @('/i', "`"$first`"", '/qn', '/norestart', 'REINSTALL=ALL', 'REINSTALLMODE=amus', 'LOOM_MODE=localservice') $false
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
    Remove-Item -LiteralPath $base -Recurse -Force
    Write-Host 'PASS: downloaded candidate default lifecycle, upgrade, hostile paths and retained data.'
  }
  if ($Suite -eq 'accounts') {
    # Explicit advanced built-ins must survive maintenance without switching to
    # the default virtual account. These are isolated fresh installs.
    foreach ($choice in @(
        @{ Mode = 'localservice'; Account = 'NT AUTHORITY\LocalService' },
        @{ Mode = 'localsystem'; Account = 'LocalSystem' }
    )) {
        $arguments = @('/i', "`"$first`"", '/qn', '/norestart', "LOOM_MODE=$($choice.Mode)")
        if ($choice.Mode -eq 'localsystem') {
            Invoke-Msi $arguments $false # Warning cannot be silently skipped.
            $arguments += 'LOOM_SYSTEM_APPROVAL=1'
        }
        Invoke-Msi $arguments
        Wait-Ready
        Assert-InstalledService $Amd64Binary $products[0] '' $choice.Account
        Invoke-Msi @('/fa', "`"$first`"", '/qn', '/norestart')
        Wait-Ready
        Assert-InstalledService $Amd64Binary $products[0] '' $choice.Account
        Invoke-Msi @('/x', $products[0], '/qn', '/norestart')
        Remove-Item -LiteralPath $base -Recurse -Force
    }
    # Credentials travel through a private stdin pipe to a bounded child using
    # the MSI API, never a command line, file, or diagnostic message.
    foreach ($mode in @('newuser', 'existinguser')) {
        $user = 'LoomMsi' + [Guid]::NewGuid().ToString('N').Substring(0, 10)
        if (Get-LocalUser -Name $user -ErrorAction SilentlyContinue) { throw 'Test account collision.' }
        $testUsers += $user
        $random = New-Object byte[] 32
        $rng = [Security.Cryptography.RandomNumberGenerator]::Create()
        try { $rng.GetBytes($random) } finally { $rng.Dispose() }
        $password = 'Aa1!' + [Convert]::ToBase64String($random)
        $before = $null
        if ($mode -eq 'existinguser') {
            $secure = ConvertTo-SecureString $password -AsPlainText -Force
            $null = New-LocalUser -Name $user -Password $secure -Description 'MSI ephemeral existing-account sentinel'
            $before = Get-LocalUser -Name $user
        }
        # Account creation must not grant access to existing media.
        New-Item -ItemType Directory -Path $downloads, $library | Out-Null
        $existingUserMedia = Join-Path $library 'existing.mkv'
        Set-Content -LiteralPath $existingUserMedia -Value 'existing user media sentinel'
        $existingUserMediaSD = (Get-Acl -LiteralPath $existingUserMedia).Sddl
        $process = $null
        $credentialLog = Join-Path ([IO.Path]::GetTempPath()) ("loom-msi-" + [Guid]::NewGuid().ToString('N') + '.log')
        try {
            $start = New-Object System.Diagnostics.ProcessStartInfo
            $start.FileName = (Get-Process -Id $PID).Path
            $child = Join-Path $PSScriptRoot 'msi-credential-install.ps1'
            $start.Arguments = "-NoProfile -NonInteractive -File `"$child`""
            $start.UseShellExecute = $false
            $start.RedirectStandardInput = $true
            $start.CreateNoWindow = $true
            $process = [Diagnostics.Process]::Start($start)
            $inputData = @{ path = (Resolve-Path -LiteralPath $first).ProviderPath; mode = $mode; user = $user; password = $password; log = $credentialLog } | ConvertTo-Json -Compress
            $process.StandardInput.WriteLine($inputData)
            $process.StandardInput.Close()
            if (-not $process.WaitForExit(180000)) {
                $script:MsiTimedOut = $true
                throw 'Real-user MSI exceeded three minutes; disposable runner teardown owns the transaction.'
            }
            if ($process.ExitCode -ne 0) {
                Show-CredentialLogErrors $credentialLog $password
                Show-HelperRefusal $credentialLog
                throw 'Real-user MSI installation failed. Credentials omitted from diagnostics.'
            }
        } finally {
            Remove-Item -LiteralPath $credentialLog -Force -ErrorAction SilentlyContinue
            if ($null -ne $process) { $process.Dispose() }
            $inputData = $null; $password = $null; $secure = $null
            [Array]::Clear($random, 0, $random.Length)
        }
        Wait-Ready
        Assert-InstalledService $Amd64Binary $products[0] '' ".\$user"
        $after = Get-LocalUser -Name $user
        if ((Get-Acl -LiteralPath $existingUserMedia).Sddl -cne $existingUserMediaSD) {
            throw 'Real-user service installation changed media permissions.'
        }
        $admins = Get-LocalGroupMember -SID 'S-1-5-32-544'
        if ($admins | Where-Object { $_.SID -eq $after.SID }) { throw 'Service test user is an administrator.' }
        if ($before -and ($before.SID -ne $after.SID -or
            $before.PasswordLastSet -ne $after.PasswordLastSet -or $before.Description -ne $after.Description)) {
            throw 'Existing account identity, password or description was changed.'
        }
        Invoke-Msi @('/fa', "`"$first`"", '/qn', '/norestart')
        Wait-Ready
        Assert-InstalledService $Amd64Binary $products[0] '' ".\$user"
        Invoke-Msi @('/x', $products[0], '/qn', '/norestart')
        if (-not (Get-LocalUser -Name $user -ErrorAction SilentlyContinue)) {
            throw 'Uninstall deleted the retained service account.'
        }
        Remove-LocalUser -Name $user
        Remove-Item -LiteralPath $base, $downloads, $library -Recurse -Force
    }
    # Tray MSI must not start the app as administrator or provision machine
    # data. First launch / LocalAppData is an ordinary-user GUI acceptance test.
    $localData = Join-Path ([Environment]::GetFolderPath('LocalApplicationData')) 'Loom'
    $hadLocalData = Test-Path -LiteralPath $localData
    Invoke-Msi @('/i', "`"$first`"", '/qn', '/norestart', 'LOOM_MODE=tray')
    if ((Get-Service Loom -ErrorAction SilentlyContinue) -or (Test-Path -LiteralPath $base)) {
        throw 'Tray MSI provisioned a service or ProgramData.'
    }
    if (-not $hadLocalData -and (Test-Path -LiteralPath $localData)) {
        throw 'Tray MSI launched the app or created elevated per-user data.'
    }
    $shortcut = Join-Path ([Environment]::GetFolderPath('CommonPrograms')) 'Loom.lnk'
    $shell = New-Object -ComObject WScript.Shell
    $link = $shell.CreateShortcut($shortcut)
    if ($link.TargetPath -ne (Join-Path $install 'loom.exe') -or $link.Arguments -cne 'tray') {
        throw 'Tray Start Menu shortcut does not target loom.exe tray.'
    }
    Invoke-Msi @('/i', "`"$first`"", '/qn', '/norestart', 'REINSTALL=ALL', 'REINSTALLMODE=amus', 'LOOM_MODE=virtual') $false
    Invoke-Msi @('/fa', "`"$first`"", '/qn', '/norestart')
    Invoke-Msi @('/x', $products[0], '/qn', '/norestart')
    if ((Test-Path -LiteralPath $base) -or (Test-Path -LiteralPath $shortcut)) {
        throw 'Tray removal left machine data or a shortcut.'
    }
    Write-Host 'PASS: downloaded candidate account and tray boundaries. Domain policy and ordinary-user tray GUI require separate native acceptance.'
  }
} finally {
    if ($script:MsiTimedOut) {
        Write-Warning 'Skipping cleanup of an active installer transaction; disposable runner teardown owns it.'
    } else {
        foreach ($product in $products) {
            $process = Start-Process -FilePath "$env:SystemRoot\System32\msiexec.exe" -ArgumentList @('/x', $product, '/qn', '/norestart') -PassThru
            if (-not $process.WaitForExit(60000)) {
                $script:MsiTimedOut = $true
                Write-Warning 'Cleanup exceeded one minute; retaining disposable runner state for diagnostics.'
                break
            }
            if ($process.ExitCode -notin @(0, 1605)) { Write-Warning "MSI cleanup returned $($process.ExitCode)." }
        }
        if ($script:MsiTimedOut -or (Get-Service Loom -ErrorAction SilentlyContinue)) {
            Write-Warning 'Installer or Loom service still active; retaining test directories.'
        } else {
            Remove-Item -LiteralPath $base, $install, $downloads, $library -Recurse -Force -ErrorAction SilentlyContinue
            foreach ($user in $testUsers) {
                if (Get-LocalUser -Name $user -ErrorAction SilentlyContinue) { Remove-LocalUser -Name $user }
            }
        }
    }
}
