package managed

import (
	"fmt"
	"path/filepath"
	"testing"

	"github.com/devchux/freesync/internal/database"
)

func TestDirectoryPageSkipsDescendantsAndResumes(t *testing.T) {
	ctx := t.Context()
	db, err := database.Open(ctx, database.Config{Type: database.SQLite, Address: filepath.Join(t.TempDir(), "managed.sqlite")})
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	server := Server{DB: db, DatabaseType: database.SQLite}
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()
	if _, err := tx.ExecContext(ctx, "INSERT INTO managed_drives (id) VALUES ('drive')"); err != nil {
		t.Fatal(err)
	}
	q := database.NewManagedQueries(tx, database.SQLite)
	for i := range 300 {
		for _, key := range []string{fmt.Sprintf("a/sub/%03d", i), fmt.Sprintf("b%03d", i)} {
			if err := q.InsertManagedFile(ctx, "drive", key, key, 1, 0); err != nil {
				t.Fatal(err)
			}
		}
	}
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}
	first, err := server.directoryPage(ctx, "drive", "", "")
	if err != nil {
		t.Fatal(err)
	}
	if len(first.Objects) != 256 || first.Objects[0].Key != "a/" || first.Next != "b254" {
		t.Fatalf("first page has %d entries and cursor %q", len(first.Objects), first.Next)
	}
	second, err := server.directoryPage(ctx, "drive", "", first.Next)
	if err != nil {
		t.Fatal(err)
	}
	if len(second.Objects) != 45 || second.Objects[0].Key != "b255" || second.Next != "" {
		t.Fatalf("second page has %d entries and cursor %q", len(second.Objects), second.Next)
	}
}
