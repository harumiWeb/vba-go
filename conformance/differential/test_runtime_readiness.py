"""Offline readiness checks; all values are synthetic, not observations."""

import copy
import unittest

from conformance.differential.runtime_readiness import assess_runtime_readiness


SESSION = "synthetic-session-1"
COMPLETE = {
    "session_id": SESSION,
    "method": "synthetic capture method",
    "harness_revision": "synthetic-harness-rev",
    "environment": {
        "windows_version": "synthetic windows",
        "excel_version": "synthetic excel",
        "excel_build": "synthetic build",
        "vba_version": "synthetic vba",
        "bitness": 64,
        "locale": "synthetic locale",
    },
}


class RuntimeReadinessTests(unittest.TestCase):
    def test_complete_same_session_is_ready(self):
        before = copy.deepcopy(COMPLETE)
        self.assertEqual(assess_runtime_readiness(COMPLETE, SESSION),
                         {"status": "ready", "reasons": []})
        self.assertEqual(COMPLETE, before)

    def test_missing_vba_version_is_incomplete_and_stays_missing(self):
        provenance = copy.deepcopy(COMPLETE)
        provenance["environment"]["vba_version"] = None
        result = assess_runtime_readiness(provenance, SESSION)
        self.assertEqual(result["status"], "incomplete")
        self.assertIn("environment.vba_version is missing", result["reasons"])
        self.assertIsNone(provenance["environment"]["vba_version"])

    def test_missing_environment_value_is_incomplete_and_input_is_unchanged(self):
        provenance = copy.deepcopy(COMPLETE)
        provenance["environment"].pop("excel_build")
        before = copy.deepcopy(provenance)
        result = assess_runtime_readiness(provenance, SESSION)
        self.assertEqual(result["status"], "incomplete")
        self.assertIn("environment.excel_build is missing", result["reasons"])
        self.assertEqual(provenance, before)

    def test_blank_string_environment_values_are_incomplete(self):
        for field in ("windows_version", "excel_version", "excel_build", "vba_version", "locale"):
            for value in ("", " \t\r\n"):
                with self.subTest(field=field, value=repr(value)):
                    provenance = copy.deepcopy(COMPLETE)
                    provenance["environment"][field] = value
                    before = copy.deepcopy(provenance)
                    result = assess_runtime_readiness(provenance, SESSION)
                    self.assertEqual(result["status"], "incomplete")
                    self.assertIn(f"environment.{field} is missing", result["reasons"])
                    self.assertEqual(provenance, before)

    def test_non_string_environment_metadata_is_rejected_without_mutation(self):
        invalid_values = ([], {}, False, 7)
        for field in ("windows_version", "excel_version", "excel_build", "vba_version", "locale"):
            for value in invalid_values:
                with self.subTest(field=field, value=repr(value)):
                    provenance = copy.deepcopy(COMPLETE)
                    provenance["environment"][field] = value
                    before = copy.deepcopy(provenance)
                    result = assess_runtime_readiness(provenance, SESSION)
                    self.assertEqual(result["status"], "incomplete")
                    self.assertIn(f"environment.{field} must be a nonempty string", result["reasons"])
                    self.assertEqual(provenance, before)

    def test_missing_harness_revision_is_incomplete(self):
        provenance = copy.deepcopy(COMPLETE)
        provenance["harness_revision"] = None
        result = assess_runtime_readiness(provenance, SESSION)
        self.assertEqual(result["status"], "incomplete")
        self.assertIn("harness_revision is missing", result["reasons"])

    def test_missing_method_is_incomplete(self):
        provenance = copy.deepcopy(COMPLETE)
        provenance["method"] = None
        result = assess_runtime_readiness(provenance, SESSION)
        self.assertEqual(result["status"], "incomplete")
        self.assertIn("method is missing", result["reasons"])

    def test_provenance_from_another_session_is_incomplete(self):
        result = assess_runtime_readiness(COMPLETE, "synthetic-session-2")
        self.assertEqual(result["status"], "incomplete")
        self.assertIn("provenance belongs to a different session", result["reasons"])

    def test_invalid_reference_bitness_is_incomplete(self):
        for value in ("64-bit", True, 32.0, 0):
            with self.subTest(value=repr(value)):
                provenance = copy.deepcopy(COMPLETE)
                provenance["environment"]["bitness"] = value
                before = copy.deepcopy(provenance)
                result = assess_runtime_readiness(provenance, SESSION)
                self.assertEqual(result["status"], "incomplete")
                self.assertIn("environment.bitness must be 32 or 64", result["reasons"])
                self.assertEqual(provenance, before)

    def test_both_valid_bitness_values_are_ready(self):
        for value in (32, 64):
            with self.subTest(value=value):
                provenance = copy.deepcopy(COMPLETE)
                provenance["environment"]["bitness"] = value
                self.assertEqual(assess_runtime_readiness(provenance, SESSION),
                                 {"status": "ready", "reasons": []})


if __name__ == "__main__":
    unittest.main()
