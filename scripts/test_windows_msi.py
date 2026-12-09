import unittest
import re
import xml.etree.ElementTree as ET
from pathlib import Path


ROOT = Path(__file__).resolve().parent.parent
NS = {
    "w": "http://wixtoolset.org/schemas/v4/wxs",
    "util": "http://wixtoolset.org/schemas/v4/wxs/util",
}


class WindowsMsiAuthoringTests(unittest.TestCase):
    def setUp(self):
        self.root = ET.parse(ROOT / "packaging/windows/loom.wxs").getroot()

    def test_every_component_belongs_to_main_feature(self):
        feature = self.root.find(".//w:Feature[@Id='Main']", NS)
        self.assertIsNotNone(feature)
        self.assertEqual(feature.attrib["Level"], "1")
        self.assertEqual(feature.attrib["AllowAdvertise"], "no")
        components = {element.attrib["Id"] for element in self.root.findall(".//w:Component", NS)}
        references = {element.attrib["Id"] for element in feature.findall(".//w:ComponentRef", NS)}
        self.assertTrue(components)
        self.assertEqual(references, components)

    def test_tray_and_service_components_are_mutually_exclusive(self):
        service_components = [
            c for c in self.root.findall(".//w:Component", NS)
            if c.find("w:ServiceInstall", NS) is not None
        ]
        self.assertTrue(service_components)
        for component in service_components:
            self.assertIn('LOOM_MODE <> "tray"', component.attrib["Condition"])
            self.assertIsNotNone(component.find("w:ServiceControl", NS))
            self.assertIsNotNone(component.find("w:File[@KeyPath='yes']", NS))
        tray = self.root.find(".//w:Component[@Id='LoomTrayExecutable']", NS)
        self.assertEqual(tray.attrib["Condition"], 'LOOM_MODE = "tray"')
        self.assertEqual(tray.findall("w:ServiceInstall", NS), [])
        self.assertEqual(tray.findall("w:ServiceControl", NS), [])
        shortcut = tray.find(".//w:Shortcut", NS)
        self.assertEqual(shortcut.attrib["Arguments"], "tray")
        # A shortcut is not an installation-time launch action.
        for action in self.root.findall(".//w:CustomAction", NS):
            self.assertNotIn("loom.exe", action.attrib.get("ExeCommand", "").lower())

    def test_late_upgrade_keeps_shared_service_component(self):
        component = self.root.find(".//w:Component[@Id='LoomExecutable']", NS)
        self.assertEqual(component.attrib["Guid"], "$(ExecutableGuid)")
        key_file = component.find("w:File[@Id='LoomExe']", NS)
        self.assertEqual(key_file.attrib["KeyPath"], "yes")
        control = component.find("w:ServiceControl", NS)
        self.assertEqual(control.attrib["Stop"], "both")
        self.assertEqual(control.attrib["Start"], "install")
        self.assertEqual(control.attrib["Remove"], "uninstall")

    def test_programdata_has_no_installer_owned_files_or_acl_changes(self):
        data = self.root.find(".//w:StandardDirectory[@Id='CommonAppDataFolder']", NS)
        self.assertIsNotNone(data)
        for element in ("Component", "File", "CreateFolder", "RemoveFolder", "PermissionEx"):
            self.assertEqual(data.findall(".//w:" + element, NS), [], element)
        self.assertEqual(self.root.findall(".//w:RemoveFolder", NS), [])

    def test_fixed_native_helper_is_deferred_and_readonly_on_maintenance(self):
        for action, command in (
            ("InitializeData", "initialize"), ("VerifyData", "verify"),
            ("PreflightNew", "preflight-new"), ("PreflightExisting", "preflight-existing"),
        ):
            element = self.root.find(f".//w:CustomAction[@Id='{action}']", NS)
            self.assertEqual(element.attrib["BinaryRef"], "SetupHelper")
            executable_args = element.attrib["ExeCommand"]
            self.assertEqual(executable_args.split()[0], command)
            properties = set(re.findall(r"\[([A-Za-z0-9_]+)\]", executable_args))
            self.assertEqual(properties, {"LOOM_MODE", "LOOM_ACCOUNT"})
            for name in properties:
                self.assertIn(f'"[{name}]"', executable_args)
                prop = self.root.find(f".//w:Property[@Id='{name}']", NS)
                self.assertEqual(prop.attrib["Secure"], "yes")
            self.assertNotIn("PASSWORD", executable_args.upper())
            self.assertEqual(element.attrib["Execute"], "deferred")
            self.assertEqual(element.attrib["Impersonate"], "no")
            self.assertEqual(element.attrib["Return"], "check")
        verify = self.root.find(".//w:InstallExecuteSequence/w:Custom[@Action='VerifyData']", NS)
        init = self.root.find(".//w:InstallExecuteSequence/w:Custom[@Action='InitializeData']", NS)
        self.assertEqual(verify.attrib["Before"], "StopServices")
        preflight_new = self.root.find(".//w:InstallExecuteSequence/w:Custom[@Action='PreflightNew']", NS)
        preflight_existing = self.root.find(".//w:InstallExecuteSequence/w:Custom[@Action='PreflightExisting']", NS)
        self.assertEqual(preflight_new.attrib["Before"], "PreflightExisting")
        self.assertEqual(preflight_existing.attrib["Before"], "VerifyData")
        self.assertIn('REMOVE ~= "ALL"', verify.attrib["Condition"])
        # Account creation precedes private ProgramData initialization.
        self.assertEqual(init.attrib["After"], "InstallServices")
        self.assertIn('LOOM_MODE <> "tray"', init.attrib["Condition"])
        self.assertIn("NOT WIX_UPGRADE_DETECTED", init.attrib["Condition"])
        self.assertEqual(self.root.find(".//w:MajorUpgrade", NS).attrib["Schedule"], "afterInstallExecute")

    def test_machine_paths_are_private_and_search_results_are_secure_public_properties(self):
        for name in ("LoomInstallDir", "LoomDataRoot", "LoomConfigDir", "LoomLogDir"):
            self.assertIsNotNone(self.root.find(f".//w:Directory[@Id='{name}']", NS))
            self.assertFalse(name.isupper())
        properties = self.root.findall(".//w:Property", NS)
        searches = [element for element in properties if len(element)]
        self.assertTrue(searches)
        search_names = {element.attrib["Id"] for element in searches}
        # Check the persistence/migration boundaries, not a fixed search count.
        self.assertTrue({
            "LOOM_SAVED_MODE", "LOOM_SAVED_ACCOUNT",
            "LOOM_SERVICE_EXISTS", "LOOM_UPDATER_EXISTS",
        }.issubset(search_names))
        for element in searches:
            self.assertTrue(element.attrib["Id"].isupper())
            self.assertEqual(element.attrib["Secure"], "yes")

    def test_credentials_stay_in_native_hidden_actions(self):
        password = self.root.find(".//w:Property[@Id='LOOM_PASSWORD']", NS)
        self.assertEqual(password.attrib.get("Secure"), "yes")
        self.assertEqual(password.attrib.get("Hidden"), "yes")
        self.assertNotIn("Value", password.attrib)
        service = self.root.find(".//w:ServiceInstall", NS)
        self.assertEqual(service.attrib["Account"], "[LOOM_ACCOUNT]")
        self.assertEqual(service.attrib["Password"], "[LOOM_PASSWORD]")
        users = self.root.findall(".//util:User", NS)
        self.assertTrue(users)
        for user in users:
            self.assertEqual(user.attrib["UpdateIfExists"], "no")
            self.assertEqual(user.attrib["RemoveOnUninstall"], "no")
        for value in self.root.findall(".//w:RegistryValue", NS):
            self.assertNotIn("PASSWORD", "".join(value.attrib.values()).upper())
        ui = ET.parse(ROOT / "packaging/windows/loom-ui.wxs")
        edit = ui.find(".//w:Control[@Property='LOOM_PASSWORD']", NS)
        self.assertEqual(edit.attrib["Password"], "yes")
        native_scheduler = self.root.find(
            ".//w:InstallExecuteSequence/w:Custom[@Action='override Wix4ConfigureUsers_$(UserActionSuffix)']", NS
        )
        self.assertIn("NOT LOOM_SAVED_MODE", native_scheduler.attrib["Condition"])

    def test_test_installer_does_not_provision_media_permissions(self):
        helper = (ROOT / "cmd/loom-msi-setup/main_windows.go").read_text()
        self.assertNotIn("prepareMedia(", helper)
        for path in ("packaging/windows/loom.wxs", "packaging/windows/loom-ui.wxs"):
            authoring = (ROOT / path).read_text()
            for property_name in ("LOOM_DOWNLOAD", "LOOM_LIBRARY", "LOOM_FOLDER_APPROVAL",
                                  "LOOM_SAVED_DOWNLOAD", "LOOM_SAVED_LIBRARY"):
                self.assertNotIn(property_name, authoring)

    def test_managed_schema_remains_compatible(self):
        managed = self.root.find(".//w:RegistryValue[@Name='Managed']", NS)
        self.assertEqual(managed.attrib["Value"], "2")
        for name in ("Mode", "Account"):
            self.assertIsNotNone(self.root.find(f".//w:RegistryValue[@Name='{name}']", NS))

    def test_shared_binary_folder_permissions_are_mode_conditioned(self):
        for component_id in ("LoomExecutable", "LoomTrayExecutable"):
            component = self.root.find(f".//w:Component[@Id='{component_id}']", NS)
            permission = component.find("w:CreateFolder/w:PermissionEx", NS)
            self.assertEqual(permission.attrib["Condition"], component.attrib["Condition"])

    def test_each_architecture_has_a_self_contained_payload(self):
        media = self.root.find(".//w:MediaTemplate", NS)
        self.assertEqual(media.attrib["EmbedCab"], "yes")


