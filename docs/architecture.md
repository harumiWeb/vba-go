# Implementation boundaries

Source/project -> tree-sitter CST -> Go-owned normalized syntax -> binding ->
bound IR -> bytecode -> stack VM -> explicit host interfaces. Parser lifetimes
and CST nodes do not belong in executable IR/runtime state. The CLI is a thin
adapter over internal implementation packages; no stable embedding API is claimed.

Compile-time metadata and runtime host dispatch are separate. Missing metadata,
parser recovery or unsupported valid constructs are incomplete evidence, not
proof of invalid VBA. A closed static profile can be valid while whole-project
checks remain indeterminate. Execution support is separately assessed, and a
successful internal run is not an independently observed Microsoft result.

The current scope is selected standard-module checks and restricted execution.
Explicit value tags/storage preserve semantic distinctions; guest errors are
separate from policy/cancellation/resource/engine failures. Portable language
semantics do not depend on Excel, COM, Windows or a downstream application.
The public snapshot changes packaging/evidence boundaries, not language semantics,
dependencies, bytecode or runtime values. Complete VBA/Excel compatibility, JIT,
Microsoft P-code, arbitrary COM and host UI are outside the stated scope.
