# Security policy

## Supported versions

Security fixes apply to the latest version only.

## Report a vulnerability

Don't open a public issue for a security vulnerability. Instead,
[report it privately on GitHub][report]. In the report, include the following
information:

*   The version that you use.
*   The steps to reproduce the problem.
*   What an attacker can do.

The files of a project can contain text that misleads Claude, so check each action
before you allow it. A harmful action that you allow, or that `-yes` allows, isn't a
vulnerability. The following problems are examples of vulnerabilities:

*   The agent changes a file, runs a command, or reads a file outside the project
    without permission.
*   The question for permission doesn't show what the action does.
*   Text that arrives before a question answers it.

[report]: https://github.com/thirathawat/coding-agent/security/advisories/new
