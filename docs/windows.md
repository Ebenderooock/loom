# Windows: native service installation

Loom runs as a native Windows service without a third-party wrapper. Source
contains WiX MSI packaging for x64 and ARM64, alongside the existing ZIP
script installer. These instructions do not imply that an MSI or ZIP has been
published or signed; use assets actually listed by the release and verify
their authenticity independently. An older binary without the `service`
command cannot run as a service.

## MSI installation

For an experimental download before release publication, open the repository's
**Actions → Windows MSI test download** workflow and download a run's
`windows-msi-UNSIGNED-TEST-…` artifact once its **Build unsigned test installers**
job succeeds. Acceptance jobs are separate and may still be running or failing;
their status does not prevent an experimental download. The artifact contains x64 and
ARM64 MSIs with the embedded web interface, source/build identity and SHA-256
checksums. Artifacts expire after 14 days and require GitHub sign-in. These
unsigned packages are for disposable test machines only, not production
upgrades. All test downloads intentionally use MSI version `0.0.1`; uninstall
the previous test build and safely set aside its retained test data before
installing another. They do not enable release publication or automatic updates.

**Do not publish this MSI until native Windows acceptance is complete.** On a
supported x64 or ARM64 Windows machine, select the matching MSI, authenticate
the release asset, and install it as an administrator. Windows Installer
provides Install, Repair and Uninstall. Choose a service identity or tray mode
in the native setup dialogs. Services start automatically; MSI uses ordinary automatic startup, not the ZIP
installer's delayed startup and configured recovery actions. SCM Running is
not readiness: retry `& "$env:ProgramFiles\Loom\loom.exe" healthcheck` and inspect
the log. No firewall rule or automatic updater is installed.

Back up the stopped config and database before upgrading. MSI upgrades preserve
the YAML, application settings, SQLite database and logs; uninstall retains
all of `%ProgramData%\Loom`. Initial installation **refuses any existing
`%ProgramData%\Loom`**, including data preserved by an earlier uninstall. It
does not replace or migrate existing YAML. The initial YAML uses paths relative
to its config-directory working directory and listens on loopback. MSI
installation ACLs protect the binary directory and grant only the selected
service identity (plus SYSTEM and administrators) access to ProgramData.
Tray mode does not create ProgramData or a service.

If setup reports **Existing Loom data found**, preserve that folder. Stop any
existing Loom service and use its original uninstaller first, then back up and
set aside `%ProgramData%\Loom` before retrying a fresh test installation. The
new service starts with fresh settings; the backup is not automatically imported.
Use Repair or an upgrade of the original MSI when retaining its settings in place.
Setup checks for retained data after account selection, before registering a
service or copying binaries. This restriction does not block tray installation.

When restoring a matching stopped-service backup, keep the original backup
untouched, stop Loom, and restore the config and database into the installed
layout before starting the service again. Retain any externally configured
encryption keys separately. Do not copy a live SQLite database without its
matching journal state or delete tables to work around migration errors.
Older prerelease backups that recorded playlist credentials as migration 109
are recovered automatically; credentials are preserved and missing indexer
statistics tables are created. Startup errors are appended to the configured
service log. If that log cannot be opened, run `loom serve --config` from the
config directory in a console with the service stopped to see the error.

### MSI account choices

| Choice | Identity and trade-off |
|---|---|
| Dedicated virtual service account (default) | `NT SERVICE\Loom`; passwordless, isolated from other LocalService services |
| LocalService | `NT AUTHORITY\LocalService`; low privilege but shared with other services |
| LocalSystem (advanced) | Full machine privileges; requires explicitly accepting the excessive-privilege warning |
| New local user (advanced) | Non-admin local user; service logon granted, local and remote interactive logon denied |
| Existing user (advanced) | Qualified local/domain user; only service logon is granted; password, membership and interactive rights are not changed |
| System tray | Signed-in user's access; no service or machine application data; see below |

For real users, enter domain (`.` for local), username and a masked password in
setup. Passwords are secure/hidden MSI properties consumed by native
`ServiceInstall` and WiX `util.User` actions, not helper arguments or setup files.
Do **not** put a password on an `msiexec` command line, in a transform, log,
answer file or script. Unsupported/invalid credentials fail; there is no
fallback to another identity. Domain and credential-policy behavior still
requires native acceptance. New local users remain after uninstall so retained
data keeps its identity; administrators must explicitly retire unused accounts.
Account rotation after installation is an explicit administrative operation,
not an automatic updater feature.

