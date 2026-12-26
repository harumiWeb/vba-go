#!/usr/bin/env python3
"""Compare saved typed runtime observations; synthetic records are never evidence."""

import argparse
import hashlib
import json
from pathlib import Path
import sys
from datetime import datetime

REFERENCE_ENVIRONMENT_FIELDS = (
    "windows_version", "excel_version", "excel_build", "vba_version", "bitness", "locale",
)


def fail(message):
    raise ValueError(message)


def canonical(value):
    return json.dumps(value, ensure_ascii=True, sort_keys=True, separators=(",", ":"),
                      allow_nan=False).encode("ascii")


def sha256(data):
    return hashlib.sha256(data).hexdigest()


def pairs(items):
    result = {}
    for key, value in items:
        if key in result:
            fail(f"duplicate JSON key: {key}")
        result[key] = value
    return result


def load(path):
    def bad_constant(value):
        fail(f"non-JSON constant: {value}")
    return json.loads(Path(path).read_text(encoding="utf-8"), object_pairs_hook=pairs,
                      parse_constant=bad_constant)


def utf8_bytes(text, label):
    try:
        return text.encode("utf-8")
    except UnicodeEncodeError:
        fail(f"{label} cannot be represented losslessly as UTF-8")


def typed(value, label, allow_boolean=False):
    if not isinstance(value, dict) or set(value) != {"type", "value"}:
        fail(f"{label} must have exactly type and value")
    kind, item = value["type"], value["value"]
    if kind == "Long":
        if type(item) is not int or not -(2**31) <= item < 2**31:
            fail(f"{label} Long must be a signed 32-bit integer")
    elif kind == "Boolean":
        if not allow_boolean:
            fail(f"{label} has unsupported type {kind!r}")
        if type(item) is not bool:
            fail(f"{label} Boolean value must be true or false")
    elif kind == "String":
        if not isinstance(item, str):
            fail(f"{label} String value must be text")
        utf8_bytes(item, f"{label} String value")
    else:
        fail(f"{label} has unsupported type {kind!r}")


def validate(record):
    if (not isinstance(record, dict) or type(record.get("schema_version")) is not int or
            record["schema_version"] != 1 or record.get("phase") != "runtime"):
        fail("unsupported runtime schema")
    for key in ("case_id", "input", "input_sha256", "capture", "observation"):
        if key not in record:
            fail(f"missing {key}")
    if not isinstance(record["case_id"], str) or not record["case_id"].strip():
        fail("missing case_id")
    input_record = record["input"]
    if not isinstance(input_record, dict):
        fail("input must be an object")
    required = {"source", "source_sha256", "entry", "arguments", "effects_declared"}
    if set(input_record) != required:
        fail("input must contain source, source_sha256, entry, arguments, effects_declared")
    if not isinstance(input_record["source"], str) or not isinstance(input_record["entry"], str) or not input_record["entry"]:
        fail("source and entry are required")
    source_hash = sha256(utf8_bytes(input_record["source"], "source"))
    if input_record["source_sha256"] != source_hash:
        fail("source SHA-256 mismatch")
    utf8_bytes(input_record["entry"], "entry")
    if record["input_sha256"] != sha256(canonical(input_record)):
        fail("input SHA-256 mismatch")
    args = input_record["arguments"]
    if not isinstance(args, list):
        fail("arguments must be an array")
    for index, arg in enumerate(args):
        typed(arg, f"argument {index}")
    effects = input_record["effects_declared"]
    if not isinstance(effects, list):
        fail("effects_declared must be an array")
    for effect in effects:
        if not isinstance(effect, dict) or set(effect) != {"name", "value"} or not effect["name"]:
            fail("declared effects require name and typed value")
        if isinstance(effect["name"], str):
            utf8_bytes(effect["name"], "declared effect name")
        typed(effect["value"], "declared effect value")
    capture = record["capture"]
    if not isinstance(capture, dict) or capture.get("origin") not in ("reference", "engine", "synthetic"):
        fail("invalid capture origin")
    if capture.get("status") not in ("observed", "pending", "failed"):
        fail("invalid capture status")
    timestamp = capture.get("captured_at")
    if timestamp is not None:
        try:
            parsed = datetime.fromisoformat(timestamp.replace("Z", "+00:00"))
            if parsed.tzinfo is None:
                fail("captured_at must include a timezone")
        except (AttributeError, ValueError):
            fail("captured_at must be an ISO timestamp")
    observation = record["observation"]
    if not isinstance(observation, dict) or observation.get("outcome") not in (
            "return", "guest_error", "unsupported", "infrastructure_failure", None):
        fail("invalid observation outcome")
    outcome = observation["outcome"]
    if outcome == "return":
        typed(observation.get("value"), "return value", allow_boolean=True)
        if "error" in observation:
            fail("return observation cannot contain error")
    elif outcome == "guest_error":
        error = observation.get("error")
        if not isinstance(error, dict) or type(error.get("number")) is not int or error["number"] <= 0:
            fail("guest_error requires a positive VBA error number")
    elif outcome in ("unsupported", "infrastructure_failure"):
        if not isinstance(observation.get("reason"), str) or not observation["reason"]:
            fail(f"{outcome} requires reason")
    if "effects_observed" in observation and observation["effects_observed"] is not None:
        observed = observation["effects_observed"]
        if not isinstance(observed, list):
            fail("effects_observed must be an array or null")
        for effect in observed:
            if not isinstance(effect, dict) or set(effect) != {"name", "value"}:
                fail("observed effects require name and typed value")
            if isinstance(effect["name"], str):
                utf8_bytes(effect["name"], "observed effect name")
            typed(effect["value"], "observed effect value")


