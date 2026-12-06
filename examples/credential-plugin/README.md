# Get-only credential plugin demo

This standalone Go example simulates login when the cache is missing or near expiry, persists a fake token, and returns it on stdout. The second call returns the cached token. It does not call a model or contact an OAuth provider.

From the repository root:

```sh
go build -o /tmp/jagent-model-auth ./examples/credential-plugin/main.go
demo_state="$(mktemp -d)/token.json"
printf '%s\n' '{"version":1}' | /tmp/jagent-model-auth get --state "$demo_state" --timeout 5m
printf '%s\n' '{"version":1}' | /tmp/jagent-model-auth get --state "$demo_state" --timeout 5m
```

The first call prints a simulated login notice on stderr; both calls print the same credential JSON on stdout. `--timeout 0` adds no *plugin-side* deadline. Change `--login-delay` to simulate a longer login. Concurrent demo processes can each simulate a login when the cache is empty. A plugin that shares a refresh token across processes should coordinate that refresh in its own store. The cache is for fake values only; a real plugin should replace the simulation and use its own secret store. Do not run the example binary with real credentials.

[Harness configuration and protocol](../../server/README.md#model-credential-plugin)
