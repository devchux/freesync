package database

import (
	"context"
	"database/sql"

	"github.com/devchux/freesync/internal/database/mysql/mysqlsql"
	"github.com/devchux/freesync/internal/database/postgres/pgsql"
	"github.com/devchux/freesync/internal/database/sqlite/dbsql"
)

type ManagedWriteSession = dbsql.ManagedWriteSession
type ManagedWriteBlock = dbsql.ManagedWriteBlock

func (q ManagedQueries) CreateManagedWriteSession(ctx context.Context, arg dbsql.CreateManagedWriteSessionParams) error {
	switch q.dialect {
	case PostgreSQL:
		return pgsql.New(q.db).CreateManagedWriteSession(ctx, pgsql.CreateManagedWriteSessionParams(arg))
	case MySQL:
		return mysqlsql.New(q.db).CreateManagedWriteSession(ctx, mysqlsql.CreateManagedWriteSessionParams{ID: []byte(arg.ID), Drive: []byte(arg.Drive), Member: []byte(arg.Member), Path: []byte(arg.Path), BaseRevision: []byte(arg.BaseRevision), ExpiresAt: arg.ExpiresAt})
	default:
		return dbsql.New(q.db).CreateManagedWriteSession(ctx, arg)
	}
}

func (q ManagedQueries) AdvanceManagedWriteSession(ctx context.Context, arg dbsql.AdvanceManagedWriteSessionParams) (int64, error) {
	switch q.dialect {
	case PostgreSQL:
		return pgsql.New(q.db).AdvanceManagedWriteSession(ctx, pgsql.AdvanceManagedWriteSessionParams(arg))
	case MySQL:
		return mysqlsql.New(q.db).AdvanceManagedWriteSession(ctx, mysqlsql.AdvanceManagedWriteSessionParams{NewExpiry: arg.NewExpiry, ID: []byte(arg.ID), Drive: []byte(arg.Drive), Member: []byte(arg.Member), ExpectedSequence: arg.ExpectedSequence, Now: arg.Now})
	default:
		return dbsql.New(q.db).AdvanceManagedWriteSession(ctx, arg)
	}
}

func (q ManagedQueries) InsertManagedWriteBlock(ctx context.Context, arg dbsql.InsertManagedWriteBlockParams) error {
	switch q.dialect {
	case PostgreSQL:
		return pgsql.New(q.db).InsertManagedWriteBlock(ctx, pgsql.InsertManagedWriteBlockParams(arg))
	case MySQL:
		return mysqlsql.New(q.db).InsertManagedWriteBlock(ctx, mysqlsql.InsertManagedWriteBlockParams{SessionID: []byte(arg.SessionID), SequenceNumber: arg.SequenceNumber, ByteOffset: arg.ByteOffset, ByteLength: arg.ByteLength, ObjectKey: []byte(arg.ObjectKey)})
	default:
		return dbsql.New(q.db).InsertManagedWriteBlock(ctx, arg)
	}
}

func (q ManagedQueries) DeleteExpiredManagedWriteSession(ctx context.Context, arg dbsql.DeleteExpiredManagedWriteSessionParams) (int64, error) {
	switch q.dialect {
	case PostgreSQL:
		return pgsql.New(q.db).DeleteExpiredManagedWriteSession(ctx, pgsql.DeleteExpiredManagedWriteSessionParams(arg))
	case MySQL:
		return mysqlsql.New(q.db).DeleteExpiredManagedWriteSession(ctx, mysqlsql.DeleteExpiredManagedWriteSessionParams{ID: []byte(arg.ID), Now: arg.Now})
	default:
		return dbsql.New(q.db).DeleteExpiredManagedWriteSession(ctx, arg)
	}
}

func (q ManagedQueries) GetManagedWriteSession(ctx context.Context, arg dbsql.GetManagedWriteSessionParams) (ManagedWriteSession, error) {
	switch q.dialect {
	case PostgreSQL:
		row, err := pgsql.New(q.db).GetManagedWriteSession(ctx, pgsql.GetManagedWriteSessionParams(arg))
		return ManagedWriteSession(row), err
	case MySQL:
		row, err := mysqlsql.New(q.db).GetManagedWriteSession(ctx, mysqlsql.GetManagedWriteSessionParams{ID: []byte(arg.ID), Drive: []byte(arg.Drive), Member: []byte(arg.Member)})
		return ManagedWriteSession{ID: string(row.ID), Drive: string(row.Drive), Member: string(row.Member), Path: string(row.Path), BaseRevision: string(row.BaseRevision), NextSequence: row.NextSequence, ExpiresAt: row.ExpiresAt, PublishedRevision: string(row.PublishedRevision)}, err
	default:
		return dbsql.New(q.db).GetManagedWriteSession(ctx, arg)
	}
}

