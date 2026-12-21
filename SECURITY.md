# Security policy

## Reporting a vulnerability

Use the repository's **Security → Report a vulnerability** form when private vulnerability reporting is available. If the form is unavailable, email the maintainer at [contact@bootjp.me](mailto:contact@bootjp.me). Keep vulnerability details out of public issues and pull requests while the report is being investigated.

Include the affected version or commit, OS and architecture, Go version, outer runtime and policy, expected isolation behavior, and the observed impact. Use non-sensitive input and remove credentials or private data from any attachments.

## Security scope

The application, its binary, initializers, and registered Go functions are trusted. Workers isolate processing of untrusted input. See the [threat model and platform support](README.md#threat-model) for deployment assumptions and limits.
