"""Validate the prototype inventory without dependencies or network access."""

import argparse
import hashlib
import json
from pathlib import Path
import re
import sys
import xml.etree.ElementTree as ET
import zipfile


def require(condition, message):
    if not condition:
        raise ValueError(message)


def validate(path, source_docx=None):
    data = json.loads(path.read_text(encoding="utf-8"))
    require(data["schema_version"] == 1, "unsupported schema version")
    spec = data["specification"]
    require((spec["id"], spec["revision"], spec["published"]) ==
            ("MS-VBAL", "3.0", "2026-08-18"), "unexpected specification pin")
    require(re.fullmatch(r"[a-f0-9]{64}", spec["artifact_sha256"]), "invalid pin hash")
    statuses = {"planned", "partial", "implemented", "verified", "out-of-scope"}
    require(set(data["allowed_statuses"]) == statuses, "unexpected status vocabulary")
    sections = data["sections"]
    for number, section in sections.items():
        require(re.fullmatch(r"\d+(?:\.\d+)*", number), f"bad section {number}")
        require(section["title"] and section["page"] > 0, f"bad section {number}")
    features = data["features"]
    ids = [feature["id"] for feature in features]
    require(len(ids) == len(set(ids)), "duplicate feature ID")
    require(all(re.fullmatch(r"[a-z][a-z0-9.-]*", id) for id in ids), "bad feature ID")
    items = data["m1_items"]
    item_ids = [item["id"] for item in items]
    require(len(items) == 13 and set(item_ids) ==
            {f"M1-{i:02d}" for i in range(1, 14)}, "M1 item coverage must be 13/13")
    repo = Path(__file__).resolve().parents[2]

    def existing_file(relative):
        target = (repo / relative).resolve()
        return target.is_relative_to(repo) and target.is_file()

    for feature in features:
        id = feature["id"]
        status = feature["status"]
        require(status in statuses, f"unknown status: {id}")
        require(feature["phase"] in {"compile", "runtime", "engineering", "product"},
                f"unknown phase: {id}")
        require(feature["basis"] in {"normative", "context-only", "not-specified"},
                f"unknown basis: {id}")
        require(feature["scope"] and feature["conditions"], f"missing scope/conditions: {id}")
        refs = feature["sections"]
        require(len(refs) == len(set(refs)) and set(refs) <= sections.keys(),
                f"duplicate or unknown section: {id}")
        require(set(feature["m1_items"]) <= set(item_ids), f"unknown M1 item: {id}")
        if feature["basis"] == "normative":
            require(refs, f"normative feature needs a section: {id}")
        else:
            require(feature.get("rationale"), f"non-normative feature needs rationale: {id}")
        if status == "out-of-scope":
            require(feature.get("rationale"), f"excluded feature needs rationale: {id}")
        if status == "partial":
            require(feature.get("remaining_work"), f"partial requires remaining work: {id}")
        internal = feature["internal_evidence"]
        reference = feature["reference_evidence"]
        for record in internal + reference:
            for key in ("case_ids", "profile", "commit", "command", "record_path", "result"):
                require(record.get(key), f"missing evidence {key}: {id}")
            require(isinstance(record["case_ids"], list), f"case_ids must be a list: {id}")
            require(record["result"] in {"pass", "fail", "pending"}, f"bad evidence result: {id}")
            require(existing_file(record["record_path"]), f"missing evidence file: {id}")
        for record in reference:
            for key in ("host", "host_version", "vba_version", "bitness", "os", "locale",
                        "captured_at", "source_sha256", "observation"):
                require(record.get(key), f"missing reference {key}: {id}")
            require("conditional_constants" in record, f"missing conditional constants: {id}")
            require(record["observation"] in {"compile", "execution", "both"},
                    f"bad reference observation: {id}")
            require(re.fullmatch(r"[a-f0-9]{64}", record["source_sha256"]), f"bad source hash: {id}")
        if status in {"partial", "implemented", "verified"}:
            require(feature["implementation"] and
                    all(existing_file(p) for p in feature["implementation"]),
                    f"status requires implementation paths: {id}")
        if status in {"implemented", "verified"}:
            require(internal and all(r["result"] == "pass" for r in internal),
                    f"status requires passing internal evidence: {id}")
        if status == "verified":
            require(feature["phase"] not in {"engineering", "product"},
                    f"VBA cannot verify implementation-specific API: {id}")
            require(reference and all(r["result"] == "pass" for r in reference),
                    f"verified requires passing reference evidence: {id}")
            for evidence in internal:
                for case in evidence["case_ids"]:
                    require(any(r["profile"] == evidence["profile"] and case in r["case_ids"]
                                and r["observation"] in
                                ({"compile", "both"} if feature["phase"] == "compile" else
                                 {"execution", "both"}) for r in reference),
                            f"reference case/profile/phase mismatch: {id}/{case}")
    for item in items:
        expected = {f["id"] for f in features if item["id"] in f["m1_items"]}
        require(item["title"] and expected and set(item["feature_ids"]) == expected and
                len(item["feature_ids"]) == len(expected), f"broken M1 mapping: {item['id']}")
    if source_docx:
        raw = source_docx.read_bytes()
        require(len(raw) == spec["artifact_bytes"] and
                hashlib.sha256(raw).hexdigest() == spec["artifact_sha256"],
                "DOCX size/hash mismatch; do not silently refresh pin")
        with zipfile.ZipFile(source_docx) as archive:
            document = ET.fromstring(archive.read("word/document.xml"))
        ns = {"w": "http://schemas.openxmlformats.org/wordprocessingml/2006/main"}
        paragraphs = ["".join(p.itertext()) for p in document.findall(".//w:p", ns)]
        toc = {}
        for paragraph in paragraphs:
            match = re.search(r"(\d+(?:\.\d+)*)([^\d].*?) PAGEREF .*? \\h (\d+)$", paragraph)
            if match:
                toc[match[1]] = {"title": match[2], "page": int(match[3])}
        for number, section in sections.items():
            require(toc.get(number) == section, f"DOCX section mismatch: {number}")
    counts = {s: sum(f["status"] == s for f in features) for s in sorted(statuses)}
    print(f"OK: {len(features)} features, {len(sections)} sections, M1 13/13; {counts}")
    if source_docx:
        print("OK: official DOCX size/SHA-256 and all referenced TOC entries match")


if __name__ == "__main__":
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--inventory", type=Path, default=Path(__file__).with_name("inventory.json"))
    parser.add_argument("--source-docx", type=Path)
    args = parser.parse_args()
    try:
        validate(args.inventory, args.source_docx)
    except (ValueError, KeyError, TypeError, OSError, zipfile.BadZipFile, ET.ParseError) as error:
        print(f"ERROR: {error}", file=sys.stderr)
        sys.exit(1)
