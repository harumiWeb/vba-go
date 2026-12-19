"""Synthetic records test the comparator, never Microsoft VBA behavior."""

import copy
import json
from pathlib import Path
import subprocess
import sys
import tempfile
import unittest

from compare_compile import compare, digest, load, validate


ROOT = Path(__file__).parent


def records():
    # Deliberately simulated provenance; these dictionaries are never saved/promoted.
    reference = load(ROOT / "examples" / "synthetic.json")
    reference["capture"]["origin"] = "reference"
    candidate = copy.deepcopy(reference)
    candidate["capture"]["origin"] = "engine"
    candidate["producer"] = {"implementation": "vba-go", "version": "test-only",
                             "os": "Linux test-only"}
    return reference, candidate


class ComparisonTests(unittest.TestCase):
    def test_acceptance_truth_table(self):
        for left in ("accepted", "rejected"):
            for right in ("accepted", "rejected"):
                with self.subTest(left=left, right=right):
                    ref, candidate = records()
                    ref["observation"]["outcome"] = left
                    candidate["observation"]["outcome"] = right
                    self.assertEqual(compare(ref, candidate)["status"],
                                     "matched" if left == right else "different")

    def test_synthetic_never_matches(self):
        ref, candidate = records()
        for side in (ref, candidate):
            side["capture"]["origin"] = "synthetic"
            self.assertEqual(compare(ref, candidate)["status"], "incomparable")

    def test_profile_changes_and_missing_information(self):
        ref, baseline = records()
        replacements = {
            "reference_implementation": "Other VBA", "host_version": "17",
            "host_build": "other", "vba_version": "other", "bitness": 32,
            "os": "other", "locale": "en-US", "code_page": "1252",
            "conditional_constants": {"Win64": False},
            "references": [], "host_state": {"addins": ["other"]},
        }
        for key, value in replacements.items():
            with self.subTest(key=key):
                candidate = copy.deepcopy(baseline)
                candidate["profile"][key] = value
                self.assertEqual(compare(ref, candidate)["status"], "incomparable")
                # Even identical unknown profiles are not compatible evidence.
                candidate["profile"][key] = None
                unknown_ref = copy.deepcopy(ref)
                unknown_ref["profile"][key] = None
                self.assertEqual(compare(unknown_ref, candidate)["status"], "incomparable")
                del candidate["profile"][key]
                self.assertEqual(compare(ref, candidate)["status"], "incomparable")

    def test_reference_priority_and_typed_constants(self):
        ref, candidate = records()
        candidate["profile"]["references"].reverse()
        self.assertEqual(compare(ref, candidate)["status"], "incomparable")
        ref, candidate = records()
        ref["profile"]["conditional_constants"] = {"X": 1}
        candidate["profile"]["conditional_constants"] = {"X": True}
        self.assertEqual(compare(ref, candidate)["status"], "incomparable")

    def test_input_changes_and_tampering(self):
        for key, value in (("source", "Option Explicit\r\n"), ("name", "Other"),
                           ("kind", "class"), ("attributes", {"VB_PredeclaredId": True})):
            with self.subTest(key=key):
                ref, candidate = records()
                candidate["input"]["modules"][0][key] = value
                self.assertEqual(compare(ref, candidate)["status"], "incomparable")
                candidate["input_sha256"] = digest(candidate["input"])
                self.assertEqual(compare(ref, candidate)["status"], "incomparable")

    def test_line_endings_and_unicode_preserved(self):
        ref, candidate = records()
        for record in (ref, candidate):
            record["input"]["modules"][0]["source"] = "' 日本語😀\r\n"
            record["input_sha256"] = digest(record["input"])
        self.assertEqual(compare(ref, candidate)["status"], "matched")
        candidate["input"]["modules"][0]["source"] = "' 日本語😀\n"
        candidate["input_sha256"] = digest(candidate["input"])
        self.assertEqual(compare(ref, candidate)["status"], "incomparable")

    def test_multiple_modules_attributes_and_reference_metadata(self):
        ref, candidate = records()
        for record in (ref, candidate):
            module = copy.deepcopy(record["input"]["modules"][0])
            module["name"] = "Second"
            record["input"]["modules"].append(module)
            record["input_sha256"] = digest(record["input"])
        self.assertEqual(compare(ref, candidate)["status"], "matched")
        candidate["input"]["modules"].reverse()
        candidate["input_sha256"] = digest(candidate["input"])
        self.assertEqual(compare(ref, candidate)["status"], "incomparable")
        for unknown in (None, "", "bad-hash"):
            ref, candidate = records()
            for record in (ref, candidate):
                record["profile"]["references"][0]["metadata_sha256"] = unknown
            self.assertEqual(compare(ref, candidate)["status"], "incomparable")
        ref, candidate = records()
        for record in (ref, candidate):
            record["input"]["modules"][0]["attributes"] = {"VB_PredeclaredId": None}
            record["input_sha256"] = digest(record["input"])
        self.assertEqual(compare(ref, candidate)["status"], "incomparable")

    def test_empty_source_is_not_missing_source(self):
        ref, candidate = records()
        for record in (ref, candidate):
            record["input"]["modules"][0]["source"] = ""
            record["input_sha256"] = digest(record["input"])
        self.assertEqual(compare(ref, candidate)["status"], "matched")

    def test_capture_failures_and_unknown_outcomes(self):
        changes = [("status", "pending"), ("status", "failed"), ("raw", None),
                   ("method", ""), ("harness_revision", None), ("captured_at", None),
                   ("captured_at", "2026-12-09"), ("source_verified", False),
                   ("source_verified", 1)]
        for role in (0, 1):
            for key, value in changes:
                with self.subTest(role=role, key=key, value=value):
                    pair = records()
                    pair[role]["capture"][key] = value
                    self.assertEqual(compare(*pair)["status"], "incomparable")
            for value in (None, "unverified", "unsupported"):
                pair = records()
                pair[role]["observation"]["outcome"] = value
                self.assertEqual(compare(*pair)["status"], "incomparable")
        for key in ("controls_passed", "cleanup_confirmed"):
            ref, candidate = records()
            ref["capture"][key] = False
            self.assertEqual(compare(ref, candidate)["status"], "incomparable")

    def test_diagnostics_not_inferred_or_compared(self):
        ref, candidate = records()
        candidate["observation"]["diagnostics"] = [{"code": "engine-only", "line": 12}]
        original = copy.deepcopy(ref)
        result = compare(ref, candidate)
        self.assertEqual(result["status"], "matched")
        self.assertEqual(result["scope"], "compile-acceptance-only")
        self.assertIn("diagnostics", result["excluded"])
        self.assertEqual(ref, original)
        self.assertIsNone(ref["observation"]["diagnostics"])

    def test_invalid_record_shapes(self):
        ref, candidate = records()
        for invalid in (None, [], {}, {"schema_version": 2}):
            self.assertEqual(compare(invalid, candidate)["status"], "incomparable")
        for key, value in (("phase", "runtime"), ("case_id", "other"),
                           ("spec_sha256", "0" * 64), ("feature_ids", ["other"])):
            changed = copy.deepcopy(ref)
            changed[key] = value
            self.assertEqual(compare(changed, candidate)["status"], "incomparable")

    def test_load_rejects_duplicate_keys_and_non_json(self):
        with tempfile.TemporaryDirectory() as directory:
            path = Path(directory) / "bad.json"
            for content in ('{"x":1,"x":2}', '{"x":NaN}', '{'):
                path.write_text(content, encoding="utf-8")
                with self.assertRaises(ValueError):
                    load(path)

    def test_saved_synthetic_example_and_cli_exit_codes(self):
        example = ROOT / "examples" / "synthetic.json"
        validate(load(example))
        with tempfile.TemporaryDirectory() as directory:
            ref_path, candidate_path = (Path(directory) / n for n in ("ref.json", "candidate.json"))
            ref, candidate = records()
            ref_path.write_text(json.dumps(ref), encoding="utf-8")
            for status, outcome, origin, code in (("matched", "accepted", "engine", 0),
                    ("different", "rejected", "engine", 1),
                    ("incomparable", "accepted", "synthetic", 2)):
                candidate["observation"]["outcome"] = outcome
                candidate["capture"]["origin"] = origin
                candidate_path.write_text(json.dumps(candidate), encoding="utf-8")
                run = subprocess.run([sys.executable, str(ROOT / "compare_compile.py"),
                                      str(ref_path), str(candidate_path)],
                                     capture_output=True, text=True, check=False)
                self.assertEqual(run.returncode, code, run.stderr)
                self.assertEqual(json.loads(run.stdout)["status"], status)


if __name__ == "__main__":
    unittest.main()
