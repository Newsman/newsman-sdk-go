# Security policy

## Reporting a vulnerability

Please do not open a public issue for a security problem. Report it privately by email to
[info@newsman.com](mailto:info@newsman.com), with the steps to reproduce it and the version of
the package.

## Supported versions

Fixes are made on the latest released version.

## What the SDK does to protect an account

- The API token is sent only in the `Authorization` header, only over https (plain http is
  accepted for a loopback address, for tests), and never to another host: redirects are not
  followed.
- The token is kept out of `fmt` output (`%v`, `%+v`, `%#v`), of `log/slog` records and of the
  error messages of the SDK. Parameters and answers are never logged.
- The SDK has no dependencies: only Go's standard library.

## What stays with you

- Keep the API key out of source control and out of command lines that other users of the
  machine can see.
- NewsMAN's webhook calls carry no signature the SDK could verify: use a secret in the webhook
  URL.
- Give an AI agent a key and a set of operations no wider than its job.