**Media folders are not required during installation.** Configure downloads and
libraries later in Loom's web interface and your download client, once you know
their locations. The MSI does not record these paths, create media folders,
inspect their contents, or change their permissions during install or maintenance.

An administrator must create the folders if necessary and grant the chosen
service identity **Modify** on the downloads/library folders and managed files.
For the default virtual account, choose `NT SERVICE\Loom` in the folder's
Security settings after installation. For LocalService choose
`NT AUTHORITY\LocalService`; for real users choose the configured account.
LocalService is shared, so grant only the dedicated folders Loom should manage.
LocalSystem is excessively privileged and does not bypass every deny,
encryption or network-share restriction.

Tray mode uses the signed-in user's existing permissions and does not require
service-account grants.

For noninteractive tests with passwordless service identities, pass
`LOOM_MODE=virtual|localservice|localsystem`; LocalSystem additionally requires
`LOOM_SYSTEM_APPROVAL=1`. For tray use only `LOOM_MODE=tray`.
For advanced real-user installations, use the interactive credential dialog
(or a trusted in-memory MSI API caller), never command-line credentials.
No install-mode parameters were added to `build-msi.ps1`.

The embedded native setup helper creates a new ProgramData root and initial
configuration exclusively with handle-relative, no-reparse operations and
protected ACLs. It rejects pre-existing roots instead of adopting them. Repair
and upgrade perform read-only checks of the root, config/data/log directories,
and YAML file: reparse points, unexpected owners/ACLs, and hardlinked YAML
are refused. After verification, MSI does not write or change ACLs inside
ProgramData; the running service accesses its own data as its selected identity.
Before modifying binaries, the helper also rejects unsafe Program Files
ancestors and verifies the managed binary directory and executable on repair
and upgrade.
Custom data paths and the contents of the data directory are not recursively
validated. Only local NTFS paths without reparse-point ancestors or unsupported
offline, encrypted, compressed or sparse attributes are supported. A failed
initialization may leave its new directory behind;
inspect and back it up before an administrator removes it to retry.

An existing ZIP-script service or updater candidate is **not** migrated in
place. Stop and back up the service, use its original uninstall procedure,
and retain its ProgramData separately. This installer cannot automatically
adopt or restore that data; migration requires a separately reviewed
administrative procedure. Candidate recovery must finish before its removal;
follow the candidate recovery instructions below. The selected nonsecret mode and identity are saved in
HKLM for repair/upgrades. The native helper checks these against the live SCM
service account and exact command before maintenance; it does not force the
account back to LocalService. In-place account/mode changes and external
command changes are refused. To change choices, uninstall first, back up and
set aside retained data, then reinstall explicitly; no automatic migration or
data adoption is performed. Earlier LocalService-only MSIs without this
versioned state must use their original uninstaller before a fresh install.
MSI and ZIP script installers must not
manage the same installation. Changing MSI architecture requires uninstalling
the old MSI and separately preserving its data; a fresh installation refuses
the retained root. Downgrades and installing a
different package with the same numeric MSI version are refused. Rollback
after a database migration may require restoring the matching backup.

### Building an MSI for a publisher

On Windows, install Go 1.26.11 and the pinned WiX tool, then supply a separately
built, matching release `loom.exe` (normally extracted from the corresponding
authenticated ZIP). The source checkout and its Go dependencies are needed to
build the embedded setup helper:

```powershell
dotnet tool install wix --version 5.0.2 --tool-path "$PWD\.wix-tools"
$env:PATH = "$PWD\.wix-tools;$env:PATH"
wix extension add -g WixToolset.UI.wixext/5.0.2
wix extension add -g WixToolset.Util.wixext/5.0.2
& .\packaging\windows\build-msi.ps1 `
  -BinaryPath C:\staging\loom.exe -Architecture amd64 `
  -ReleaseTag v1.2.3-pre.4 -MsiVersion 1.2.304 `
  -OutputDirectory C:\staging\msi
