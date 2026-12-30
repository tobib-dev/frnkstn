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

## Docker

Build the API and TUI as separate images. The default target is `api`.
BuildKit needs a GitHub `.netrc` file with read access to the private proto repo:

```text
machine github.com
login x-access-token
password YOUR_GITHUB_TOKEN
```

Store that file outside the repository as `~/.netrc-frnkstn-build` with permissions
`0600`, then build. Keeping build credentials out of `~/.netrc` lets Git use your
normal GitHub credentials when pushing:

```sh
docker build --secret id=netrc,src="$HOME/.netrc-frnkstn-build" --target api -t frnkstn-api .
docker build --secret id=netrc,src="$HOME/.netrc-frnkstn-build" --target tui -t frnkstn-tui .
```

Credentials are mounted only during the build. Local `.env` files, SSH keys,
logs, and `go.work` are excluded from the build context. The images use the
published proto version in `go.mod` and run as a non-root user.

To rebuild an image, push its `latest` tag to Docker Hub, and ask Railway to
pull and deploy it, run:

```sh
./scripts/deploy-image.sh yourname/frnkstn-api PROJECT_ID ENVIRONMENT_ID SERVICE_ID
```

The default Docker target is `api`; pass `tui` as the fifth argument for the SSH
image. Docker and the Railway CLI must already be authenticated, and `jq` must
be installed. The Railway CLI must support `api` and `redeploy --from-source`.
Configure the selected Railway service to use that same Docker Hub image's
`latest` tag beforehand, including registry credentials for private images.
The script verifies the image source and project before building and never
changes the service's source configuration or local Railway link.

Build credentials default to `~/.netrc-frnkstn-build`; set `NETRC_FILE` to use a
different file. Builds target `linux/amd64` and use the existing Dockerfile and
BuildKit secret. Publish and pin shared protobuf changes first: Docker builds
use `GOWORK=off` and cannot use unpublished changes in the sibling workspace.
The script stops on errors and prints the command to inspect deployment status;
a deployment request does not mean the application is healthy yet.
Test the script without building, pushing, or deploying with
`python3 scripts/test_deploy_image.py`.

For local development on Linux, use host networking to reach services running on
your host. Start ScyllaDB and RabbitMQ first, then supply runtime configuration
through your `.env` file:

```sh
docker run --rm --network host --env-file .env \
  -e LOGFILE=/app/logs/api.log -v frnkstn-logs:/app/logs frnkstn-api
docker run --rm --network host --env-file .env \
  -v frnkstn-host-keys:/app/tui/.ssh frnkstn-tui
```

The default API and TUI ports are `50051` and `2222`; `API_PORT` and `TUI_PORT`
in `.env` override them. Set `API_ADDRESS` on the TUI to the API's full `host:port`
address. For example, with `API_PORT=8084`, use `API_ADDRESS=localhost:8084`
locally or `API_ADDRESS=frnkstn-api.railway.internal:8084` on Railway. Use the
actual private hostname and listening port of your API service. The TUI Docker
image defaults to `API_ADDRESS=localhost:50051`; running from source requires
`API_ADDRESS` in `.env` or the process environment.

The API also needs `SIGNING_KEY` (at least 32 bytes), `DB_PORT`, `DB_USER`, `DB_PASSWORD`,
and `RABBITMQ_BROKER_URI`. Set `LOGS_TOKEN` to enable adapter access and
`GITHUB_CLIENT_ID` for SSH sign-in. The TUI image includes an empty parent
`.env` file for its startup loader; actual values come from `--env-file`.

### Remembering SSH devices

Set the same `SSH_DEVICE_SECRET` (a random secret of at least 32 bytes) on the
API and TUI services to enable remembered devices. Keep it separate from
`SIGNING_KEY`. Without it, GitHub sign-in continues to work on each connection.
The API and TUI exchange credentials over plaintext gRPC, so keep that connection
on a trusted private network or behind a TLS proxy.

Connect with an SSH key, for example:

```sh
ssh -i ~/.ssh/id_ed25519 -p 2222 user@your-host
```

New accounts choose a timezone (for example, `America/Chicago`) and a location
during sign-up. Existing users can set or change both fields on the Profile page.
Message times use the saved timezone; accounts without one show UTC until updated.
Migration `026_user_timezones.cql` adds the profile columns. It must already be
applied and recorded by the migration runner before starting the API with a role
that lacks `ALTER`. Adding the columns manually alone does not record migration
completion.

Direct-message headers show the friend's username, online status, and profile
location. The existing notification poll updates the authenticated user's
`user_presence` row every five seconds. Rows expire after 30 seconds without
a heartbeat, including after a disconnect or sign-out. Status and location
refresh while a conversation is open.

Presence uses a separate table and does not require `users.last_seen` or
`ALTER` permission on `users`. Migration `027` retains its original callback
and checksum; the callback now creates `user_presence` if it is missing.
Migration `028_user_presence_table.cql` also creates the table for installations
where `027` is already marked complete. Both paths are safe to retry. The API
role needs `CREATE` on the keyspace and `SELECT`/`MODIFY` on `user_presence`,
as well as its existing migration bookkeeping permissions. No migration-history
reset or manual `ALTER TABLE` is needed for this fix. Older `users.last_seen`
columns can remain unused. Keep recorded migration files unchanged.

The restricted-role migration regression can be run against local ScyllaDB with
`FRNKSTN_TEST_SCYLLA=127.0.0.1 go test ./api/internal/db -run TestPresenceMigrationWithoutAlter`.
It uses the local default administrator account to create and remove isolated
test keyspaces and API roles; it does not modify the application's keyspace.

The friend location and presence fields are included in the published
`frnkstn-proto` version pinned in `go.mod`.

The first connection requires GitHub OAuth. Once it succeeds, the API stores the
verified key's SHA-256 fingerprint and account ID in ScyllaDB. Later connections
with that key sign in automatically, including after server restarts or session
refresh-token expiry. Clients without a key can use keyboard-interactive SSH
authentication to reach the GitHub sign-in screen.

**Exit**, `q`, Ctrl+C, and dropped connections keep the device association.
**Sign out** revokes the current key and ends the session; reconnecting then
requires GitHub OAuth again. A key already associated with a different account
cannot be reassigned until its owner signs out. Use separate private keys on
shared machines when users need separate accounts.

Migration `024_ssh_devices.cql` runs with the existing startup migrations. To
revoke a lost device administratively, delete its fingerprint from
`frnkstn.ssh_devices` using CQL. Revocation blocks future key sign-ins and token
renewals; already-issued access tokens can remain valid for up to 15 minutes.
