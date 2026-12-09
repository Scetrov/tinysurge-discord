# Contributing to tinysurge-discord

Use [GitHub Issues](https://github.com/Scetrov/tinysurge-discord/issues) for bug reports, questions, and feature proposals. For suspected security vulnerabilities, follow [SECURITY.md](SECURITY.md) instead of opening a public issue.

## Sending changes

1. Fork the repository and create a focused branch from `main`.
2. Format all Go files with `gofmt -w .`.
3. Add or update automated unit or integration tests for any behaviour change or bug fix. Use local `httptest` loopback fixtures rather than external or production endpoints.
4. Run the local verification suite before opening your pull request:

```sh
gofmt -l .
go vet -mod=readonly ./...
go test -mod=readonly -race -cover ./...
```

5. Open a pull request against `main` explaining what changed, why, and how you verified it. Never commit credentials, tokens, private URLs, or compiled binaries.
