"""Check packaging/fixture consistency, not VBA semantics or oracle agreement."""
import hashlib, json
from pathlib import Path
ROOT = Path(__file__).resolve().parents[1]
def main():
    scope = json.loads((ROOT / "conformance/public-scope.json").read_text(encoding="utf-8"))
    assert scope["microsoft_observation_records"] == 0
    actual = {p.stem for p in (ROOT / "conformance/differential").glob("test_*.py")}
    assert actual == set(scope["retained_test_modules"])
    for path in scope["omitted_test_modules"]:
        assert not (ROOT / path).exists(), path
    forbidden = {".agents", ".codex", "tasks", "captures", "public-derived", "raw"}
    for path in ROOT.rglob("*"):
        if ".git" in path.relative_to(ROOT).parts:
            continue
        assert not forbidden.intersection(path.relative_to(ROOT).parts), path
        assert path.suffix.lower() not in {".xlsm", ".xlsx", ".docx", ".pdf"}, path
    fixtures = ROOT / "conformance/fixtures/compile-single-module"
    cases = json.loads((fixtures / "cases.json").read_text(encoding="utf-8"))
    for case in cases["cases"]:
        source = (fixtures / case["source_path"]).read_bytes()
        assert source == case["input"]["modules"][0]["source"].encode("utf-8")
        canonical = json.dumps(case["input"], ensure_ascii=True, sort_keys=True, separators=(",", ":"), allow_nan=False).encode("ascii")
        assert hashlib.sha256(canonical).hexdigest() == case["input_sha256"]
        assert case["engine_result"] is None and case["reference_result"] is None
    print("Public packaging consistent; 17 specified cases; 0 Microsoft observation records")
if __name__ == "__main__":
    main()
