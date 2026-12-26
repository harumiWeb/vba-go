"""Synthetic-only tests for the offline runtime comparator."""

import copy
import hashlib
import json
from pathlib import Path
import subprocess
import sys
import tempfile
import unittest

from compare_runtime import canonical, compare, load, validate


ROOT = Path(__file__).parent
SOURCE = "Option Explicit\nPublic Function Echo(ByVal value As Long) As Long\nEcho = value\nEnd Function\n"


def record(origin, outcome="return", value=None, error=None):
    inputs = {"source": SOURCE,
              "source_sha256": hashlib.sha256(SOURCE.encode()).hexdigest(),
              "entry": "Echo", "arguments": [{"type": "Long", "value": 7}],
              "effects_declared": []}
    observation = {"outcome": outcome, "effects_observed": []}
    if value is not None:
        observation["value"] = value
    if error is not None:
        observation["error"] = error
    environment = ({"windows_version": "SYNTHETIC", "excel_version": "SYNTHETIC",
                    "excel_build": "SYNTHETIC", "vba_version": "SYNTHETIC",
                    "bitness": 64, "locale": "SYNTHETIC"} if origin == "reference" else
                   {"os": "synthetic engine test", "go": "go-test"})
    return {"schema_version": 1, "phase": "runtime", "case_id": "synthetic-echo-7",
            "input": inputs,
            "input_sha256": hashlib.sha256(canonical(inputs)).hexdigest(),
            "capture": {"origin": origin, "status": "observed", "method": "synthetic test only",
                        "harness_revision": "test-v1", "captured_at": "2026-12-11T00:00:00Z",
                        "source_verified": True, "environment": environment},
            "observation": observation}


def pair(outcome="return", value=None, error=None):
    ref = record("reference", outcome, value, error)
    engine = copy.deepcopy(ref)
    engine["capture"]["origin"] = "engine"
    engine["capture"]["environment"] = {"os": "synthetic engine test", "go": "go-test"}
    return ref, engine