class WindowsMsiWorkflowTests(unittest.TestCase):
    def test_acceptance_reuses_downloads_and_fixtures_without_rebuilding(self):
        workflow = (ROOT / ".github/workflows/windows-msi-test.yml").read_text()
        build, acceptance = workflow.split("\n  acceptance:\n")
        self.assertIn("Upload downloadable installers", build)
        self.assertIn("Upload acceptance fixtures", build)
        self.assertNotIn("overwrite: true", build)
        self.assertIn("needs: [changes, build]", acceptance)
        self.assertIn("suite: ${{ fromJSON(needs.changes.outputs.suites) }}", acceptance)
        self.assertIn("candidate: ${{ steps.filter.outputs.candidate }}", build)
        self.assertIn("suites: ${{ steps.filter.outputs.suites }}", build)
        self.assertIn("if: needs.changes.outputs.candidate == 'true'", build)
        for name in ("windows-msi-UNSIGNED-TEST-${{ github.run_id }}-${{ github.run_attempt }}",
                     "windows-msi-fixtures-${{ github.run_id }}-${{ github.run_attempt }}"):
            self.assertIn(name, build)
        downloads = acceptance.split("      - name: Verify source and artifact hashes", 1)[0]
        self.assertNotIn("github.run_attempt", downloads)
        for output, step in (("candidate_artifact_id", "candidate_upload"),
                             ("fixture_artifact_id", "fixture_upload")):
            self.assertIn(f"{output}: ${{{{ steps.{step}.outputs.artifact-id }}}}", build)
            self.assertIn(f"id: {step}", build)
            self.assertIn(f"artifact-ids: ${{{{ needs.build.outputs.{output} }}}}", downloads)
        self.assertIn("Require build artifact IDs", downloads)
        self.assertEqual(downloads.count("merge-multiple: true"), 2)
        self.assertIn("verify-msi-artifacts.ps1", acceptance)
        verify = (ROOT / "packaging/windows/verify-msi-artifacts.ps1").read_text()
        for requirement in ("SourceSha", "checksums.txt", "build.txt", "Get-FileHash"):
            self.assertIn(requirement, verify)
        self.assertIn("msi-smoke-test.ps1", acceptance)
        for forbidden in ("go build", "pnpm ", "build-msi.ps1", "setup-go"):
            self.assertNotIn(forbidden, acceptance)
        smoke = (ROOT / "packaging/windows/msi-smoke-test.ps1").read_text()
        self.assertIn("$first = Join-Path $DownloadDirectory 'loom_0.0.0-pre.1_windows_amd64.msi'", smoke)
        self.assertIn('Invoke-Msi @(\'/i\', "`"$first`""', smoke)
        self.assertNotIn("build-msi.ps1", smoke)
        self.assertNotIn("LOOM_FOLDER_APPROVAL", smoke)

    def test_credentials_and_installer_operations_are_bounded(self):
        smoke = (ROOT / "packaging/windows/msi-smoke-test.ps1").read_text()
        child = (ROOT / "packaging/windows/msi-credential-install.ps1").read_text()
        self.assertNotIn("InstallProduct(", smoke)
        self.assertIn("RedirectStandardInput = $true", smoke)
        self.assertIn("$process.WaitForExit(180000)", smoke)
        self.assertIn("$result.WaitForExit(180000)", smoke)
        self.assertIn("$process.WaitForExit(60000)", smoke)
        self.assertIn("[Console]::In.ReadLine()", child)
        self.assertIn("InstallProduct(", child)
        self.assertNotIn("Write-Error", child)

    def test_fast_ci_check_is_filtered_and_not_lifecycle(self):
        workflow = (ROOT / ".github/workflows/ci.yml").read_text()
        job = workflow.split("\n  windows-msi:\n", 1)[1].split("\n  macos-updater:\n", 1)[0]
        self.assertIn("needs.changes.outputs.installer == 'true'", job)
        self.assertIn("build-msi.ps1", job)
        self.assertNotIn("msi-smoke-test.ps1", job)

    def test_mode_change_checks_apply_the_requested_properties(self):
        smoke = (ROOT / "packaging/windows/msi-smoke-test.ps1").read_text()
        checks = [line for line in smoke.splitlines()
                  if "Invoke-Msi" in line and "LOOM_MODE=" in line and "$false" in line]
        self.assertEqual(len(checks), 2)
        for check in checks:
            self.assertIn("'/i'", check)
            self.assertIn("'REINSTALL=ALL'", check)
            self.assertIn("'REINSTALLMODE=amus'", check)
            self.assertNotIn("'/fa'", check)


if __name__ == "__main__":
    unittest.main()
