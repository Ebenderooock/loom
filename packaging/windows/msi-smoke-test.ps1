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
$testSuffix = [Guid]::NewGuid().ToString('N')
$downloads = Join-Path ([IO.Path]::GetPathRoot($install)) "LoomMsiDownloads-$testSuffix"
$library = Join-Path ([IO.Path]::GetPathRoot($install)) "LoomMsiLibrary-$testSuffix"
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
        function Get-AceFingerprints($Acl) {
            $raw = [Security.AccessControl.RawSecurityDescriptor]::new($Acl.Sddl)
            foreach ($ace in $raw.DiscretionaryAcl) {
                $bytes = New-Object byte[] $ace.BinaryLength
                $ace.GetBinaryForm($bytes, 0)
                [Convert]::ToBase64String($bytes)
            }
        }
    }
}
function Invoke-Msi([string[]]$Arguments, [bool]$ExpectSuccess = $true) {
    $log = Join-Path $OutputDirectory ("msi-" + [Guid]::NewGuid().ToString('N') + '.log')
    if ($Arguments -contains '/i' -and $Arguments -notcontains 'LOOM_MODE=tray') {
        if (-not ($Arguments | Where-Object { $_ -like 'LOOM_DOWNLOAD=*' })) {
            $Arguments += "LOOM_DOWNLOAD=`"$downloads`""
        }
        if (-not ($Arguments | Where-Object { $_ -like 'LOOM_LIBRARY=*' })) {
            $Arguments += "LOOM_LIBRARY=`"$library`""
        }
        $Arguments += 'LOOM_FOLDER_APPROVAL=1'
    }
    $Arguments += @('/L*v', "`"$log`"")
    $result = Start-Process -FilePath "$env:SystemRoot\System32\msiexec.exe" -ArgumentList $Arguments -Wait -PassThru
    if (($result.ExitCode -eq 0) -ne $ExpectSuccess) {
        if (Test-Path -LiteralPath $log) { Get-Content -LiteralPath $log -Tail 80 | Write-Host }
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
if ($observed[0].ProductVersion -cne '0.1.1' -or
    $observed[1].ProductVersion -cne '0.1.2' -or
    $observed[2].ProductVersion -cne '0.1.99' -or
    [Guid]$observed[0].UpgradeCode -ne [Guid]'d829dbd3-fb71-5284-9484-c044ee742770' -or
    [Guid]$observed[3].UpgradeCode -ne [Guid]'96fef23a-2868-51b6-b366-b083e22a00cb') {
    throw ('Unexpected MSI metadata (exact observed values above): ' + ($observed | ConvertTo-Json -Compress))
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
    # Existing real-world-shaped trees need no manual service-account grants.
    # Include a protected child to ensure it is not missed by inheritance.
    $mediaChild = Join-Path $library 'Series'
    $mediaFile = Join-Path $mediaChild 'episode.mkv'
    New-Item -ItemType Directory -Path $downloads, $library, $mediaChild -Force | Out-Null
    Set-Content -LiteralPath $mediaFile -Value 'existing media must survive'
    $protectedMediaAcl = Get-Acl -LiteralPath $mediaChild
    $protectedMediaAcl.SetAccessRuleProtection($true, $true)
    Set-Acl -LiteralPath $mediaChild -AclObject $protectedMediaAcl
    $mediaBefore = @{}
    foreach ($path in @($downloads, $library, $mediaChild, $mediaFile)) {
        $acl = Get-Acl -LiteralPath $path
        $mediaBefore[$path] = @{
            Owner = $acl.Owner; Group = $acl.Group; Protected = $acl.AreAccessRulesProtected
            Aces = @(Get-AceFingerprints $acl)
        }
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
            $before = $mediaBefore[$path]
            if ($before.Owner -ne $acl.Owner -or $before.Group -ne $acl.Group -or
                $before.Protected -ne $acl.AreAccessRulesProtected) {
                throw 'Existing media owner, group or ACL protection changed.'
            }
            $afterAces = @(Get-AceFingerprints $acl)
            foreach ($ace in $before.Aces) {
                if ($afterAces -notcontains $ace) { throw 'Existing media ACE was rewritten or removed.' }
            }
        } elseif (-not $acl.AreAccessRulesProtected) { throw "Unprotected ACL: $path" }
        $expectedSID = if ($path -eq $install) { 'S-1-5-11' } else { $virtualSID }
        $ls = $acl.Access | Where-Object { $_.IdentityReference.Translate([System.Security.Principal.SecurityIdentifier]).Value -eq $expectedSID }
        if (-not $ls) { throw "Selected identity ACE missing: $path" }
        if ($path -eq $install -and ($ls.FileSystemRights -band [System.Security.AccessControl.FileSystemRights]::WriteData)) {
            throw 'Ordinary users can write the executable directory.'
        }
    }
    if ((Get-FileHash -LiteralPath $mediaFile).Hash -ne $mediaHash) { throw 'Installer changed existing media content.' }
    # Links under an approved root must not broaden grants to their targets.
    # These probes are maintenance operations: never silently re-ACL a target.
    $outsideMedia = Join-Path $env:RUNNER_TEMP ("loom-msi-outside-$testSuffix")
    New-Item -ItemType Directory -Path $outsideMedia | Out-Null
    $outsideFile = Join-Path $outsideMedia 'outside.txt'
    Set-Content -LiteralPath $outsideFile -Value 'unapproved media sentinel'
    $outsideFolderSD = (Get-Acl -LiteralPath $outsideMedia).Sddl
    $outsideFileSD = (Get-Acl -LiteralPath $outsideFile).Sddl
    $escape = Join-Path $downloads 'escape'
    $hardlink = Join-Path $library 'outside-hardlink.txt'
    try {
        New-Item -ItemType Junction -Path $escape -Target $outsideMedia | Out-Null
        Invoke-Msi @('/fa', "`"$first`"", '/qn', '/norestart') $false
        [IO.Directory]::Delete($escape)
        New-Item -ItemType HardLink -Path $hardlink -Target $outsideFile | Out-Null
        Invoke-Msi @('/fa', "`"$first`"", '/qn', '/norestart') $false
        Remove-Item -LiteralPath $hardlink
        if ((Get-Acl -LiteralPath $outsideMedia).Sddl -cne $outsideFolderSD -or
            (Get-Acl -LiteralPath $outsideFile).Sddl -cne $outsideFileSD) {
            throw 'Refused media links changed permissions outside approved roots.'
        }
    } finally {
        if (Test-Path -LiteralPath $escape) { [IO.Directory]::Delete($escape) }
        Remove-Item -LiteralPath $hardlink -Force -ErrorAction SilentlyContinue
        Remove-Item -LiteralPath $outsideMedia -Recurse -Force
    }
    # Refuse mode and approved-folder changes instead of silently adopting them.
    Invoke-Msi @('/fa', "`"$first`"", '/qn', '/norestart', 'LOOM_MODE=localservice') $false
    Invoke-Msi @('/fa', "`"$first`"", '/qn', '/norestart', 'LOOM_DOWNLOAD=C:\') $false
    $mediaAcl = Get-Acl -LiteralPath $downloads
    try {
        $badMediaAcl = Get-Acl -LiteralPath $downloads
        $badMediaAcl.Access | Where-Object {
            $_.IdentityReference.Translate([System.Security.Principal.SecurityIdentifier]).Value -eq $virtualSID
        } | ForEach-Object { $null = $badMediaAcl.RemoveAccessRuleSpecific($_) }
        Set-Acl -LiteralPath $downloads -AclObject $badMediaAcl
        Invoke-Msi @('/fa', "`"$first`"", '/qn', '/norestart') $false
    } finally { Set-Acl -LiteralPath $downloads -AclObject $mediaAcl }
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
    Remove-Item -LiteralPath $base, $downloads, $library -Recurse -Force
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
        Remove-Item -LiteralPath $base, $downloads, $library -Recurse -Force
    }
    # Real-user credentials travel only through the in-process MSI API, never a
    # process command line, fixture, response file or diagnostic message.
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
        # Also prove new-user mode grants access to pre-existing media rather
        # than requiring the user to pre-grant a not-yet-created identity.
        New-Item -ItemType Directory -Path $downloads, $library | Out-Null
        $existingUserMedia = Join-Path $library 'existing.mkv'
        Set-Content -LiteralPath $existingUserMedia -Value 'existing user media sentinel'
        $ui = $installer.UILevel
        try {
            $installer.UILevel = 2
            $properties = "ACTION=INSTALL REBOOT=ReallySuppress LOOM_MODE=$mode LOOM_DOMAIN=. LOOM_USER=$user LOOM_PASSWORD=`"$password`" LOOM_DOWNLOAD=`"$downloads`" LOOM_LIBRARY=`"$library`" LOOM_FOLDER_APPROVAL=1"
            try { $null = $installer.InstallProduct((Resolve-Path -LiteralPath $first).ProviderPath, $properties) }
            catch { throw 'Real-user MSI installation failed. Credentials omitted from diagnostics.' }
        } finally {
            $installer.UILevel = $ui
            $properties = $null; $password = $null; $secure = $null
            [Array]::Clear($random, 0, $random.Length)
        }
        Wait-Ready
        Assert-InstalledService $Amd64Binary $products[0] '' ".\$user"
        $after = Get-LocalUser -Name $user
        $mediaRules = (Get-Acl -LiteralPath $existingUserMedia).Access | Where-Object {
            $_.IdentityReference.Translate([Security.Principal.SecurityIdentifier]).Value -eq $after.SID.Value
        }
        if (-not $mediaRules -or
            -not ($mediaRules.FileSystemRights -band [Security.AccessControl.FileSystemRights]::Modify)) {
            throw 'Real service user did not receive access to existing media.'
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
    Invoke-Msi @('/fa', "`"$first`"", '/qn', '/norestart', 'LOOM_MODE=virtual') $false
    Invoke-Msi @('/fa', "`"$first`"", '/qn', '/norestart')
    Invoke-Msi @('/x', $products[0], '/qn', '/norestart')
    if ((Test-Path -LiteralPath $base) -or (Test-Path -LiteralPath $shortcut)) {
        throw 'Tray removal left machine data or a shortcut.'
    }
    Write-Host 'PASS: selected-identity MSI lifecycle, scoped folder checks, tray MSI boundary and preserved-data uninstall. Domain policy and ordinary-user tray GUI require separate native acceptance.'
} finally {
    foreach ($product in $products) {
        $process = Start-Process -FilePath "$env:SystemRoot\System32\msiexec.exe" -ArgumentList @('/x', $product, '/qn', '/norestart') -Wait -PassThru
        if ($process.ExitCode -notin @(0, 1605)) { Write-Warning "MSI cleanup returned $($process.ExitCode)." }
    }
    if (Get-Service Loom -ErrorAction SilentlyContinue) {
        Write-Warning 'Loom service still exists; retaining test directories.'
    } else {
        Remove-Item -LiteralPath $base, $install, $downloads, $library -Recurse -Force -ErrorAction SilentlyContinue
        foreach ($user in $testUsers) {
            if (Get-LocalUser -Name $user -ErrorAction SilentlyContinue) { Remove-LocalUser -Name $user }
        }
    }
}