func (q ManagedQueries) ListManagedWriteBlocks(ctx context.Context, sessionID string) ([]ManagedWriteBlock, error) {
	switch q.dialect {
	case PostgreSQL:
		rows, err := pgsql.New(q.db).ListManagedWriteBlocks(ctx, sessionID)
		return convertManagedRows(rows, err, func(row pgsql.ManagedWriteBlock) ManagedWriteBlock { return ManagedWriteBlock(row) })
	case MySQL:
		rows, err := mysqlsql.New(q.db).ListManagedWriteBlocks(ctx, []byte(sessionID))
		return convertManagedRows(rows, err, func(row mysqlsql.ManagedWriteBlock) ManagedWriteBlock {
			return ManagedWriteBlock{SessionID: string(row.SessionID), SequenceNumber: row.SequenceNumber, ByteOffset: row.ByteOffset, ByteLength: row.ByteLength, ObjectKey: string(row.ObjectKey)}
		})
	default:
		return dbsql.New(q.db).ListManagedWriteBlocks(ctx, sessionID)
	}
}

func (q ManagedQueries) ListExpiredManagedWriteSessions(ctx context.Context, now int64) ([]ManagedWriteSession, error) {
	switch q.dialect {
	case PostgreSQL:
		rows, err := pgsql.New(q.db).ListExpiredManagedWriteSessions(ctx, now)
		return convertManagedRows(rows, err, func(row pgsql.ManagedWriteSession) ManagedWriteSession { return ManagedWriteSession(row) })
	case MySQL:
		rows, err := mysqlsql.New(q.db).ListExpiredManagedWriteSessions(ctx, now)
		return convertManagedRows(rows, err, func(row mysqlsql.ManagedWriteSession) ManagedWriteSession {
			return ManagedWriteSession{ID: string(row.ID), Drive: string(row.Drive), Member: string(row.Member), Path: string(row.Path), BaseRevision: string(row.BaseRevision), NextSequence: row.NextSequence, ExpiresAt: row.ExpiresAt, PublishedRevision: string(row.PublishedRevision)}
		})
	default:
		return dbsql.New(q.db).ListExpiredManagedWriteSessions(ctx, now)
	}
}

// AppendManagedWriteBlock advances the session and records the provider object
// in a single transaction. sql.ErrNoRows indicates a stale or expired session.
func AppendManagedWriteBlock(ctx context.Context, db *sql.DB, dialect string, session dbsql.AdvanceManagedWriteSessionParams, block dbsql.InsertManagedWriteBlockParams) error {
	block.SessionID = session.ID
	block.SequenceNumber = session.ExpectedSequence
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	q := NewManagedQueries(tx, dialect)
	count, err := q.AdvanceManagedWriteSession(ctx, session)
	if err != nil {
		return err
	}
	if count != 1 {
		return sql.ErrNoRows
	}
	if err := q.InsertManagedWriteBlock(ctx, block); err != nil {
		return err
	}
	return tx.Commit()
}

func (q ManagedQueries) MarkManagedWriteSessionPublished(ctx context.Context, id string, sequence int64, revision string) error {
	arg := dbsql.MarkManagedWriteSessionPublishedParams{ID: id, SequenceNumber: sequence, Revision: revision}
	var count int64
	var err error
	switch q.dialect {
	case PostgreSQL:
		count, err = pgsql.New(q.db).MarkManagedWriteSessionPublished(ctx, pgsql.MarkManagedWriteSessionPublishedParams(arg))
	case MySQL:
		count, err = mysqlsql.New(q.db).MarkManagedWriteSessionPublished(ctx, mysqlsql.MarkManagedWriteSessionPublishedParams{
			ID: []byte(id), Revision: []byte(revision), SequenceNumber: sequence,
		})
	default:
		count, err = dbsql.New(q.db).MarkManagedWriteSessionPublished(ctx, arg)
	}
	if err == nil && count != 1 {
		return sql.ErrNoRows
	}
	return err
}
