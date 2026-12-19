"""Offline preflight for provenance required by the saved runtime comparator."""

if __package__:
    from .compare_runtime import REFERENCE_ENVIRONMENT_FIELDS
else:  # Support unittest discovery with the differential directory on sys.path.
    from compare_runtime import REFERENCE_ENVIRONMENT_FIELDS


def assess_runtime_readiness(provenance, capture_session_id):
    """Return whether one session has all required reference runtime provenance.

    ``provenance`` is the environment/harness metadata collected for the active
    capture session. Session IDs correlate the metadata to that capture; values
    are never inferred or filled in.
    """
    reasons = []
    if not isinstance(provenance, dict):
        provenance = {}
        reasons.append("provenance must be an object")

    provenance_session_id = provenance.get("session_id")
    if not isinstance(capture_session_id, str) or not capture_session_id.strip():
        reasons.append("capture session_id is missing")
    if not isinstance(provenance_session_id, str) or not provenance_session_id.strip():
        reasons.append("provenance session_id is missing")
    elif isinstance(capture_session_id, str) and capture_session_id.strip() and (
            provenance_session_id != capture_session_id):
        reasons.append("provenance belongs to a different session")

    environment = provenance.get("environment")
    if not isinstance(environment, dict):
        reasons.append("environment provenance is missing")
        environment = {}
    for key in REFERENCE_ENVIRONMENT_FIELDS:
        if key not in environment or environment[key] is None:
            reasons.append(f"environment.{key} is missing")
        elif key == "bitness":
            if type(environment[key]) is not int or environment[key] not in (32, 64):
                reasons.append("environment.bitness must be 32 or 64")
        elif not isinstance(environment[key], str):
            reasons.append(f"environment.{key} must be a nonempty string")
        elif not environment[key].strip():
            reasons.append(f"environment.{key} is missing")

    method = provenance.get("method")
    if not isinstance(method, str) or not method.strip():
        reasons.append("method is missing")
    harness_revision = provenance.get("harness_revision")
    if not isinstance(harness_revision, str) or not harness_revision.strip():
        reasons.append("harness_revision is missing")

    return {"status": "ready" if not reasons else "incomplete", "reasons": reasons}
