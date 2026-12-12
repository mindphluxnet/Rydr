package store

import (
	"context"
	"database/sql"
	"path/filepath"
	"testing"
)

func TestBackupTwice(t *testing.T) {
	ctx := context.Background()
	st, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	out := filepath.Join(t.TempDir(), "backup.db")
	for i, v := range []string{"first", "second"} {
		if err := st.SetSetting(ctx, "test", v); err != nil {
			t.Fatal(err)
		}
		if err := st.Backup(ctx, out); err != nil {
			t.Fatalf("backup %d: %v", i+1, err)
		}
	}
	db, err := sql.Open("sqlite", out)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	var got string
	if err := db.QueryRow("SELECT value FROM settings WHERE key = 'test'").Scan(&got); err != nil || got != "second" {
		t.Fatalf("backup holds %q (%v), want the second state", got, err)
	}
}
