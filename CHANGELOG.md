# Changelog

All notable changes to this module are written here. The format follows
[Keep a Changelog](https://keepachangelog.com/en/1.1.0/) and the versions follow
[Semantic Versioning](https://semver.org/spec/v2.0.0.html); see "Versions" in the
[README](README.md) for what that covers.

## 1.1.0 - 2026-12-15

Follows the current NewsMAN API description (218 operations).

### Added

- `list.getSubscriberTags`: the names of the tags saved for the subscribers of a list. The API
  did not answer it yet when this version came out (see its note in the reference).
- `whatsapp.sendAudio`, `whatsapp.sendDocument`, `whatsapp.sendImage`, `whatsapp.sendSticker`
  and `whatsapp.sendVideo`.
- `webhook.setListWebhook` takes the optional `webhook_whatsapp_url`,
  `webhook_whatsapp_secret` and `webhook_secret` (deprecated by NewsMAN);
  `webhook.getListWebhook` returns them.

### Changed

- `remarketing.saveOrders` and `remarketing.saveOrdersFromXML` now have a rate limit: 30
  calls a minute together. The client-side rate limiter follows it.
- The answers of `integration.getIntegrationMapping` and `integration.getListIntegrationSetup`
  describe the `object` setting type and `metadata`.
- The reference lists the errors NewsMAN added to several operations, such as code 124 for a
  tag name that starts with `tag_`.

## 1.0.0 - 2026-12-12

First version.

### Added

- Client for the NewsMAN API V2 with one method and one params struct for each of the 212
  operations in 17 namespaces, generated from the API description; GET and POST as the API
  documents them. Runs on Go 1.23 and newer; no dependencies.
- A `context.Context` on every call; optional parameters as `newsman.Opt[T]`; answers as
  `newsman.Result`, the raw JSON with exact numbers; `client.Call` and `client.CallCSV` by the
  API names.
- Settings as options: timeout, retries that never repeat an action, waiting on the rate limit,
  a client-side rate limiter that goroutines and clients can share (`MemoryRateLimiter`, and
  `SlidingWindow` for one over a shared store), logging through `log/slog` that never gets the
  token or the parameters, your own `*http.Client` or `Transport`. `client.With()` gives a copy
  of a client with other settings.
- Errors for each kind of failure (`APIError` with its kind and NewsMAN's code,
  `TransportError`, `InvalidResponseError`, `InvalidArgumentError`, `ImportInterruptedError`),
  for `errors.As`, and sentinels for `errors.Is` (`ErrRateLimit` and others).
- Protection of text values that the API would otherwise read as JSON. `time.Time` values are
  accepted as parameters and written as NewsMAN's dates.
- Paging over the paged operations, whatever their style (`client.Paginate`), as an iterator;
  CSV answers of the operations that offer them (`...CSV` methods).
- Helpers: subscriber import in batches from a slice or an iterator (an import that stops
  part-way reports the imports already queued), order synchronisation from an iterator, CSV
  download as rows or to a file.
- Builders: transactional email and mailer (Cc and `ToAndCc`, reply-to with a name,
  attachments, inline images, stored templates, MIME messages sent as they are), remarketing
  order with exact amounts (`json.Number`) and `time.Time` dates. The mailer also tells what
  became of a send (`Status`: sent, viewed, bounced, rejected).
- Package `oauth` for connecting a customer's account; package `webhook` with an
  `http.Handler` and readers for requests, forms and bodies; package `tracking` for the
  remarketing script of server-made pages (`html/template` ready).
- Package `newsmantest`: `MockAPI`, a stand-in for the API for the tests of an application.
- Package `reference`: the texts of every operation as data.
- Command line tool `newsman` (`cmd/newsman`) with profiles, a read-only mode, a dry run and
  confirmation before operations that send or delete; the same commands, options, exit codes
  and profile file as the tools of the PHP, Node.js, Python and Ruby SDKs.
- For AI agents: an MCP server (`newsman mcp`, package `mcp`) with four tools (list, describe,
  read, write) and the same safety settings as the command line tool; the same four tools for
  an agent written in Go (package `agent`); `AGENTS.md` and `llms.txt` for agents that write
  code with the SDK.
- Documentation: a guide (`docs/guide`), a reference page per API namespace (`docs/reference`)
  and runnable examples in the package documentation.
