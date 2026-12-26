"""Real engine integration tests; references remain explicitly synthetic."""

import copy
import json
import os
from pathlib import Path
import subprocess
import sys
import tempfile
from time import sleep
import unittest
from unittest.mock import Mock, call, patch

from compare_compile import compare, digest, load, validate
from observe_engine import FIXTURES, REPO, fixture_case, observe


def _cleanup_probe_dir(directory, probe, *, windows):
    for delay in (0.05, 0.10, 0.20, 0.40):
        try:
            directory.cleanup()
        except PermissionError as exc:
            if (not windows or getattr(exc, "winerror", None) != 32
                    or not isinstance(exc.filename, str) or Path(exc.filename) != probe):
                raise
        else:
            return
        sleep(delay)
    directory.cleanup()


class EngineObservationTests(unittest.TestCase):
    @classmethod
    def setUpClass(cls):
        cls.temp = tempfile.TemporaryDirectory()
        windows = os.name == "nt"
        cls.probe = Path(cls.temp.name) / ("probe.exe" if windows else "probe")
        cls.addClassCleanup(_cleanup_probe_dir, cls.temp, cls.probe, windows=windows)
        subprocess.run([os.environ.get("VBA_GO_TOOL", "go"), "build", "-o", str(cls.probe),
                        "./internal/cmd/compileobserve"], cwd=REPO, check=True)

    def capture(self, name="long-one"):
        return observe(fixture_case("m1-single-" + name), "Experiment", self.probe)

    def test_all_existing_fixtures_save_and_validate(self):
        for case in load(FIXTURES / "cases.json")["cases"]:
            with self.subTest(case=case["case_id"]):
                record = observe(fixture_case(case["case_id"]), "Experiment", self.probe)
                path = Path(self.temp.name) / (case["case_id"] + ".json")
                path.write_text(json.dumps(record, ensure_ascii=True), encoding="utf-8")
                saved = load(path)
                validate(saved)
                self.assertEqual(saved["input_sha256"], case["input_sha256"])
                self.assertEqual(saved["input"], case["input"])
                self.assertEqual(saved["feature_ids"], case["feature_ids"])
                self.assertNotEqual(saved["observation"]["outcome"], "accepted")
                self.assertTrue(all(v is None for v in saved["profile"].values()))
                self.assertIn("compile.project-checks-unverified",
                              [d["code"] for d in saved["observation"]["diagnostics"]])

    def test_partial_and_proven_violation_coexist(self):
        record = self.capture("duplicate-with-gap")
        self.assertEqual(record["observation"]["outcome"], "rejected")
        findings = record["observation"]["diagnostics"]
        violation = next(d for d in findings if d["code"] == "compile.duplicate-local")
        self.assertEqual(violation["kind"], "violation")
        self.assertIsNone(violation["message"])
        self.assertIsNotNone(violation["previous"])
        text = record["input"]["modules"][0]["source"].encode("utf-8")
        span = violation["span"]
        self.assertEqual(span["module_index"], 0)
        self.assertEqual(text[span["start_byte"]:span["end_byte"]].lower(), b"x")
        self.assertTrue(any(d["kind"] == "incomplete" for d in findings))
        self.assertIsNone(next(d for d in findings if d["code"] ==
                               "compile.project-checks-unverified")["span"])

    def test_body_cli_envelope_is_not_a_saved_v1_observation(self):
        cli = Path(self.temp.name) / ("vba.exe" if os.name == "nt" else "vba")
        subprocess.run([os.environ.get("VBA_GO_TOOL", "go"), "build", "-o", str(cli),
                        "./cmd/vba"], cwd=REPO, check=True)
        execution = subprocess.run([
            str(cli), "compile", "--scope", "standard-module-body-v1", "--json",
            "--project", "Experiment", "--module", "Main=" + str(FIXTURES / "sources/long-one.bas"),
            "--attributes-known-empty"], encoding="utf-8", capture_output=True, check=True)
        body = json.loads(execution.stdout)
        self.assertEqual(body["schema_version"], 2)
        self.assertEqual(body["verdict"], "valid")
        self.assertEqual(body["project_result"]["verdict"], "indeterminate")
        with self.assertRaises(ValueError):
            validate(body)
        self.assertEqual(compare(None, body)["status"], "incomparable")
        # Inject the real binary's envelope at the private probe boundary:
        # even additional probe-looking fields must not erase its scope.
        body.update(applied_input={"project": "Experiment", "modules":
                    fixture_case("m1-single-long-one")["input"]["modules"]}, outcome="unverified")
        execution.stdout = json.dumps(body)
        with patch("observe_engine.subprocess.run", return_value=execution):
            with self.assertRaisesRegex(ValueError, "scoped CLI envelopes"):
                self.capture()

    def test_no_reference_is_incomparable(self):
        self.assertEqual(compare(None, self.capture())["status"], "incomparable")

    def test_synthetic_reference_is_incomparable(self):
        candidate = self.capture()
        reference = copy.deepcopy(candidate)
        reference["capture"]["origin"] = "synthetic"
        result = compare(reference, candidate)
        self.assertEqual(result["status"], "incomparable")
        self.assertTrue(any("requires reference origin" in r for r in result["reasons"]))

    def test_unknown_profile_blocks_even_definitive_rejection(self):
        candidate = self.capture("duplicate-local")
        reference = copy.deepcopy(candidate)  # Synthetic test input, never saved as evidence.
        reference["capture"].update(origin="reference", controls_passed=True, cleanup_confirmed=True)
        reference["profile"]["reference_implementation"] = "vba-go"
        result = compare(reference, candidate)
        self.assertEqual(result["status"], "incomparable")
        self.assertTrue(any("incomplete input/profile" in r for r in result["reasons"]))

    def test_input_difference_blocks_comparison(self):
        candidate = self.capture()
        reference = copy.deepcopy(candidate)
        reference["input"]["modules"][0]["source"] += "\n"
        reference["input_sha256"] = digest(reference["input"])
        result = compare(reference, candidate)
        self.assertEqual(result["status"], "incomparable")
        self.assertIn("different input_sha256", result["reasons"])

    def test_exact_unicode_crlf_and_unknown_attributes(self):
        case = fixture_case("m1-single-long-one")
        module = case["input"]["modules"][0]
        module["source"] = "' 日本語 😀\r\n" + module["source"].replace("\n", "\r\n")
        module["attributes"] = {"unacquired": None, "typed_test": [False, 0, "0"]}
        case["input_sha256"] = digest(case["input"])
        record = observe(case, "Experiment", self.probe)
        self.assertEqual(record["input"], case["input"])
        raw = json.loads(record["capture"]["raw"])
        self.assertEqual(digest(raw["probe_observation"]["applied_input"]["modules"]),
                         digest(case["input"]["modules"]))
        self.assertEqual(raw["applied_conditions"]["attributes_known_empty"], [False])
        self.assertIsNone(raw["applied_conditions"]["reference_names"])
        self.assertTrue(any(d["code"] == "compile.context" for d in record["observation"]["diagnostics"]))

    def test_names_and_conditions_are_logical_not_reference_evidence(self):
        record = self.capture("undeclared-closed")
        raw = json.loads(record["capture"]["raw"])
        self.assertIn("N", raw["fixture_preconditions_not_asserted"])
        self.assertFalse(raw["applied_conditions"]["target_profile_applied"])
        self.assertNotIn("compile.undeclared-name", [d["code"] for d in record["observation"]["diagnostics"]])
        self.assertEqual(record["capture"]["origin"], "engine")
        self.assertEqual(record["capture"]["status"], "observed")
        self.assertEqual(record["producer"]["implementation"], "vba-go")
        self.assertTrue(record["producer"]["version"].startswith("binary-sha256:"))

    def test_bom_source_identity_and_original_offsets(self):
        # BOM is part of the abstract input. Never decode/strip it for hashing
        # or echo validation. Offsets below are independently counted bytes.
        case = fixture_case("m1-single-duplicate-local")
        text = '\ufeffOption Explicit\nSub Work()\nDim x As Long\nDim X As Long\nEnd Sub\n'
        case["input"]["modules"][0]["source"] = text
        case["input_sha256"] = digest(case["input"])
        record = observe(case, "Experiment", self.probe)
        raw = json.loads(record["capture"]["raw"])
        self.assertEqual(record["input"]["modules"][0]["source"], text)
        self.assertEqual(raw["probe_observation"]["applied_input"]["modules"][0]["source"], text)
        self.assertEqual(record["input_sha256"], digest(case["input"]))
        violation = next(d for d in record["observation"]["diagnostics"]
                         if d["code"] == "compile.duplicate-local")
        self.assertEqual(violation["span"], {"module_index": 0, "start_byte": 48, "end_byte": 49})
        self.assertEqual(violation["previous"], {"module_index": 0, "start_byte": 34, "end_byte": 35})
        without = copy.deepcopy(case)
        without["input"]["modules"][0]["source"] = text[1:]
        self.assertNotEqual(record["input_sha256"], digest(without["input"]))

    def test_processing_failure_does_not_become_rejection(self):
        case = fixture_case("m1-single-long-one")
        case["input"]["modules"][0]["kind"] = "class"
        case["input_sha256"] = digest(case["input"])
        with self.assertRaises(subprocess.CalledProcessError):
            observe(case, "Experiment", self.probe)

    def test_identical_bodies_keep_separate_source_identity(self):
        case = fixture_case("m1-single-duplicate-local")
        case["input"]["modules"].append(copy.deepcopy(case["input"]["modules"][0]))
        case["input"]["modules"][1]["name"] = "Second"
        case["input_sha256"] = digest(case["input"])
        record = observe(case, "Experiment", self.probe)
        duplicates = [d for d in record["observation"]["diagnostics"]
                      if d["code"] == "compile.duplicate-local"]
        self.assertEqual([d["span"]["module_index"] for d in duplicates], [0, 1])
        self.assertEqual([d["previous"]["module_index"] for d in duplicates], [0, 1])

    def test_empty_source_and_unknown_name_are_not_guessed(self):
        case = fixture_case("m1-single-long-one")
        case["input"]["modules"][0]["source"] = ""
        case["input_sha256"] = digest(case["input"])
        record = observe(case, "Experiment", self.probe)
        self.assertEqual(record["input"]["modules"][0]["source"], "")
        self.assertEqual(record["observation"]["outcome"], "unverified")
        case["input"]["modules"][0]["name"] = ""
        case["input_sha256"] = digest(case["input"])
        with self.assertRaisesRegex(ValueError, "module name"):
            observe(case, "Experiment", self.probe)

    def test_file_adapter_and_missing_reference_cli(self):
        path = Path(self.temp.name) / "saved-engine.json"
        subprocess.run([sys.executable, str(REPO / "conformance/differential/observe_engine.py"),
                        "--probe", str(self.probe), "--case-id", "m1-single-long-one",
                        "--project", "Experiment", "--output", str(path)], check=True)
        validate(load(path))
        comparison = subprocess.run([sys.executable, str(REPO / "conformance/differential/compare_compile.py"),
                                     str(Path(self.temp.name) / "missing-reference.json"), str(path)],
                                    capture_output=True, encoding="utf-8")
        self.assertEqual(comparison.returncode, 2)
        self.assertEqual(json.loads(comparison.stdout)["status"], "incomparable")