class RuntimeComparisonTests(unittest.TestCase):
    def test_unpaired_surrogates_are_incomparable_at_runtime_value_boundaries(self):
        fields = {
            "source": ("input", "source"),
            "entry": ("input", "entry"),
            "argument 0 String value": ("input", "arguments", 0, "value"),
            "return value String value": ("observation", "value", "value"),
            "declared effect name": ("input", "effects_declared", 0, "name"),
            "declared effect value String value": ("input", "effects_declared", 0, "value", "value"),
            "observed effect name": ("observation", "effects_observed", 0, "name"),
            "observed effect value String value": ("observation", "effects_observed", 0, "value", "value"),
        }
        for surrogate in ("\ud800", "\udfff"):
            for label, path in fields.items():
                with self.subTest(surrogate=repr(surrogate), field=label):
                    ref, engine = pair(value={"type": "String", "value": "\ufffd"})
                    engine["input"]["arguments"] = [{"type": "String", "value": "\ufffd"}]
                    for container, key in ((engine["input"], "effects_declared"),
                                           (engine["observation"], "effects_observed")):
                        container[key] = [{"name": "effect", "value": {"type": "String", "value": "\ufffd"}}]
                    ref["input"] = copy.deepcopy(engine["input"])
                    ref["input_sha256"] = hashlib.sha256(canonical(ref["input"])).hexdigest()
                    target = engine
                    for key in path[:-1]:
                        target = target[key]
                    target[path[-1]] = surrogate
                    engine["input_sha256"] = hashlib.sha256(canonical(engine["input"])).hexdigest()
                    original = canonical(engine)
                    result = compare(ref, engine)
                    self.assertEqual(result["status"], "incomparable")
                    self.assertEqual(result["differences"], [])
                    self.assertEqual(result["reasons"],
                                     [f"invalid record: {label} cannot be represented losslessly as UTF-8"])
                    self.assertEqual(canonical(engine), original)

    def test_input_digest_does_not_mask_lossless_field_diagnostics(self):
        replacement = {"type": "String", "value": "\ufffd"}
        counter = {"type": "Long", "value": 1}
        cases = (
            ("argument", [replacement], [], "\ud800",
             "argument 0 String value cannot be represented losslessly as UTF-8"),
            ("effect name", [], [{"name": "\ufffd", "value": counter}], "\ud800",
             "declared effect name cannot be represented losslessly as UTF-8"),
            ("effect value", [], [{"name": "counter", "value": replacement}], "\ud800",
             "declared effect value String value cannot be represented losslessly as UTF-8"),
            ("digest mismatch", [replacement], [], "漢", "input SHA-256 mismatch"),
        )
        with tempfile.TemporaryDirectory() as directory:
            path = Path(directory) / "synthetic-case.json"
            for label, arguments, effects, actual, reason in cases:
                with self.subTest(field=label):
                    item = record("synthetic", value={"type": "Long", "value": 7})
                    item["input"].update(arguments=arguments, effects_declared=effects)
                    item["input_sha256"] = hashlib.sha256(canonical(item["input"])).hexdigest()
                    raw = canonical(item).replace(br'"\ufffd"', canonical(actual), 1)
                    path.write_bytes(raw)
                    run = subprocess.run(
                        [sys.executable, str(ROOT / "compare_runtime.py"), str(path), str(path)],
                        capture_output=True, text=True, check=False,
                    )
                    self.assertEqual(run.returncode, 2)
                    result = json.loads(run.stdout)
                    self.assertEqual(result["status"], "incomparable")
                    self.assertEqual(result["differences"], [])
                    self.assertEqual(result["reasons"], [f"invalid record: {reason}"])
                    self.assertEqual(path.read_bytes(), raw)

    def test_lossless_json_values_keep_identity_and_effect_order(self):
        value = "😀𝄞漢\ufffd\x00\\ud800"
        ref, engine = pair(value={"type": "String", "value": value})
        effects = [{"name": value, "value": {"type": "String", "value": value}},
                   {"name": "end", "value": {"type": "String", "value": ""}}]
        for item in (ref, engine):
            inputs = item["input"]
            inputs["source"] += "' " + value + "\n"
            inputs["source_sha256"] = hashlib.sha256(inputs["source"].encode("utf-8")).hexdigest()
            inputs["entry"] = value
            inputs["arguments"] = [{"type": "String", "value": value}]
            inputs["effects_declared"] = effects
            item["input_sha256"] = hashlib.sha256(canonical(inputs)).hexdigest()
            item["observation"]["effects_observed"] = effects
        with tempfile.TemporaryDirectory() as directory:
            path = Path(directory) / "engine.json"
            raw = canonical(engine)
            path.write_bytes(raw)
            decoded = load(path)
            self.assertEqual(decoded, engine)
            self.assertEqual(path.read_bytes(), raw)
            self.assertEqual(compare(ref, decoded)["status"], "matched")
            decoded["observation"]["effects_observed"].reverse()
            self.assertEqual(compare(ref, decoded)["differences"], ["effects.candidate.value"])

    def test_invalid_utf8_file_is_incomparable(self):
        with tempfile.TemporaryDirectory() as directory:
            path = Path(directory) / "invalid.json"
            raw = b'{"input":{"source":"\xed\xa0\x80"}}'
            path.write_bytes(raw)
            run = subprocess.run([sys.executable, str(ROOT / "compare_runtime.py"), str(path), str(path)],
                                 capture_output=True, text=True, check=False)
            self.assertEqual(run.returncode, 2)
            result = json.loads(run.stdout)
            self.assertEqual(result["status"], "incomparable")
            self.assertTrue(result["reasons"][0].startswith("cannot load record:"))
            self.assertEqual(path.read_bytes(), raw)

    def test_lossless_pending_and_uncompared_metadata_keep_existing_scope(self):
        ref, engine = pair(value={"type": "String", "value": "\ufffd"})
        ref["capture"]["method"] += "\ud800"  # Opaque metadata is outside the String value check.
        self.assertEqual(compare(ref, engine)["status"], "matched")
        ref["capture"]["status"] = "pending"
        ref["observation"] = {"outcome": None, "effects_observed": None}
        self.assertIn("reference: observation is pending", compare(ref, engine)["reasons"])

    def test_shared_canonical_json_golden_vectors(self):
        vectors = load(ROOT / "runtime-canonical-vectors.json")
        for vector in vectors:
            with self.subTest(vector=vector["name"]):
                encoded = canonical(vector["value"])
                self.assertEqual(encoded.decode("ascii"), vector["canonical"])
                self.assertEqual(hashlib.sha256(encoded).hexdigest(),
                                 hashlib.sha256(vector["canonical"].encode("ascii")).hexdigest())

    def test_exact_typed_value_and_type_difference(self):
        ref, engine = pair(value={"type": "Long", "value": 7})
        self.assertEqual(compare(ref, engine)["status"], "matched")
        engine["observation"]["value"] = {"type": "String", "value": "7"}
        self.assertEqual(compare(ref, engine)["differences"], ["return.type", "return.value"])

    def test_boolean_returns_accept_empty_arguments_and_preserve_json_type(self):
        for value in (True, False):
            with self.subTest(value=value):
                ref, engine = pair(value={"type": "Boolean", "value": value})
                for item in (ref, engine):
                    item["input"]["arguments"] = []
                    item["input_sha256"] = hashlib.sha256(canonical(item["input"])).hexdigest()
                self.assertEqual(compare(ref, engine)["status"], "matched")

    def test_boolean_false_differs_from_long_zero(self):
        ref, engine = pair(value={"type": "Boolean", "value": False})
        for item in (ref, engine):
            item["input"]["arguments"] = []
            item["input_sha256"] = hashlib.sha256(canonical(item["input"])).hexdigest()
        engine["observation"]["value"] = {"type": "Long", "value": 0}
        self.assertEqual(compare(ref, engine)["differences"], ["return.type", "return.value"])

    def test_boolean_rejects_number_and_string_impostors(self):
        for value in (0, 1, "false", "true"):
            with self.subTest(value=value):
                ref, _ = pair(value={"type": "Boolean", "value": value})
                with self.assertRaisesRegex(ValueError, "Boolean value"):
                    validate(ref)

    def test_boolean_arguments_remain_outside_the_typed_entry_profile(self):
        ref, _ = pair()
        ref["input"]["arguments"] = [{"type": "Boolean", "value": True}]
        ref["input_sha256"] = hashlib.sha256(canonical(ref["input"])).hexdigest()
        with self.assertRaisesRegex(ValueError, "unsupported type 'Boolean'"):
            validate(ref)

    def test_guest_error_number_is_compared(self):
        ref, engine = pair("guest_error", error={"number": 6, "code": "overflow"})
        self.assertEqual(compare(ref, engine)["status"], "matched")
        engine["observation"]["error"]["number"] = 9
        self.assertEqual(compare(ref, engine)["differences"], ["error.number"])

    def test_optional_engine_source_span_does_not_change_guest_error_comparison(self):
        ref, engine = pair("guest_error", error={"number": 13, "code": "type_mismatch"})
        engine["observation"]["error"]["source_span"] = {"start_byte": 42, "end_byte": 53}
        self.assertEqual(compare(ref, engine)["status"], "matched")

    def test_missing_outcomes_are_incomparable_even_when_both_missing(self):
        ref, engine = pair()
        ref["observation"] = {"outcome": None, "effects_observed": []}
        engine["observation"] = {"outcome": None, "effects_observed": []}
        result = compare(ref, engine)
        self.assertEqual(result["status"], "incomparable")
        self.assertIn("runtime outcome is missing", result["reasons"])

    def test_missing_effects_do_not_equal_known_empty_effects(self):
        ref, engine = pair("guest_error", error={"number": 9})
        ref["observation"]["effects_observed"] = None
        engine["observation"]["effects_observed"] = None
        result = compare(ref, engine)
        self.assertEqual(result["status"], "different")
        self.assertIn("effects.reference.missing", result["differences"])
        engine["observation"]["effects_observed"] = []
        result = compare(ref, engine)
        self.assertEqual(result["status"], "different")
        self.assertIn("effects.reference.missing", result["differences"])

    def test_unsupported_and_infrastructure_failure_stay_distinct(self):
        ref, engine = pair("unsupported")
        ref["observation"]["reason"] = engine["observation"]["reason"] = "synthetic unsupported"
        self.assertEqual(compare(ref, engine)["status"], "unsupported")
        engine["observation"] = {"outcome": "infrastructure_failure", "reason": "synthetic host failure"}
        self.assertEqual(compare(ref, engine)["status"], "infrastructure_failure")

    def test_synthetic_and_unverified_provenance_are_incomparable(self):
        ref, engine = pair(value={"type": "Long", "value": 7})
        ref["capture"]["origin"] = "synthetic"
        self.assertIn("synthetic", " ".join(compare(ref, engine)["reasons"]))
        ref["capture"]["origin"] = "reference"
        ref["capture"]["environment"]["excel_build"] = None
        self.assertIn("unverified", " ".join(compare(ref, engine)["reasons"]))
        ref["capture"]["environment"]["excel_build"] = "SYNTHETIC"
        ref["capture"]["origin"] = "specification"
        self.assertIn("origin", " ".join(compare(ref, engine)["reasons"]))

    def test_effect_observation_missing_or_different_is_visible(self):
        ref, engine = pair(value={"type": "Long", "value": 7})
        expected = {"name": "counter", "value": {"type": "Long", "value": 2}}
        for item in (ref, engine):
            item["input"]["effects_declared"] = [expected]
            item["input_sha256"] = hashlib.sha256(canonical(item["input"])).hexdigest()
            item["observation"]["effects_observed"] = [expected]
        self.assertEqual(compare(ref, engine)["status"], "matched")
        engine["observation"].pop("effects_observed")
        self.assertIn("effects.candidate.missing", compare(ref, engine)["differences"])
        engine["observation"]["effects_observed"] = [{"name": "counter", "value": {"type": "Long", "value": 3}}]
        self.assertIn("effects.candidate.value", compare(ref, engine)["differences"])

    def test_source_hash_input_hash_and_case_id_are_hard_gates(self):
        for key in ("source_sha256",):
            ref, engine = pair(value={"type": "Long", "value": 7})
            engine["input"][key] = "0" * 64
            self.assertIn("source SHA-256 mismatch", " ".join(compare(ref, engine)["reasons"]))
        ref, engine = pair(value={"type": "Long", "value": 7})
        engine["input"]["entry"] = "Other"
        self.assertIn("input SHA-256 mismatch", " ".join(compare(ref, engine)["reasons"]))
        ref, engine = pair(value={"type": "Long", "value": 7})
        engine["case_id"] = "other-case"
        self.assertIn("different case_id", compare(ref, engine)["reasons"])

    def test_each_runtime_input_component_is_hash_bound(self):
        for component in ("source", "entry", "arguments", "effects_declared"):
            ref, candidate = pair(value={"type": "Long", "value": 7})
            if component == "source":
                candidate["input"][component] += "' changed\n"
                candidate["input"]["source_sha256"] = hashlib.sha256(
                    candidate["input"][component].encode("utf-8")).hexdigest()
            elif component == "entry":
                candidate["input"][component] = "Other"
            elif component == "arguments":
                candidate["input"][component][0]["value"] = 8
            else:
                candidate["input"][component] = [{"name": "counter",
                                                   "value": {"type": "Long", "value": 1}}]
            candidate["input_sha256"] = hashlib.sha256(canonical(candidate["input"])).hexdigest()
            result = compare(ref, candidate)
            self.assertEqual(result["status"], "incomparable", component)
            self.assertIn("different input_sha256", result["reasons"], component)

    def test_example_and_cli_are_explicitly_synthetic(self):
        example = ROOT / "examples" / "runtime-synthetic.json"
        validate(load(example))
        with tempfile.TemporaryDirectory() as directory:
            ref_path, candidate_path = Path(directory) / "ref.json", Path(directory) / "candidate.json"
            ref, engine = pair(value={"type": "Long", "value": 7})
            ref["capture"]["origin"] = "synthetic"
            ref_path.write_text(json.dumps(ref), encoding="utf-8")
            candidate_path.write_text(json.dumps(engine), encoding="utf-8")
            run = subprocess.run([sys.executable, str(ROOT / "compare_runtime.py"),
                                  str(ref_path), str(candidate_path)], capture_output=True,
                                 text=True, check=False)
            self.assertEqual(run.returncode, 2)
            self.assertEqual(json.loads(run.stdout)["status"], "incomparable")


if __name__ == "__main__":
    unittest.main()
