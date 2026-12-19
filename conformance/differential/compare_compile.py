"""Offline compile-acceptance comparison; never launches a VBA implementation."""

import argparse
from datetime import datetime
import hashlib
import json
from pathlib import Path
import sys


def require(condition, message):
    if not condition:
        raise ValueError(message)


def text(value):
    return isinstance(value, str) and bool(value.strip())


def sha256(value):
    return text(value) and len(value) == 64 and all(c in "0123456789abcdef" for c in value)


def digest(value):
    """Hash canonical JSON, preserving strings, array order and exact newlines."""
    return hashlib.sha256(json.dumps(
        value, ensure_ascii=True, sort_keys=True, separators=(",", ":"),
        allow_nan=False).encode("ascii")).hexdigest()


def object_keys(value, keys):
    require(isinstance(value, dict) and set(value) == set(keys.split()),
            f"expected object keys: {keys}")


def complete(value):
    """Empty containers mean explicitly none; null/blank means unknown."""
    if value is None or isinstance(value, str) and not value.strip():
        return False
    if isinstance(value, dict):
        return all(complete(v) for v in value.values())
    if isinstance(value, list):
        return all(complete(v) for v in value)
    return True


def validate(record):
    object_keys(record, "schema_version phase case_id feature_ids spec_sha256 input "
                "input_sha256 profile producer capture observation")
    require(type(record["schema_version"]) is int and record["schema_version"] == 1,
            "unsupported schema_version")
    require(record["phase"] == "compile", "only compile observations supported")
    require(text(record["case_id"]), "missing case_id")
    require(isinstance(record["feature_ids"], list) and record["feature_ids"] and
            all(text(v) for v in record["feature_ids"]), "missing feature_ids")
    require(sha256(record["spec_sha256"]), "bad spec hash")
    bundle = record["input"]
    object_keys(bundle, "modules")
    require(isinstance(bundle["modules"], list) and bundle["modules"], "missing modules")
    names = set()
    for module in bundle["modules"]:
        object_keys(module, "name kind source attributes")
        require(text(module["name"]) and module["name"].casefold() not in names,
                "missing or duplicate module name")
        names.add(module["name"].casefold())
        require(module["kind"] in ("standard", "class"), "unsupported module kind")
        require(isinstance(module["source"], str), "source must be exact decoded text")
        require(isinstance(module["attributes"], dict), "attributes must be an object")
    require(record["input_sha256"] == digest(bundle), "input SHA-256 mismatch")
    profile = record["profile"]
    object_keys(profile, "reference_implementation host_version host_build vba_version "
                "bitness os locale code_page conditional_constants references host_state")
    for key in ("reference_implementation", "host_version", "host_build", "vba_version",
                "os", "locale", "code_page"):
        require(profile[key] is None or isinstance(profile[key], str), f"bad profile {key}")
    require(profile["bitness"] is None or type(profile["bitness"]) is int and
            profile["bitness"] in (32, 64), "bad bitness")
    for key in ("conditional_constants", "host_state"):
        require(profile[key] is None or isinstance(profile[key], dict), f"bad profile {key}")
    require(profile["references"] is None or isinstance(profile["references"], list),
            "references must be ordered list or null")
    for reference in profile["references"] or []:
        object_keys(reference, "identity version metadata_sha256")
        require(all(v is None or isinstance(v, str) for v in reference.values()),
                "bad reference metadata")
        require(reference["metadata_sha256"] is None or sha256(reference["metadata_sha256"]),
                "bad reference metadata hash")
    producer = record["producer"]
    object_keys(producer, "implementation version os")
    require(all(text(v) for v in producer.values()), "incomplete producer")
    capture = record["capture"]
    object_keys(capture, "origin status method harness_revision captured_at raw "
                "source_verified controls_passed cleanup_confirmed")
    require(capture["origin"] in ("reference", "engine", "synthetic"), "bad origin")
    require(capture["status"] in ("observed", "pending", "failed"), "bad capture status")
    for key in ("method", "harness_revision", "captured_at", "raw"):
        require(capture[key] is None or isinstance(capture[key], str), f"bad capture {key}")
    if capture["captured_at"] is not None:
        timestamp = capture["captured_at"]
        if timestamp.endswith("Z"):
            timestamp = timestamp[:-1] + "+00:00"
        require(datetime.fromisoformat(timestamp).tzinfo is not None,
                "captured_at must include timezone")
    for key in ("source_verified", "controls_passed", "cleanup_confirmed"):
        require(capture[key] is None or type(capture[key]) is bool, f"bad capture {key}")
    observation = record["observation"]
    object_keys(observation, "outcome diagnostics")
    require(observation["outcome"] in
            ("accepted", "rejected", "unverified", "unsupported", None), "bad outcome")
    require(observation["diagnostics"] is None or
            isinstance(observation["diagnostics"], list), "bad diagnostics")


