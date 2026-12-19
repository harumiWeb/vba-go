# Security

This experimental source snapshot has no supported release series or security
response SLA. VBA source, metadata and bytecode are untrusted. Run only reviewed,
bounded programs in a disposable OS/process sandbox without credentials, network
access or production files. The CLI compile path has no general resource-budget
controller. VM budgets/cancellation are defense in depth, not a complete sandbox.
This project does not offer arbitrary COM, native calls or an Excel macro host.

Do not place exploit payloads, secrets, personal data or real workbooks in public
issues. For the planned public repository, GitHub private vulnerability reporting
is not yet enabled or verified. Enabling it and confirming that private reports
can actually be submitted is a publication-time configuration gate. This source
package does not provide an available private reporting channel in advance.
Until the maintainer confirms a working private channel, withhold sensitive
details. No private email address or other unverified contact is provided here.
