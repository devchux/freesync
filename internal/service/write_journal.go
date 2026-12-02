package service

import (
	"context"
	"database/sql"
	"fmt"

	"github.com/devchux/freesync/internal/database"

	"github.com/devchux/freesync/internal/database/mysql/mysqlsql"
	"github.com/devchux/freesync/internal/database/postgres/pgsql"
	"github.com/devchux/freesync/internal/database/sqlite/dbsql"
	"github.com/devchux/freesync/internal/database/sqlite/legacy/legacydbsql"
)

// WriteJournal stores queue metadata. Its queue ID belongs to the local spool,
// so clients sharing a database cannot replay one another's staged files.
type WriteJournal struct {
	db      *sql.DB
	dialect string
	queueID string
}

type WriteRecord struct {
	ID      string
	Payload string
}

func OpenWriteJournal(ctx context.Context, config database.Config, queueID string) (*WriteJournal, error) {
	db, err := database.Open(ctx, config)
	if err != nil {
		return nil, err
	}
	return &WriteJournal{db: db, dialect: config.Type, queueID: queueID}, nil
}

func (j *WriteJournal) Close() error {
	return j.db.Close()
}

func (j *WriteJournal) List(ctx context.Context) ([]WriteRecord, error) {
	var records []WriteRecord
	switch j.dialect {
	case database.PostgreSQL:
		rows, err := pgsql.New(j.db).ListWriteJobs(ctx, j.queueID)
		if err != nil {
			return nil, err
		}
		for _, row := range rows {
			records = append(records, WriteRecord{ID: row.JobID, Payload: row.Payload})
		}
	case database.MySQL:
		rows, err := mysqlsql.New(j.db).ListWriteJobs(ctx, j.queueID)
		if err != nil {
			return nil, err
		}
		for _, row := range rows {
			records = append(records, WriteRecord{ID: row.JobID, Payload: string(row.Payload)})
		}
	default:
		rows, err := dbsql.New(j.db).ListWriteJobs(ctx, j.queueID)
		if err != nil {
			return nil, err
		}
		for _, row := range rows {
			records = append(records, WriteRecord{ID: row.JobID, Payload: row.Payload})
		}
	}
	return records, nil
}

func (j *WriteJournal) Save(ctx context.Context, record WriteRecord) error {
	return j.save(ctx, j.db, record)
}

// SaveBatch commits dependent path updates as one journal transaction.
func (j *WriteJournal) SaveBatch(ctx context.Context, records []WriteRecord, removeIDs []string) error {
	tx, err := j.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	for _, record := range records {
		if err := j.save(ctx, tx, record); err != nil {
			return err
		}
	}
	for _, id := range removeIDs {
		if err := j.delete(ctx, tx, id); err != nil {
			return err
		}
	}
	return tx.Commit()
}

func (j *WriteJournal) save(ctx context.Context, db dbsql.DBTX, record WriteRecord) error {
	switch j.dialect {
	case database.PostgreSQL:
		return pgsql.New(db).SaveWriteJob(ctx, pgsql.SaveWriteJobParams{
			QueueID: j.queueID,
			JobID:   record.ID,
			Payload: record.Payload,
		})
	case database.MySQL:
		return mysqlsql.New(db).SaveWriteJob(ctx, mysqlsql.SaveWriteJobParams{
			QueueID: j.queueID,
			JobID:   record.ID,
			Payload: []byte(record.Payload),
		})
	default:
		return dbsql.New(db).SaveWriteJob(ctx, dbsql.SaveWriteJobParams{
			QueueID: j.queueID,
			JobID:   record.ID,
			Payload: record.Payload,
		})
	}
}

func (j *WriteJournal) Delete(ctx context.Context, id string) error {
	return j.delete(ctx, j.db, id)
}

func (j *WriteJournal) delete(ctx context.Context, db dbsql.DBTX, id string) error {
	switch j.dialect {
	case database.PostgreSQL:
		return pgsql.New(db).DeleteWriteJob(ctx, pgsql.DeleteWriteJobParams{
			QueueID: j.queueID,
			JobID:   id,
		})
	case database.MySQL:
		return mysqlsql.New(db).DeleteWriteJob(ctx, mysqlsql.DeleteWriteJobParams{
			QueueID: j.queueID,
			JobID:   id,
		})
	default:
		return dbsql.New(db).DeleteWriteJob(ctx, dbsql.DeleteWriteJobParams{
			QueueID: j.queueID,
			JobID:   id,
		})
	}
}

// LegacyWriteRecords reads the journal written by the initial writable-mount
// implementation. It is used only when importing an existing local spool.
func LegacyWriteRecords(ctx context.Context, path string) ([]WriteRecord, error) {
	db, err := database.Open(ctx, database.Config{Type: database.SQLite, Address: path})
	if err != nil {
		return nil, err
	}
	defer db.Close()
	queries := legacydbsql.New(db)
	hasLegacyTable, err := queries.HasLegacyWriteJobsTable(ctx)
	if err != nil {
		return nil, fmt.Errorf("inspect previous write journal: %w", err)
	}
	if !hasLegacyTable {
		return nil, nil
	}
	rows, err := queries.ListLegacyWriteJobs(ctx)
	if err != nil {
		return nil, fmt.Errorf("read previous write journal: %w", err)
	}
	var records []WriteRecord
	for _, row := range rows {
		records = append(records, WriteRecord{ID: row.ID, Payload: string(row.Job)})
	}
	return records, nil
}
