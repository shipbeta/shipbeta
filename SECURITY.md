# Security

## Report a problem

Please don't open a public issue. Use [**Report a vulnerability**](https://github.com/shipbeta/shipbeta/security/advisories/new) on GitHub, which only the maintainers can see. Include the version, what an attacker needs, and the steps to reproduce it.

You'll get an answer within a week. Once a fix is released, we publish an advisory and credit you if you'd like.

## Supported versions

Only the latest release gets security fixes.

## What ShipBeta protects

- **Share links are secrets.** Anyone who has an open link can use it, so add a password, a limit or a tester group for builds that matter.
- **Uploads are untrusted.** They're read in a separate process with a memory limit and without access to the server's secrets.
- **Organizations are separate.** Every query is limited to one organization, and tests try every endpoint from another one.
- **Passwords and tokens** are stored only as hashes.

## What it can't protect

- Someone with a build file can pass it on. ShipBeta doesn't encrypt or watermark apps.
- A download that was started in the last 15 minutes can still finish after its link is turned off.
- Whoever can read the server's `.env` file or database can act as the server.
- `SHIPBETA_ADMIN_TOKEN` has admin rights. Keep it for setup and emergencies, and use API tokens for scripts.