def compare(reference, candidate):
    result = {"status": "incomparable", "scope": "typed-runtime-result-and-declared-effects",
              "differences": [], "reasons": []}
    try:
        validate(reference)
        validate(candidate)
    except (ValueError, TypeError, KeyError) as error:
        result["reasons"].append(f"invalid record: {error}")
        return result
    for key in ("case_id", "input_sha256"):
        if reference[key] != candidate[key]:
            result["reasons"].append(f"different {key}")
    if reference["input"]["source_sha256"] != candidate["input"]["source_sha256"]:
        result["reasons"].append("different source_sha256")
    if result["reasons"]:
        return result
    for label, record, origin in (("reference", reference, "reference"),
                                  ("candidate", candidate, "engine")):
        capture = record["capture"]
        if capture["origin"] == "synthetic":
            result["reasons"].append(f"{label}: synthetic data is excluded from compatibility comparisons")
        elif capture["origin"] != origin:
            result["reasons"].append(f"{label}: requires {origin} origin")
        if capture["status"] != "observed":
            result["reasons"].append(f"{label}: observation is {capture['status']}")
        if not capture.get("method") or not capture.get("harness_revision") or not capture.get("captured_at"):
            result["reasons"].append(f"{label}: provenance incomplete")
        if label == "reference" and capture.get("source_verified") is not True:
            result["reasons"].append("reference: source identity unverified")
        environment = capture.get("environment")
        required_environment = (REFERENCE_ENVIRONMENT_FIELDS if label == "reference"
                                else ("os", "go"))
        if (not isinstance(environment, dict) or not all(
                key in environment and environment[key] is not None and environment[key] != ""
                for key in required_environment)):
            result["reasons"].append(f"{label}: environment provenance missing or unverified")
        elif label == "reference" and (type(environment["bitness"]) is not int or
                                        environment["bitness"] not in (32, 64)):
            result["reasons"].append("reference: environment bitness is invalid")
        if capture.get("source_verified") is not True:
            result["reasons"].append(f"{label}: source identity unverified")
    if result["reasons"]:
        return result
    left, right = reference["observation"], candidate["observation"]
    if left["outcome"] is None or right["outcome"] is None:
        result["reasons"].append("runtime outcome is missing")
        return result
    if left["outcome"] == "infrastructure_failure" or right["outcome"] == "infrastructure_failure":
        result["status"] = "infrastructure_failure"
        return result
    if left["outcome"] == "unsupported" or right["outcome"] == "unsupported":
        result["status"] = "unsupported"
        return result
    if left["outcome"] != right["outcome"]:
        result["differences"].append("outcome")
    elif left["outcome"] == "return":
        if left["value"]["type"] != right["value"]["type"]:
            result["differences"].append("return.type")
        if type(left["value"]["value"]) is not type(right["value"]["value"]) or left["value"]["value"] != right["value"]["value"]:
            result["differences"].append("return.value")
    elif left["outcome"] == "guest_error" and left["error"]["number"] != right["error"]["number"]:
        result["differences"].append("error.number")
    for label, observation in (("reference", left), ("candidate", right)):
        effects = observation.get("effects_observed")
        if effects is None:
            result["differences"].append(f"effects.{label}.missing")
        else:
            declared = reference["input"]["effects_declared"]
            expected = [{"name": item["name"], "value": item["value"]} for item in declared]
            actual = [{"name": item["name"], "value": item["value"]} for item in effects]
            if actual != expected:
                result["differences"].append(f"effects.{label}.value")
    result["status"] = "different" if result["differences"] else "matched"
    return result


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("reference", type=Path)
    parser.add_argument("candidate", type=Path)
    args = parser.parse_args()
    try:
        result = compare(load(args.reference), load(args.candidate))
    except (OSError, ValueError, RecursionError) as error:
        result = {"status": "incomparable", "scope": "typed-runtime-result-and-declared-effects",
                  "differences": [], "reasons": [f"cannot load record: {error}"]}
    print(json.dumps(result, ensure_ascii=True, sort_keys=True))
    return {"matched": 0, "different": 1, "incomparable": 2,
            "unsupported": 3, "infrastructure_failure": 4}[result["status"]]


if __name__ == "__main__":
    sys.exit(main())
