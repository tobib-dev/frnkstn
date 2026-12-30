package db

import (
	"context"
	"errors"
	"os"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	"github.com/gocql/gocql"
	"github.com/scylladb/gocqlx/v3"
	"github.com/scylladb/gocqlx/v3/migrate"
	"github.com/scylladb/gocqlx/v3/qb"
)

func TestPresenceMigrationWithoutAlter(t *testing.T) {
	address := os.Getenv("FRNKSTN_TEST_SCYLLA")
	if address == "" {
		t.Skip("set FRNKSTN_TEST_SCYLLA to run isolated ScyllaDB migration tests")
	}
	cluster := gocql.NewCluster(address)
	cluster.Authenticator = gocql.PasswordAuthenticator{Username: "cassandra", Password: "cassandra"}
	admin, err := cluster.CreateSession()
	if err != nil {
		t.Fatal(err)
	}
	defer admin.Close()
	for _, completed := range []bool{false, true} {
		t.Run(map[bool]string{false: "failed-027", true: "completed-027"}[completed], func(t *testing.T) {
			name := "presence_test_" + strings.ReplaceAll(gocql.TimeUUID().String(), "-", "")
			role, password := name+"_api", gocql.TimeUUID().String()
			execAdmin := func(statement string) {
				t.Helper()
				if err := admin.Query(statement).Exec(); err != nil {
					t.Fatal(err)
				}
			}
			execAdmin("CREATE KEYSPACE " + name + " WITH replication = {'class': 'SimpleStrategy', 'replication_factor': 1}")
			t.Cleanup(func() { admin.Query("DROP KEYSPACE " + name).Exec() })
			execAdmin("CREATE ROLE " + role + " WITH PASSWORD = '" + password + "' AND LOGIN = true")
			t.Cleanup(func() { admin.Query("DROP ROLE " + role).Exec() })
			execAdmin("CREATE TABLE " + name + ".users (id UUID PRIMARY KEY, github_id BIGINT, " +
				"name TEXT, username TEXT, timezone TEXT, location TEXT)")
			for _, permission := range []string{"CREATE", "SELECT", "MODIFY"} {
				execAdmin("GRANT " + permission + " ON KEYSPACE " + name + " TO " + role)
			}
			apiCluster := gocql.NewCluster(address)
			apiCluster.Keyspace = name
			apiCluster.Authenticator = gocql.PasswordAuthenticator{Username: role, Password: password}
			session, err := gocqlx.WrapSession(apiCluster.CreateSession())
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(session.Close)
			ctx := context.Background()
			if err := session.ContextQuery(ctx, "ALTER TABLE users ADD forbidden TEXT", nil).ExecRelease(); err == nil {
				t.Fatal("test API role unexpectedly has ALTER permission")
			}
			legacy, err := migrationFiles.ReadFile("migrations/027_user_presence.cql")
			if err != nil {
				t.Fatal(err)
			}
			files := fstest.MapFS{"027_user_presence.cql": {Data: legacy}}
			previous := migrate.Callback
			t.Cleanup(func() { migrate.Callback = previous })
			migrate.Callback = func(_ context.Context, _ gocqlx.Session, event migrate.CallbackEvent, _ string) error {
				if !completed && event == migrate.CallComment {
					return errors.New("users.last_seen is missing")
				}
				return nil
			}
			if err := migrate.FromFS(ctx, session, files); (err == nil) != completed {
				t.Fatalf("could not reproduce legacy migration state: %v", err)
			}
			schema, err := migrationFiles.ReadFile("migrations/028_user_presence_table.cql")
			if err != nil {
				t.Fatal(err)
			}
			files["028_user_presence_table.cql"] = &fstest.MapFile{Data: schema}
			migrate.Callback = migrationCallback
			for range 2 {
				if err := migrate.FromFS(ctx, session, files); err != nil {
					t.Fatalf("restricted-role migration/restart failed: %v", err)
				}
			}
			store, userID := DB{Session: &session}, gocql.TimeUUID()
			if seen, err := store.GetUserPresence(ctx, userID); err != nil || !seen.IsZero() {
				t.Fatalf("missing presence was not offline: %v, %v", seen, err)
			}
			seenAt := time.Now().Truncate(time.Millisecond)
			if err := store.TouchUserPresence(ctx, userID, seenAt); err != nil {
				t.Fatal(err)
			}
			if seen, err := store.GetUserPresence(ctx, userID); err != nil || !seen.Equal(seenAt) {
				t.Fatalf("heartbeat did not round trip: %v, %v", seen, err)
			}
			var ttl int
			query := qb.Select("user_presence").Columns("TTL(last_seen)").Where(qb.Eq("user_id")).
				Query(session).BindMap(qb.M{"user_id": userID})
			err = query.Scan(&ttl)
			query.Release()
			if err != nil || ttl <= 0 || ttl > 30 {
				t.Fatalf("heartbeat does not expire within 30 seconds: ttl=%d, error=%v", ttl, err)
			}
			if err := qb.Insert("users").Columns("id", "username").Query(session).
				BindMap(qb.M{"id": userID, "username": "alice"}).ExecRelease(); err != nil {
				t.Fatal(err)
			}
			if user, err := store.GetUserByID(ctx, userID); err != nil || user.Username != "alice" {
				t.Fatalf("profile lookup still requires users.last_seen: %+v, %v", user, err)
			}
		})
	}
}
