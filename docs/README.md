# NewsMAN SDK for Go - documentation

## Guide

1. [Getting started](guide/getting-started.md): install, credentials, the first call, answers
2. [Configuration](guide/configuration.md): timeouts, retries, rate limits, logging, your own HTTP client
3. [Errors](guide/errors.md): the errors, `errors.As` and `errors.Is`, what to do with each
4. [Subscribers](guide/subscribers.md): subscribe, confirm, unsubscribe, look up, import, export
5. [Messages](guide/messages.md): transactional email, SMS, WhatsApp
6. [Ecommerce](guide/ecommerce.md): orders, order status, the tracking script
7. [Webhooks](guide/webhooks.md): receive what NewsMAN reports, with `net/http`
8. [OAuth](guide/oauth.md): connect a customer's account without asking for a key
9. [Command line](guide/cli.md): the `newsman` tool
10. [AI agents](guide/ai-agents.md): the MCP server, the agent tools and the notes for agents
11. [Testing your code](guide/testing.md): without the network, with `newsmantest`
12. [Concurrency](guide/concurrency.md): one client for all the goroutines, contexts, cancel
13. [Data work](guide/data-work.md): large imports, exports and CSV downloads, paging, order history, scheduled jobs
14. [Where it runs](guide/go.md): Go versions, the packages, how the API reads, the network, proxies, processes

## Reference

[One page per API namespace](reference/README.md), generated from the API description: every
operation with its call, its parameters, its answer and its errors.

The same text is in the doc comments of the package, on
[pkg.go.dev](https://pkg.go.dev/github.com/Newsman/newsman-sdk-go) and with `go doc`.

The full API documentation is at <https://api.newsman.app/docs/en>.
