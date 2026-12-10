#Requires -Version 5.1
# Invoked only by msi-smoke-test.ps1. Secrets arrive via stdin, not argv/files.
Set-StrictMode -Version Latest
$ErrorActionPreference = 'Stop'
try {
    $data = [Console]::In.ReadLine() | ConvertFrom-Json
    $installer = New-Object -ComObject WindowsInstaller.Installer
    $installer.UILevel = 2
    # The parent prints only scrubbed error excerpts and deletes this log.
    if ($data.log) { $installer.EnableLog('voicewarmupx', $data.log, 0) }
    $properties = "ACTION=INSTALL REBOOT=ReallySuppress LOOM_MODE=$($data.mode) LOOM_DOMAIN=. LOOM_USER=$($data.user) LOOM_PASSWORD=`"$($data.password)`""
    $null = $installer.InstallProduct($data.path, $properties)
    exit 0
} catch {
    # COM exceptions can include the property string: never print them.
    [Console]::Error.WriteLine('Real-user MSI installation failed; credentials omitted.')
    exit 1
} finally {
    $data = $null
    $properties = $null
}
