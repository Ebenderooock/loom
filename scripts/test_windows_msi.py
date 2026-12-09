import unittest
import xml.etree.ElementTree as ET
from pathlib import Path


ROOT = Path(__file__).resolve().parent.parent
NS = {"w": "http://wixtoolset.org/schemas/v4/wxs"}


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
        self.assertEqual(components, {"LoomExecutable"})
        self.assertEqual(references, components)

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
            self.assertEqual(element.attrib["ExeCommand"], command)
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
        self.assertEqual(init.attrib["Before"], "InstallServices")
        self.assertIn("NOT WIX_UPGRADE_DETECTED", init.attrib["Condition"])
        self.assertEqual(self.root.find(".//w:MajorUpgrade", NS).attrib["Schedule"], "afterInstallExecute")

    def test_machine_paths_are_private_and_search_results_are_secure_public_properties(self):
        for name in ("LoomInstallDir", "LoomDataRoot", "LoomConfigDir", "LoomLogDir"):
            self.assertIsNotNone(self.root.find(f".//w:Directory[@Id='{name}']", NS))
            self.assertFalse(name.isupper())
        properties = self.root.findall(".//w:Property", NS)
        searches = [element for element in properties if len(element)]
        self.assertEqual(len(searches), 6)
        for element in searches:
            self.assertTrue(element.attrib["Id"].isupper())
            self.assertEqual(element.attrib["Secure"], "yes")


if __name__ == "__main__":
    unittest.main()
