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
            self.assertEqual(properties, {
                "LOOM_MODE", "LOOM_ACCOUNT", "LOOM_DOWNLOAD",
                "LOOM_LIBRARY", "LOOM_FOLDER_APPROVAL",
            })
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
        # Account creation and service registration precede SID-based grants.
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
            "LOOM_SAVED_DOWNLOAD", "LOOM_SAVED_LIBRARY",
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

    def test_existing_media_grants_use_guarded_nonpropagating_handle_writes(self):
        helper = (ROOT / "cmd/loom-msi-setup/media_acl_windows.go").read_text()
        self.assertIn("windows.OBJ_DONT_REPARSE", helper)
        self.assertIn("windows.FileIdBothDirectoryRestartInfo", helper)
        self.assertIn("node.before", helper)
        self.assertIn("node.after", helper)
        # SetSecurityInfo's documented nonpropagation guarantee requires
        # MAXIMUM_ALLOWED opens. Enforce that explicit request and reject
        # reverting to the disproved assumption about NtSetSecurityObject.
        self.assertIn("access = windows.MAXIMUM_ALLOWED", helper)
        self.assertIn("grantedAccess&requiredAccess != requiredAccess", helper)
        self.assertIn("access |= windows.FILE_READ_DATA", helper)
        self.assertIn("windows.SetSecurityInfo(h,", helper)
        self.assertNotIn('NewProc("NtSetSecurityObject")', helper)
        # Never use a path-based ACL setter or a path walker. Native tests
        # additionally require unchanged children, outside link targets and
        # exact descriptors; matching these source strings is not proof.
        self.assertNotRegex(
            helper, r"(?:windows\.)?(?:SetNamedSecurityInfo|WalkDir|Walk)\s*\("
        )


if __name__ == "__main__":
    unittest.main()