def load(path):
    def pairs(items):
        result = {}
        for key, value in items:
            require(key not in result, f"duplicate JSON key: {key}")
            result[key] = value
        return result

    def bad_constant(value):
        raise ValueError(f"non-JSON constant: {value}")

    return json.loads(path.read_text(encoding="utf-8"), object_pairs_hook=pairs,
                      parse_constant=bad_constant)


def compare(reference, candidate):
    result = {"status": "incomparable", "scope": "compile-acceptance-only",
              "reasons": [], "excluded": ["diagnostics", "runtime"]}
    for label, record in (("reference", reference), ("candidate", candidate)):
        try:
            validate(record)
        except (ValueError, TypeError, KeyError, OverflowError, RecursionError) as error:
            result["reasons"].append(f"{label}: invalid record: {error}")
    if result["reasons"]:
        return result
    for key in ("case_id", "feature_ids", "spec_sha256", "input_sha256", "profile"):
        if digest(reference[key]) != digest(candidate[key]):
            result["reasons"].append(f"different {key}")
    for label, record, origin in (("reference", reference, "reference"),
                                  ("candidate", candidate, "engine")):
        capture = record["capture"]
        if capture["origin"] != origin:
            result["reasons"].append(f"{label}: requires {origin} origin (synthetic is not evidence)")
        if not complete(record["profile"]) or not all(
                complete(m["attributes"]) for m in record["input"]["modules"]):
            result["reasons"].append(f"{label}: incomplete input/profile")
        if capture["status"] != "observed" or not all(text(capture[k]) for k in
                ("method", "harness_revision", "captured_at", "raw")):
            result["reasons"].append(f"{label}: capture unavailable/incomplete")
        if capture["source_verified"] is not True:
            result["reasons"].append(f"{label}: source identity not verified")
        if label == "reference":
            if (capture["controls_passed"] is not True or
                    capture["cleanup_confirmed"] is not True):
                result["reasons"].append("reference: controls/cleanup not confirmed")
            if record["producer"]["implementation"] != record["profile"]["reference_implementation"]:
                result["reasons"].append("reference: producer/profile implementation differs")
        if record["observation"]["outcome"] not in ("accepted", "rejected"):
            result["reasons"].append(f"{label}: no definitive compile outcome")
    if not result["reasons"]:
        result["status"] = ("matched" if reference["observation"]["outcome"] ==
                            candidate["observation"]["outcome"] else "different")
    return result


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("reference", type=Path)
    parser.add_argument("candidate", type=Path)
    args = parser.parse_args()
    try:
        result = compare(load(args.reference), load(args.candidate))
    except (OSError, ValueError, RecursionError) as error:
        result = {"status": "incomparable", "scope": "compile-acceptance-only",
                  "reasons": [f"cannot load record: {error}"],
                  "excluded": ["diagnostics", "runtime"]}
    print(json.dumps(result, ensure_ascii=True, sort_keys=True))
    return {"matched": 0, "different": 1, "incomparable": 2}[result["status"]]


if __name__ == "__main__":
    sys.exit(main())
