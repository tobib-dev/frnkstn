package db

import (
	"context"
	"time"

	"github.com/gocql/gocql"
	"github.com/scylladb/gocqlx/v3/qb"
	"github.com/scylladb/gocqlx/v3/table"
)

var userPresenceTable = table.New(table.Metadata{
	Name: "user_presence", Columns: []string{"user_id", "last_seen"}, PartKey: []string{"user_id"},
})

func (db *DB) TouchUserPresence(ctx context.Context, userID gocql.UUID, seenAt time.Time) error {
	return db.Session.Query(userPresenceTable.Insert()).WithContext(ctx).
		BindMap(qb.M{"user_id": userID, "last_seen": seenAt}).ExecRelease()
}

func (db *DB) GetUserPresence(ctx context.Context, userID gocql.UUID) (time.Time, error) {
	var presence struct {
		UserID   gocql.UUID `db:"user_id"`
		LastSeen time.Time  `db:"last_seen"`
	}
	err := db.Session.Query(userPresenceTable.Get()).WithContext(ctx).
		BindMap(qb.M{"user_id": userID}).GetRelease(&presence)
	if err == gocql.ErrNotFound {
		return time.Time{}, nil
	}
	return presence.LastSeen, err
}
