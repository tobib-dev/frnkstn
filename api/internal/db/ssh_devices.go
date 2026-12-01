package db

import (
	"context"

	"github.com/gocql/gocql"
	"github.com/scylladb/gocqlx/v3/qb"
	"github.com/scylladb/gocqlx/v3/table"
)

type SSHDeviceStore interface {
	GetSSHDevice(context.Context, string) (gocql.UUID, error)
	RememberSSHDevice(context.Context, string, gocql.UUID) (bool, error)
	RevokeSSHDevice(context.Context, string, gocql.UUID) error
}

var sshDeviceTable = table.New(table.Metadata{
	Name:    "ssh_devices",
	Columns: []string{"fingerprint", "user_id"},
	PartKey: []string{"fingerprint"},
})

func (db *DB) GetSSHDevice(ctx context.Context, key string) (gocql.UUID, error) {
	var device struct {
		UserID gocql.UUID `db:"user_id"`
	}
	err := db.Session.Query(sshDeviceTable.Get("user_id")).WithContext(ctx).
		BindMap(qb.M{"fingerprint": key}).GetRelease(&device)
	return device.UserID, err
}

func (db *DB) RememberSSHDevice(ctx context.Context, key string, user gocql.UUID) (bool, error) {
	var previous struct {
		Fingerprint string
		UserID      gocql.UUID `db:"user_id"`
	}
	applied, err := qb.Insert(sshDeviceTable.Name()).Columns(sshDeviceTable.Metadata().Columns...).Unique().
		Query(*db.Session).WithContext(ctx).
		BindMap(qb.M{"fingerprint": key, "user_id": user}).GetCASRelease(&previous)
	return applied || previous.UserID == user, err
}

func (db *DB) RevokeSSHDevice(ctx context.Context, key string, user gocql.UUID) error {
	_, err := qb.Delete(sshDeviceTable.Name()).Where(qb.Eq("fingerprint")).If(qb.Eq("user_id")).
		Query(*db.Session).WithContext(ctx).
		BindMap(qb.M{"fingerprint": key, "user_id": user}).ExecCASRelease()
	return err
}
