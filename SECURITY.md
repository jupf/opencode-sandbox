# Reporting vulnerabilities

Please do not report them in a public issue or pull request, but privately through GitHub: [Report a vulnerability](https://github.com/jupf/opencode-sandbox/security/advisories/new) (tab "Security" → "Report a vulnerability").

## What counts as a vulnerability

- A way around a guarantee from [Guarantees](docs/security/guarantees.md#guarantees), for example: access to files outside the project folder, network access past the allowlist, the approval dialog or the LLM gateway, the key of the LLM server in the sandbox, code of the agent running on the host without the user doing anything.
- What is listed there under [Non-guarantees](docs/security/guarantees.md#non-guarantees) is not a vulnerability.
  Improvements to it are welcome as a normal issue.
- Please report vulnerabilities in OpenCode, Docker, Squid and other programs in the image to the project in question.
  They belong here if it is `ocbox` that makes them exploitable.

## What to include in the report

- output of `ocbox version`, operating system, Docker version
- the steps to reproduce it and what happens
- no keys, tokens or internal addresses, neither in logs nor in screenshots

You can write in English or German.

## Supported versions

Fixes are made for the latest [release](https://github.com/jupf/opencode-sandbox/releases) and for `main`, not for older versions.
There are no fixed response times.
