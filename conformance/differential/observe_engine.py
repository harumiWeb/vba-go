"""Private CheckProject -> saved v1 adapter; never captures Microsoft VBA."""

import argparse
from datetime import datetime, timezone
import hashlib
import json
from pathlib import Path
import subprocess

from compare_compile import digest, load, require, validate

REPO = Path(__file__).resolve().parents[2]
FIXTURES = REPO / "conformance/fixtures/compile-single-module"
PROFILE_KEYS = ("reference_implementation host_version host_build vba_version "
                "bitness os locale code_page conditional_constants references host_state").split()


def observe(case, project, probe):
    """Inspect one exact abstract bundle once, without applying fixture assumptions."""
    require(case["input_sha256"] == digest(case["input"]), "case input hash mismatch")
    inventory = load(REPO / "conformance/spec/inventory.json")
    require(case["spec_sha256"] == inventory["specification"]["artifact_sha256"],
            "specification pin mismatch")
    require(set(case["feature_ids"]) <= {f["id"] for f in inventory["features"]},
            "unknown feature ID")
    request = {"project": project, "modules": case["input"]["modules"]}
    execution = subprocess.run([str(probe)], input=json.dumps(request, ensure_ascii=True),
                               encoding="utf-8", capture_output=True, check=True, timeout=30)
    observed = json.loads(execution.stdout)
    # This adapter accepts only its private CheckProject probe. ADR-0004's
    # body envelope (or any CLI envelope) is a different proposition/contract.
    require(isinstance(observed, dict) and not
            {"schema_version", "scope", "body_result", "project_result"}.intersection(observed),
            "expected private CheckProject probe; scoped CLI envelopes cannot be saved as v1")
    # Digest comparison preserves Boolean/numeric distinctions and exact sources.
    require(digest(observed["applied_input"]) == digest(request),
            "probe did not inspect the requested input")
    require(observed["outcome"] in ("rejected", "unverified"),
            "probe cannot establish whole-project acceptance")
    # Identify the running adapter source, not a possibly stale probe source file.
    # The probe identifies its actual executable independently by its byte hash.
    harness = hashlib.sha256(Path(__file__).read_bytes()).hexdigest()
    raw = {
        "probe_observation": observed,
        "probe_stderr": execution.stderr,
        "applied_conditions": {
            "project_name_origin": "explicit logical input, not imported VB_Name",
            "module_names_origin": "explicit logical input, not imported VB_Name",
            "attributes_known_empty": [m["attributes"] == {} for m in request["modules"]],
            "reference_names": None, "reference_metadata": None,
            "environment_conditional_constants": None, "host_metadata": None,
            "target_profile_applied": False,
        },
        "fixture_preconditions_not_asserted": case.get("preconditions"),
        "scope": "limited static inspection; no execution; no Microsoft VBA capture",
    }
    record = {
        "schema_version": 1, "phase": "compile", "case_id": case["case_id"],
        "feature_ids": case["feature_ids"], "spec_sha256": case["spec_sha256"],
        "input": case["input"], "input_sha256": digest(case["input"]),
        # No collector or formal target profile is available. Engine OS is below.
        "profile": dict.fromkeys(PROFILE_KEYS),
        "producer": {"implementation": "vba-go", "version": "binary-sha256:" + observed["binary_sha256"],
                     "os": observed["os"]},
        "capture": {"origin": "engine", "status": "observed",
                    "method": "internal compileobserve: NewProject + CheckProject once; structured diagnostics",
                    "harness_revision": "source-sha256:" + harness,
                    "captured_at": datetime.now(timezone.utc).isoformat(),
                    "raw": json.dumps(raw, ensure_ascii=True, sort_keys=True, allow_nan=False),
                    # The probe echoed precisely the input used for NewProject.
                    "source_verified": True, "controls_passed": None, "cleanup_confirmed": None},
        "observation": {"outcome": observed["outcome"], "diagnostics": observed["diagnostics"]},
    }
    validate(record)
    return record


def fixture_case(case_id):
    manifest = load(FIXTURES / "cases.json")
    case = next(c for c in manifest["cases"] if c["case_id"] == case_id)
    require((FIXTURES / case["source_path"]).read_bytes() ==
            case["input"]["modules"][0]["source"].encode("utf-8"), "fixture source differs")
    return dict(case, spec_sha256=manifest["spec_sha256"])


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--probe", required=True, type=Path)
    parser.add_argument("--case-id", required=True)
    parser.add_argument("--project", required=True)
    parser.add_argument("--output", required=True, type=Path)
    args = parser.parse_args()
    record = observe(fixture_case(args.case_id), args.project, args.probe.resolve())
    args.output.write_text(json.dumps(record, ensure_ascii=True, indent=2) + "\n", encoding="utf-8")


if __name__ == "__main__":
    main()
