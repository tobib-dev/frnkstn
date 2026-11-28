# FRNKSTN

Frnkstn is a chat app over ssh built with CharmCLI - wish, with gRPC for API on the backend and CharmCLI - bubble tea on the front-end.

## Shared API models

The schemas and generated Go/gRPC packages live in the separate
[`frnkstn-proto`](https://github.com/tobib-dev/frnkstn-proto) repository.
Both `api/client` and `api/server` import its `sessions/v1` and `users/v1` packages.

This app consumes the published model module at the commit pinned in `go.mod`.
Schemas and generated code are maintained in `frnkstn-proto`; this repository
does not need Buf, protobuf generators, or a local model checkout to build.

### Private repository access

Local development and CI need Git credentials with read access to
`tobib-dev/frnkstn-proto`. For GitHub CLI users, authenticate with `gh auth login`
and configure Git with `gh auth setup-git`. Include the model repository in
`GOPRIVATE` (preserve any other private module patterns you already use):

```sh
export GOPRIVATE=github.com/tobib-dev/frnkstn-proto
go mod download
go build ./...
```

### Updating the models

Edit, generate, validate, and push the models in `frnkstn-proto`. Then, in this
repository, select the published commit or tag:

```sh
go get github.com/tobib-dev/frnkstn-proto@<commit-or-tag>
go mod tidy
go test ./...
```

Commit the updated `go.mod` and `go.sum`. Both client and server use the same
pinned model version and remain separate executables in this app.

### Sign-in and account lookup

The SSH server uses the GitHub access token to fetch `/user`, then sends the
numeric GitHub ID to the API's `GetUserByGHID`. Only `NotFound` opens the username
prompt. `CreateUser` generates a local user ID, and `CreateSession` receives
that ID after the account exists. User lookup and creation are internal RPCs
that trust the GitHub identity supplied by the SSH server.

Apply `api/internal/db/migrations/001_users_by_github_id.cql` to the existing ScyllaDB
keyspace before running this flow. Account creation uses `IF NOT EXISTS` on
GitHub ID so retries keep the same local account. Existing accounts need a
GitHub-ID mapping before they can be recognized by this lookup.

The protobuf additions for this flow are currently in the sibling
`frnkstn-proto` checkout. To develop against both modules, use a local workspace:

```sh
go work init . ../frnkstn-proto
go test ./...
```

If `go.work` already exists, use `go work use . ../frnkstn-proto` instead.
After publishing the protobuf changes, update the module version in `go.mod`
and verify with `GOWORK=off go test ./...` before shipping. The local `go.work`
and `go.work.sum` are ignored by Git.

### Request metrics and log adapter

The API writes one JSON record per completed gRPC call, including streaming
calls and failures. Each record contains `path` (for example,
`/users.v1.UserService/GetUserByGHID`), `method` (`GetUserByGHID`), `status`
(the gRPC status name), and `duration_ms`. The SSH client's request logs use
the same fields. The API's configured `LOGFILE` is the source for the adapter;
Prometheus exposition and scraping belong in the adapter container.

Set `LOGS_TOKEN` to a secret shared with the adapter. The `logs.v1.LogsService`
`GetLogs` RPC requires `authorization: Bearer <LOGS_TOKEN>` metadata and
rejects all requests when the token is unset. Keep this connection on a trusted
private network or use a TLS proxy, since the API currently serves plaintext gRPC.
Only the configured log file is accessible; callers cannot supply a file path.

Call `GetLogs` with offset zero initially, then resume using the last response's
`next_offset`. Each call streams a finite snapshot in chunks up to 64 KiB.
Buffer incomplete JSON lines across chunks and polls before counting requests.
Persist the offset with the adapter's counters to avoid counting records twice
after restarting. An offset beyond the current file size returns `OutOfRange`.
File rotation detection is not provided; reset the adapter's offset when replacing
or truncating the log file. Filter `LogsService` calls in the adapter if collection
traffic should be excluded from application metrics.
