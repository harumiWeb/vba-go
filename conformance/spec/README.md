# Specification inventory

This inventory pins MS-VBAL Revision 3.0 (2026-08-18), including its dated
artifact SHA-256. The specification binary is not redistributed. Section titles
and links identify the source; independent fixture expectations are not Microsoft
observations. See `inventory.json` for the immutable document identity.

The full feature denominator is retained. Private development evidence mappings
are omitted; non-excluded feature states are conservatively `planned` in this
public evidence ledger. This is an evidence reset, not removal of implementation.
No public feature is promoted by an internal test or synthetic comparison.

Run `python conformance/spec/validate_inventory.py` for structure/reference checks
and `python conformance/fixtures/compile-single-module/validate.py` for source/hash
integrity. Neither command compiles VBA or establishes Microsoft compatibility.