```

Use `arm64` for the ARM64 executable. The unsigned output is
`loom_1.2.3-pre.4_windows_amd64.msi` (or `_arm64.msi`). The builder checks
the PE architecture and refuses an existing output. The release tag is the
publisher's canonical release identity, which can differ from the version
embedded in the prebuilt binary. Its MSI ProductVersion is explicitly passed:
`vX.Y.Z-pre.N` maps to `X.Y.(Z*100+N)` for N=1..98 and `vX.Y.Z` maps to
`X.Y.(Z*100+99)`. Major/minor must be at most 255 and the third field at most
65535; unsupported tags and values fail rather than wrap. Never reuse a
canonical version for a different payload. Publisher validation, signing and
release publication are independent of this unsigned source build.

### Installer CI and acceptance

Source CI runs change-scoped helper, version and WiX authoring checks, not the
full MSI lifecycle. The test-download workflow builds the embedded app and both
MSIs once, uploads the experimental downloads, and prepares upgrade fixtures.
Independent Windows acceptance jobs consume those exact artifacts and check
their source identity and SHA-256 hashes before installation. Rerun failed
acceptance jobs to reuse their original build artifacts; rerunning the build
creates a new, separately identified candidate.

Virtual-account, LocalService and tray installs run independently so one mode
cannot hide another's result. Installer-affecting changes and manual runs also
exercise the extended default lifecycle/security and advanced-account suites.
These artifacts are not release assets and do not enable protected publication.
ARM64 runtime, reboot behavior, localized systems, real release
signatures, real-user credential and domain policy, dialog accessibility,
malicious-path races and recovery from interrupted initialization
require separate native acceptance.

## System tray mode

Select system tray mode during MSI installation, then launch **Loom** from the
Start menu as your normal Windows user. Do not select **Run as administrator**.
Tray mode does not install a service or create a machine-wide account, and
refuses to start alongside an installed Loom service. It inherits your user's
file and network-share access, rather than granting a service identity access to
your personal folders.

The app creates its own configuration and database under
`%LOCALAPPDATA%\Loom\config` and `%LOCALAPPDATA%\Loom\data`; logs are under
`%LOCALAPPDATA%\Loom\logs`. It never adopts the service's ProgramData database
automatically. Launching the app opens its browser interface after readiness.
The notification icon uses the Loom logo, embedded in the executable rather
than a generic Windows application icon. Its transparent PNG is generated from
`web/public/loom-logo.png` at 64x64 and rendered by Windows at notification size.
The tray menu provides **Open Loom**, **Open logs folder**, **Start with
Windows**, and **Quit Loom**. Starting with Windows is an explicit per-user
opt-in; it does not install a privileged task or store a password. Quit stops
the server with the same graceful shutdown as console mode. The app runs only
while that user remains signed in; logoff and shutdown can impose a shorter
cleanup timeout.

Equivalent commands are:

```powershell
& "$env:ProgramFiles\Loom\loom.exe" tray
& "$env:ProgramFiles\Loom\loom.exe" tray --enable-startup
& "$env:ProgramFiles\Loom\loom.exe" tray --disable-startup
& "$env:ProgramFiles\Loom\loom.exe" tray --quit
```

`--enable-startup` and `--disable-startup` change only the current user's
startup setting and then exit. A second ordinary launch opens the existing
instance instead of starting another server. Uninstalling the machine-wide
MSI does not remove another user's private data or startup preferences; turn
off **Start with Windows** in each user's tray menu before uninstalling.
Native desktop interaction, Explorer restart, sign-in/sign-out and ARM64
execution require Windows acceptance in addition to compilation.

## ZIP download and install

1. Visit [Loom releases](https://github.com/Ebenderooock/loom/releases).
   Select a Windows `amd64` ZIP for x64 Windows, or `arm64` for Windows on ARM.
   Windows ARMv7 is not supported. Use a currently supported Windows version.
2. Download the ZIP and the release's `checksums.txt`. Compare
   `(Get-FileHash .\YOUR_ARCHIVE.zip -Algorithm SHA256).Hash` with the line
   for that **exact** archive in `checksums.txt`. A checksum is an integrity
   check, not a publisher signature.
3. Extract to a staging directory, **not** to Program Files or ProgramData.
   Review the scripts before running them. Open **PowerShell as Administrator**,
   change into the extracted archive root, then run:

```powershell
# If downloaded files are blocked, unblock only the scripts you have reviewed.
Unblock-File .\packaging\windows\install.ps1
Unblock-File .\packaging\windows\uninstall.ps1
& .\packaging\windows\install.ps1
# An explicit source is also supported:
# & .\packaging\windows\install.ps1 -BinaryPath .\loom.exe
Get-Service Loom
& "$env:ProgramFiles\Loom\loom.exe" healthcheck
```

Windows PowerShell 5.1 and PowerShell 7 are supported. If your execution policy
prevents running a reviewed unsigned script, use a process-scoped policy in
that elevated shell, subject to your organization's policy:
`Set-ExecutionPolicy -Scope Process -ExecutionPolicy RemoteSigned`.
Do not disable machine-wide execution policy or bypass organizational controls.

Open **http://127.0.0.1:1925** and complete first-run setup. No firewall rule
is created. ZIP startup is automatic (delayed) after reboot. The ZIP installer runs
`version` to check loader/architecture compatibility before stopping an old
service. It does not authenticate arbitrary input binaries: verify downloads.

## Identity, storage and access (ZIP installer)

| Item | Installed location |
|---|---|
| Executable | `%ProgramFiles%\Loom\loom.exe` |
| Config | `%ProgramData%\Loom\config\loom.yaml` |
| Application settings/secrets | `%ProgramData%\Loom\config\loom.json` |
| Data/definitions | `%ProgramData%\Loom\data` |
| SQLite | `%ProgramData%\Loom\data\loom.db` |
| Combined stdout/stderr logs | `%ProgramData%\Loom\logs\loom.log` |

The service is named **Loom** and runs as **NT AUTHORITY\LocalService**, not
LocalSystem. Administrators and SYSTEM have full directory access; LocalService
has read/execute on the binary directory and modify on config/data/logs.
Other built-in LocalService processes share this identity; this is not
per-service isolation. The executable directory is not writable by the service.
Do not store your media in Program Files.

Grant LocalService read/write permissions only on the download and library
directories Loom must manage. Mapped drive letters in your login session are
not visible to services. LocalService does not supply your credentials to NAS
shares; use local storage, or arrange a dedicated service account with suitable
share/NTFS permissions. Re-running this installer resets the account to
LocalService; custom-account deployments need manual service management.
Remote mounts must be available before import tasks run.

### Access denied when importing downloads

The Windows service runs as **LocalService**, not your signed-in user. Being
able to move a file in Explorer does not prove that Loom can do so. The service
needs read access to downloads, create/write access to the destination, and
delete access to the source for a move. Prefer dedicated media directories
over your personal Downloads folder. Merely moving downloads to `C:\Media`
does not grant the service access.

First confirm the installed account in PowerShell:

```powershell
Get-CimInstance Win32_Service -Filter "Name='Loom'" |
    Select-Object Name, StartName, State, PathName