class ProbeCleanupTests(unittest.TestCase):
    def setUp(self):
        self.directory = Mock()
        self.directory.name = "class-temp"
        self.probe = Path(self.directory.name) / "probe.exe"

    @staticmethod
    def sharing_violation(path, *, winerror=32):
        error = PermissionError(13, "cannot delete temporary file", str(path))
        error.winerror = winerror
        return error

    @patch("test_observe_engine.sleep")
    def test_immediate_success_does_not_wait(self, wait):
        _cleanup_probe_dir(self.directory, self.probe, windows=True)
        self.directory.cleanup.assert_called_once_with()
        wait.assert_not_called()

    @patch("test_observe_engine.sleep")
    def test_windows_probe_sharing_violation_recovers(self, wait):
        self.directory.cleanup.side_effect = [
            self.sharing_violation(self.probe), self.sharing_violation(self.probe), None
        ]
        _cleanup_probe_dir(self.directory, self.probe, windows=True)
        self.assertEqual(self.directory.cleanup.call_count, 3)
        self.assertEqual(wait.call_args_list, [call(0.05), call(0.10)])

    @patch("test_observe_engine.sleep")
    def test_persistent_sharing_violation_propagates_after_four_retries(self, wait):
        failures = [self.sharing_violation(self.probe) for _ in range(5)]
        self.directory.cleanup.side_effect = failures
        with self.assertRaises(PermissionError) as raised:
            _cleanup_probe_dir(self.directory, self.probe, windows=True)
        self.assertIs(raised.exception, failures[-1])
        self.assertEqual(self.directory.cleanup.call_count, 5)
        self.assertEqual(wait.call_args_list, [call(0.05), call(0.10), call(0.20), call(0.40)])

    @patch("test_observe_engine.sleep")
    def test_other_windows_cleanup_errors_propagate_immediately(self, wait):
        for error in (
                self.sharing_violation(self.probe.with_name("vba.exe")),
                self.sharing_violation(Path("another-temp") / self.probe.name),
                self.sharing_violation(self.probe, winerror=5),
                PermissionError("no filename or Windows error code"),
                RuntimeError("unrelated failure")):
            with self.subTest(error=error):
                self.directory.cleanup.reset_mock()
                self.directory.cleanup.side_effect = error
                with self.assertRaises(type(error)) as raised:
                    _cleanup_probe_dir(self.directory, self.probe, windows=True)
                self.assertIs(raised.exception, error)
                self.directory.cleanup.assert_called_once_with()
                wait.assert_not_called()

    @patch("test_observe_engine.sleep")
    def test_non_windows_keeps_single_cleanup_attempt(self, wait):
        error = self.sharing_violation(self.probe)
        self.directory.cleanup.side_effect = error
        with self.assertRaises(PermissionError) as raised:
            _cleanup_probe_dir(self.directory, self.probe, windows=False)
        self.assertIs(raised.exception, error)
        self.directory.cleanup.assert_called_once_with()
        wait.assert_not_called()

    def test_build_failure_keeps_class_cleanup_registered(self):
        class BuildFailure(EngineObservationTests):
            pass

        self.addCleanup(BuildFailure.doClassCleanups)
        error = subprocess.CalledProcessError(1, ["go", "build"])
        with patch("test_observe_engine.tempfile.TemporaryDirectory", return_value=self.directory),                 patch("test_observe_engine.subprocess.run", side_effect=error):
            with self.assertRaises(subprocess.CalledProcessError) as raised:
                BuildFailure.setUpClass()
        self.assertIs(raised.exception, error)
        self.directory.cleanup.assert_not_called()
        BuildFailure.doClassCleanups()
        self.assertEqual(BuildFailure.tearDown_exceptions, [])
        self.directory.cleanup.assert_called_once_with()


if __name__ == "__main__":
    unittest.main()
