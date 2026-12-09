# Security Policy

## Supported Versions

`marchat` is currently at **v1.3.10**.  
All security updates and fixes are applied to the `main` branch.

| Version            | Supported |
|--------------------|-----------|
| v1.3.x (`main`)    | Yes       |
| v1.0.x             | Yes       |
| v0.11.x            | No        |
| v0.10.x            | No        |
| v0.9.x             | No        |
| Earlier versions   | No        |

---

## Reporting a Vulnerability

If you discover a security vulnerability in `marchat`, please do **not** open a public GitHub issue.

Instead, report it privately through one of the following:

- GitHub: [Private Security Advisory](https://github.com/Cod-e-Codes/marchat/security/advisories/new)  
- Email: [cod.e.codes.dev@gmail.com](mailto:cod.e.codes.dev@gmail.com)

> [!IMPORTANT]  
> Your report will only be visible to maintainers and select collaborators until a fix is released.

---

## Disclosure Process

We aim to respond to reports within **2–3 business days**.  
If confirmed:  
1. We'll investigate and prepare a fix in a private branch or fork.  
2. We may coordinate with you on the disclosure timeline.  
3. We'll publish a GitHub Security Advisory and credit contributors (if applicable).

---

## Requesting a CVE

If the issue meets CVE criteria and you want one assigned, let us know in your report.  
GitHub is a CVE Numbering Authority and can issue one after disclosure.

---

## Scope

This policy applies only to the official `marchat` codebase:  
[`https://github.com/Cod-e-Codes/marchat`](https://github.com/Cod-e-Codes/marchat)

It **does not cover**:  
- Misconfigurations in self-hosted deployments  
- Issues caused by modified forks or downstream packaging  
- General UX/UI feedback or feature requests

### Diagnostics output

The `-doctor` / `-doctor-json` commands print masked values for sensitive `MARCHAT_*` variables; avoid sharing raw process environment dumps alongside doctor output. For air-gapped hosts, set `MARCHAT_DOCTOR_NO_NETWORK=1` so doctor does not call the GitHub API.

### Experimental client hooks (local)

Optional **`MARCHAT_CLIENT_HOOK_*`** settings run programs you choose on your machine with **decrypted message content** (receive) or **plaintext before send** (send). That does not break wire encryption, but it **extends trust** to those binaries and anything that can read their output or logs. Treat hook paths like running arbitrary executables. See **[CLIENT_HOOKS.md](CLIENT_HOOKS.md)** for the experimental protocol and env vars.

### Client global E2E key

When the client **auto-generates** a global E2E key, it does **not** print the full base64 key to stdout (only a Key ID). Distribute the key using **`MARCHAT_GLOBAL_E2E_KEY`**, **`keystore.dat`** plus passphrase, or another channel you treat as confidential; do not rely on terminal output for key material.

### Server message identity and client desktop notifications

The server **ignores** client-supplied `sender` on outbound and persisted chat paths; it stamps `sender` from the authenticated WebSocket session (same trust model as `channel` stamping). Clients must not rely on spoofing `sender` on the wire.

When desktop notifications are enabled (**Alt+N** / desktop notify mode), the reference client shows toast text from chat messages. Untrusted wire `sender` and `content` must **not** be interpolated into shell scripts. Windows builds toast XML in Go (`xml.EscapeText`) and passes a fixed PowerShell script via **`-EncodedCommand`**; macOS uses **`strconv.Quote`** for **`osascript -e`** literals. Linux uses **`notify-send`** with argv-separated title and body.

### Indirect Go modules and vulnerability scanners

Dependabot may flag **transitive** dependencies that do not expose reachable vulnerable APIs in marchat. For example, **CVE-2026-26958** ([GHSA-fw7p-63qq-7hpr](https://github.com/advisories/GHSA-fw7p-63qq-7hpr)) affects **`filippo.io/edwards25519`** before **v1.1.1** (`MultiScalarMult` receiver initialization). marchat does not use that API; the advisory notes many consumers (including typical **`github.com/go-sql-driver/mysql`** usage) are unaffected. The transitive module is at **v1.2.0** (via **`github.com/go-sql-driver/mysql`**). For reachability, run **`govulncheck ./...`** against your build.

**`golang.org/x/crypto`:** marchat uses **`chacha20poly1305`** and **`pbkdf2`** only (not **`ssh`** or **`openpgp`**). Default **`govulncheck ./...`** (symbol scan) fails only on **called** findings. **`-show verbose`** is display-only: it prints module-level advisories without changing the exit code. CI runs **`govulncheck ./...`** without verbose. **GO-2026-5932** (unmaintained **openpgp** subpackage; **Fixed in: N/A**) is a transitive, unreachable module-level advisory and is expected as informational only. Older **`govulncheck -show verbose`** output may still list **GO-2026-5005** through **GO-2026-5033** (SSH/agent) while **`golang.org/x/crypto`** is below **v0.52.0**; upgrade to **v0.52.0+** clears those module-level entries. Default **`govulncheck ./...`** reports **no reachable** call paths at current versions.

**`github.com/gorilla/websocket`:** **GO-2026-6278** (weak PRNG for client mask keys) is reachable on **v1.5.3**. marchat pins **`v1.5.4-0.20240701034025-d67f41855da4`** (commit that uses **`crypto/rand`**). There is no later tagged release that includes that fix as of this note.

**Go toolchain:** Build and release with **Go 1.26.12+** (see **`go.mod`**). Older **1.25.x** toolchains may be flagged by **govulncheck** for standard-library issues fixed in newer patches (for example **GO-2026-6218** / **net/url**, **GO-2026-6090** / **crypto/tls**, **GO-2026-6089** / **net/http**, **GO-2026-6088** / **encoding/xml**, **GO-2026-5972** / **encoding/asn1**, **GO-2026-5026** / **net/http** on **1.25.12**; earlier patches include **GO-2026-5856** / **crypto/tls**, **GO-2026-4970** / **os**, **GO-2026-5037** / **crypto/x509**, **GO-2026-5038** / **mime**, **GO-2026-5039** / **net/textproto**, **GO-2026-4870** / **crypto/tls**, **GO-2026-4947** / **crypto/x509**, **GO-2026-4869** / **archive/tar**); use the Go version pinned in **go.mod** and CI. **`github.com/jackc/pgx/v5`** (for example **GO-2026-4771** / **CVE-2026-33815** and **GO-2026-4772** / **CVE-2026-33816**) may still appear under **`govulncheck -show verbose`** for package-level advisories whose entries list **Fixed in: N/A**, even though upstream shipped related protocol hardening in **v5.9.0+**. Like **GO-2026-5932**, those unreachable findings stay informational under default **`govulncheck ./...`** and do not fail CI. Default **`govulncheck ./...`** reports **no reachable** vulnerable call paths in this module at current versions. Container image scanners (for example Docker Scout) often rely on similar metadata and flag **pgx** inside the compiled server binary without assessing reachability.

---

## Questions?

For general bugs, please use:  
- [GitHub Issues](https://github.com/Cod-e-Codes/marchat/issues)

For feature requests or questions, please use:  
- [GitHub Discussions](https://github.com/Cod-e-Codes/marchat/discussions)

Thank you for helping keep `marchat` and its users safe!