```

For a normal **LocalService** installation, run the following in **PowerShell
as Administrator**, using the actual download and library folders configured
in Loom. Grant access only to folders Loom is allowed to manage, never the
entire drive or user profile:

```powershell
foreach ($path in @('C:\Media\Downloads', 'C:\Media\Movies')) {
    if (-not (Test-Path -LiteralPath $path -PathType Container)) {
        throw "Create and verify the configured media directory first: $path"
    }
    & "$env:SystemRoot\System32\icacls.exe" $path /grant '*S-1-5-19:(OI)(CI)M' /T /L
    if ($LASTEXITCODE -ne 0) { throw "Permission grant failed: $path" }
}
```

This adds inheritable **Modify** access (including deletion) for LocalService
to the chosen folders and their existing contents; it does not replace their
other permissions. LocalService is shared by other services, so do not grant it
access to unrelated private files. Do not apply this to Loom's Program Files
or ProgramData directories, or to an updater-candidate/custom-account install.
Retry the import after the grant. If it still fails, inspect the exact log
error and both paths: explicit Deny entries, files open in another application,
read-only files, Controlled Folder Access, or share permissions may need
separate attention. Do not disable antivirus or run Loom as LocalSystem to
work around an unexplained denial.

The ZIP installer sets all directories and the SQLite path explicitly in YAML.
The MSI default instead uses paths relative to its config directory.
`--config` selects the file; it does not itself set `config_dir` or `data_dir`.
Loom's ordinary defaults are `./config` for both directories, SQLite at
`<config_dir>/data/loom.db`, and HTTP `:1925` (all interfaces). The installer
intentionally overrides those defaults with absolute paths and loopback HTTP.
Machine/service `LOOM_*` environment settings can override YAML; check them
when troubleshooting unexpected storage or listen addresses.

For LAN use, complete setup first, stop the service, change `http.addr` in
`loom.yaml` to a specific LAN address or `:1925`, restart, and restrict inbound
TCP 1925 to trusted networks in Windows Firewall. For internet access, use a
TLS reverse proxy and appropriate authentication; do not directly expose 1925.

## Lifecycle, upgrades and removal

```powershell
Stop-Service Loom
Start-Service Loom
Get-Content "$env:ProgramData\Loom\logs\loom.log" -Tail 100 -Wait
```

SCM invokes `loom.exe service --config ... --log-file ...`, **not console
`serve` via `sc.exe`**. Stop/Shutdown cancels the same server context as console
SIGTERM; HTTP has a 30-second shutdown budget and other components also perform
cleanup. SCM receives StopPending checkpoints until cleanup returns. Windows
may impose a shorter budget during OS shutdown; explicitly stop the service
before maintenance/reboots involving storage.

SCM **Running is not HTTP readiness**: initialization/migrations can still be
in progress. Retry `healthcheck` and inspect logs. Worker failures report
service-specific exit code 1; the ZIP installer configures recovery restarts
after 10/30/60 seconds.
Config/log-open failures before the dispatcher also fail startup; consult
Event Viewer → Windows Logs → System (Service Control Manager) for those.

For the ZIP script installation, before upgrading, stop Loom and back up the
entire config/data directories (including SQLite sidecars if present). Do not copy a live SQLite file in
isolation. Download/verify/extract the new release, then re-run its installer;
it stops the old service, keeps `loom.previous.exe`, preserves YAML/JSON/data,
and starts the new binary. Check health/logs before deleting the staging files.
If migrations have run, an old binary may not understand the new database:
rollback may require restoring the **matching stopped config/data backup**,
not just replacing the executable.

Logs append across restarts with no automatic file rotation. Stop Loom before
archiving/rotating `loom.log`, then start it again; monitor disk usage.

To uninstall a ZIP script installation, run the extracted
`packaging/windows/uninstall.ps1` as Administrator. It stops/deletes the
managed service and installed executables,
but **preserves ProgramData, logs and media**. Close Services/Event Viewer if
Windows marks deletion pending; reboot before reinstalling if necessary.
Inspect and back up preserved paths before manually removing them.

## Updates: manual installation only

Windows does **not** ship a privileged auto-update helper. Signed Stable/Prelease
notices can be shown when matching signed manifests are published, but selecting a
channel does not enable installation. Use a matching MSI or a freshly extracted
ZIP and its installer for manual upgrades; retain a stopped config/database backup
when migrations may run.

The isolated implementation candidate below is not production-enabled.
Cross-compilation alone does not establish its guarantees.
LocalService remains read/execute-only on
the installation directory; do not grant it Modify access, run Loom as
LocalSystem, or substitute a generic privileged scheduled task.

## Windows updater candidate (not production-enabled)

Source now contains a Windows-specific transaction pipeline; it is **not a
supported auto-update release**. Standard Windows binaries fail closed and
ordinary release/Prelease ZIPs still omit the helper. The separate
`.goreleaser.windows-updater-candidate.yaml` builds matching amd64/arm64 pairs
with `loom_updater_windows_candidate`, names archives `UNVALIDATED`, and disables
release publication. Supply `CANDIDATE_VERSION` and `CANDIDATE_REF` matching a
real release/Prelease source identity; never send these archives to the
publisher. Do not remove the production activation barrier on cross-build or
unit-test evidence alone.

Candidate enrollment is explicit, elevated, and **disposable VM only**:

```powershell
& .\packaging\windows\install.ps1 -BinaryPath .\loom.exe -UpdaterPath .\loom-updater.exe
```

Only a fresh fixed-layout installation or an already matching virtual-account
installation is accepted. Existing LocalService/custom services are refused,
not silently converted: a shared SID cannot safely attribute escaped writers.
Keep existing installations manual-only. The main account is `NT SERVICE\Loom`,
with only traverse privilege requested from SCM; `LoomUpdater` is LocalSystem.
Both executables and their parent are SYSTEM/Administrators-owned and
read/execute-only for Loom. The ProgramData base is also read-only to Loom;
only config/data/log subdirectories grant it Modify. Private updater state has
no service ACE. Paths come from OS known-folder APIs, not environment overrides.

The service wrapper waits before config/log/database access. Its fixed global
event and no-breakaway job are authenticated by protected descriptors plus the
live SCM helper's image/account. There is no caller-command/path/URL API.
Maintenance uses one fixed SCM control requiring an administrator-only right.
The helper independently verifies the same signed release manifest as Unix,
disables SCM restarts during stop, requires an empty job and no remaining
dedicated-account processes, and snapshots SQLite through a privilege-stripped
captured service token. The snapshot process starts suspended and is contained
before resumption. Root/SYSTEM never opens the service-controlled source DB
through SQLite.

The separate NTFS pipeline captures owner/group/DACL/SACL, refuses hardlinks,
reparse points, alternate streams, EAs and unsupported attributes, preserves the
descriptor on replacement, and uses write-through same-volume replacement plus
volume flushes rather than Unix directory-fsync assumptions. A private durable
journal gates replacement; restoration includes full config, SQLite, sidecar
removal, the old executable and failed-build blocking. Startup recovery precedes
database authorization. Unsupported ACLs/filesystems/configurations fail closed.
Transaction staging and configuration-backup directories are created with an
explicit SYSTEM owner and protected private DACL, independent of the creating
token's default owner.

**Exact activation blockers:** there is no Windows execution host available in
this development environment. Native acceptance must prove SCM dependency,
crash/reboot and queued-restart ordering; virtual-account token creation and
restricted WAL snapshots; NTFS SACL/stream/EA handling and volume-flush durability;
successful upgrade, migration/health rollback and interrupted recovery. In
addition, quiescence currently refuses every unreadable process token, including
protected Windows processes: establish whether this is satisfiable on supported
Windows versions, or design a sound alternative before activation. Do not
silently ignore access-denied processes. Added Windows CI tests cover pure/native API boundaries
and isolated elevated NTFS success, migration/health rollback and interrupted
recovery with a fake service controller. They are cross-compiled, **not executed
here**, and do not test real SCM enrollment, restricted-token creation, container
exclusion or reboot/power-loss acceptance.

After those blockers are resolved, validate on disposable supported Windows
hosts for both architectures using matching signed release archives: enroll the
candidate, opt in as an administrator, upgrade a database with committed WAL
data, and verify the installed version and health. Force a migration or health
failure and verify restoration of the previous executable, configuration and
database, including removal of candidate sidecars. Interrupt each journal phase
and reboot; verify recovery finishes before the service opens the database.
Verify that post-rollback writes survive a later recovery attempt and that a
committed candidate is not reverted after interruption. Writes made by a
candidate before its durable commit can still be lost on rollback; solve or
explicitly accept that limitation before activation.
Exercise SCM crash/restart ordering, access-denied process handling, protected
ACLs, unsupported filesystems and container exclusion. Record the Windows
versions, architecture and results; retain independent backups.

Only after that evidence is reviewed should a separate production change remove
the `supportedNative = windowsCandidate` barrier in
`internal/updater/paths_windows.go`, include matching helpers and enrollment in
normal Windows release archives, and update the API and documentation to match.
The candidate build tag alone is for acceptance testing, not production
activation.

For candidate recovery, retain both matching binaries and ProgramData state.
After a crash, SCM restarts the helper, which replays a pending journal before
opening the gate. If that fails, leave Loom stopped and preserve
`ProgramData\Loom\updater` for diagnosis; never delete the journal or start a
different binary against partially restored data. Restore a matching stopped
config/database backup administratively if automated recovery cannot succeed.
Installer upgrades and uninstall refuse pending recovery; uninstall retains
config/data/private snapshots. Do not overwrite an installed helper while its
service is active.

## Native smoke test (Windows CI or a disposable VM)

Run `go test -race ./cmd/loom` on Windows to execute the SCM handler tests.
The bounded hosted-runner test is also provided (elevated PowerShell, **fresh
ephemeral runner only**):

```powershell
$env:CGO_ENABLED = '0'
go build -o .\loom-test.exe ./cmd/loom
if ($LASTEXITCODE -ne 0) { throw 'Build failed' }
& .\packaging\windows\smoke-test.ps1 -BinaryPath .\loom-test.exe
```

Give this CI job a 10-minute timeout. It chooses an isolated loopback port,
polls `/readyz` with a 90-second bound, checks LocalService/SCM command line,
stop/start, upgrade with preserved custom config/data/SQLite paths, and
data-preserving uninstall. Its `finally` attempts service deletion even on
failure and removes **only its newly created test installation** after verifying
the service is absent. It refuses pre-existing service/data/binary directories.
It does not test reboot behavior, signatures, or the embedded web UI.

For installer acceptance, use a disposable host with no pre-existing Loom:
install a verified release; inspect `sc.exe qc Loom` for LocalService and
quoted absolute paths; retry healthcheck; create first-run settings; stop/start;
reboot and check delayed startup; upgrade from a second staging directory;
verify unchanged config/data and appended logs; uninstall; verify service
absence and retained SQLite/config. Include a path containing spaces and a
non-English Windows locale. Never run service installers on a shared CI host.
