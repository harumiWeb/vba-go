"""Check specification fixture integrity, not VBA compile acceptance."""

from pathlib import Path
import sys

ROOT = Path(__file__).resolve().parent
REPO = ROOT.parents[2]
sys.path.insert(0, str(REPO / "conformance/differential"))
from compare_compile import digest, load, require


def validate():
    inventory = load(REPO / "conformance/spec/inventory.json")
    manifest = load(ROOT / "cases.json")
    require(manifest["spec_sha256"] == inventory["specification"]["artifact_sha256"],
            "specification pin mismatch")
    features = {f["id"] for f in inventory["features"]}
    sections = inventory["sections"]
    seen = set()
    sources = set()
    for case in manifest["cases"]:
        id = case["case_id"]
        require(id.startswith("m1-single-") and id not in seen, "bad/duplicate case ID")
        seen.add(id)
        require(case["evidence"] == "specified", f"not a specification case: {id}")
        require(case["engine_result"] is None and case["reference_result"] is None,
                f"expectations must not masquerade as observations: {id}")
        for values, allowed in ((case["feature_ids"], features),
                                (case["sections"], sections),
                                (case["preconditions"], manifest["conditions"])):
            require(values and len(values) == len(set(values)) and set(values) <= set(allowed),
                    f"unknown/duplicate/empty references: {id}")
        require(case["specification_expectation"] in ("accept", "reject", None),
                f"unknown private expectation: {id}")
        require(case["rationale"] and case["slice_check"], f"missing reasoning: {id}")
        path = (ROOT / case["source_path"]).resolve()
        require(path.is_relative_to(ROOT / "sources") and path.suffix == ".bas",
                f"source outside fixture directory: {id}")
        sources.add(path)
        bundle = case["input"]
        require(set(bundle) == {"modules"} and len(bundle["modules"]) == 1,
                f"not a single-module bundle: {id}")
        module = bundle["modules"][0]
        require(set(module) == {"name", "kind", "source", "attributes"} and
                module["kind"] == "standard" and module["name"] == "Main" and
                module["attributes"] == {}, f"unexpected abstract module: {id}")
        require(path.read_bytes() == module["source"].encode("utf-8"),
                f"source bytes differ (including line endings): {id}")
        require(case["input_sha256"] == digest(bundle), f"input hash mismatch: {id}")
    require(sources == set((ROOT / "sources").glob("*.bas")), "unlisted source fixture")
    print(f"OK: {len(seen)} specification cases; sources/hashes/feature and section IDs match")
    print("Engine compilation: pending; Microsoft VBA observations: pending (0 records)")


if __name__ == "__main__":
    try:
        validate()
    except (ValueError, KeyError, TypeError, OSError) as error:
        print(f"ERROR: {error}", file=sys.stderr)
        sys.exit(1)
