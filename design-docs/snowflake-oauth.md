# Snowflake browser login (`snowflake-oauth`)

Shipped in v1.21.0. As built; where the live service differed from its
documentation, this records what the service did.

## Why

A PAT is a long-lived bearer token in the keychain. Most people reach Snowflake
through company single sign-on, and a login they already have is a better thing
to hold than a token someone had to mint, scope and remember to rotate.

## What it is

A credential *kind*. A `snowflake-oauth` credential stores an account and an
optional role, and no secret:

```bash
agent-sql credential add sf-me --kind snowflake-oauth --account myorg-myaccount [--role R] [--write]
agent-sql credential login sf-me     # a person, once
agent-sql connection add sf --driver snowflake --account myorg-myaccount --credential sf-me
```

`credential login` runs OAuth authorization code + PKCE against Snowflake's
built-in client for local applications (`SNOWFLAKE$LOCAL_APPLICATION`). It is a
public client: `client_id=LOCAL_APPLICATION` in the request body, no secret.
Nothing is registered in Snowflake or in the identity provider. Single sign-on
happens on Snowflake's own login page, so whatever the account federates with
(Okta, Entra, JumpCloud, …) works without this tool knowing about it.

External OAuth (tokens minted by the identity provider itself) was considered
and left out: it needs a security integration, an audience, a user-mapping
claim and role scopes configured per account, and the built-in client covers
the same people with none of that.

## Where things live

| Package | Holds |
|---|---|
| `lib-agent-oauth-client` | The protocol only: PKCE, loopback listener, code exchange, refresh under a lock, session store. Knows nothing about Snowflake. |
| `internal/credential` | The kind, its validation, the Snowflake endpoints, client id and scopes, `Login`/`Logout`, the keychain-only session, the account binding. |
| `internal/cli/credential` | `add --kind`, `login`, `logout`, the `list` row. |
| `internal/resolve` | Which driver and account a login may be paired with (`checkLoginPairing`), at `connection add`/`update` and at connect. |
| `internal/driver/snowflake` | `Auth{Token func, Type}`: a token function asked on every request. `Origin` validates the account. |

## Rules that hold it together

- **The session is keychain or nothing.** A refresh token is never written to
  the plaintext fallback. With no keychain, login is refused and the error
  says to use a PAT. Sessions live under their own keychain service,
  `app.paulie.agent-sql.session`, keyed by credential name.
- **A login is bound to its account**, three times over: when a connection is
  added or updated, when it connects, and against the stored session (its
  issuer and token endpoint must be that account's). Re-adding or removing the
  credential deletes the session.
- **A query never opens a browser.** No session, or one that can no longer be
  refreshed, is `fixable_by: human` with the hint
  `agent-sql credential login <name>`. A failure to reach Snowflake while
  refreshing is `fixable_by: retry`, not "log in again".
- **The driver asks for a token per request**, polls of an async statement
  included, because an access token lasts ten minutes. A token error is
  returned as is and not retried.
- **The account is validated before any URL is built from it**
  (`snowflake.Origin`), for PAT connections too: it becomes a hostname.
- **An unknown stored kind is refused**, not read as a password with nothing in
  it.

## What the live service does

Found by running against a real account; pinned by tests and code comments.

- **Redirect URI.** Only `http://127.0.0.1:<port>` is accepted, with any port.
  A path (`/callback`) is a "redirect uri mismatch", and so is `localhost`.
  Snowflake's documentation suggests a path is allowed.
- **Issuer.** The login redirect carries `iss`, and it is the account origin
  plus `/oauth`, not the bare origin. The library refuses a redirect whose
  issuer is not the configured one, so the provider is configured with that.
- **Endpoints.** `/oauth/authorize` and `/oauth/token-request` on
  `https://<account>.snowflakecomputing.com`. There is no discovery document,
  so they are written out and the session records its token endpoint.
- **Scopes.** `refresh_token` (without it there is no refresh token, and the
  login would last ten minutes; such a login is refused) and, with `--role`,
  `session:role:<ROLE>`.
- **Requests** carry `Authorization: Bearer <token>` and
  `X-Snowflake-Authorization-Token-Type: OAUTH`.
- **Session size.** The stored session is over 2 KB, which is what exposed the
  macOS keychain truncation fixed in `lib-agent-keyring` v0.2.2.
- **Not every account has the built-in client yet.** One without it shows an
  error page instead of a login.

## Not done

- Revoking the refresh token at Snowflake on `credential logout`; logout
  forgets the session locally.
- External OAuth and key-pair auth.
- A test of the `credential login` command's own receipt; the login logic
  beneath it is tested against a mock provider.
