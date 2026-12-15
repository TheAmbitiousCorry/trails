package store_test

import (
	"database/sql"
	"strings"
	"testing"

	"github.com/TheAmbitiousCorry/trails/internal/store"
)

func schemaOf(t *testing.T, db *sql.DB) string {
	t.Helper()
	rows, err := db.Query(`SELECT type, name, COALESCE(sql, '') FROM sqlite_master ORDER BY type, name`)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var b strings.Builder
	for rows.Next() {
		var typ, name, q string
		if err := rows.Scan(&typ, &name, &q); err != nil {
			t.Fatal(err)
		}
		b.WriteString(typ + " " + name + " " + q + "\n")
	}
	return b.String()
}

func maxVersion(t *testing.T, db *sql.DB) int {
	t.Helper()
	var v int
	if err := db.QueryRow(`SELECT MAX(version) FROM schema_version`).Scan(&v); err != nil {
		t.Fatal(err)
	}
	return v
}

// Schema 11 exists so that a 0.9 program, which knows 10, refuses a database this version has opened. It changes nothing else, so taking its row out gives 0.9 back exactly the schema it knows.
func TestSchema11RaisesTheVersionAndChangesNothingElse(t *testing.T) {
	home, repo := t.TempDir(), t.TempDir()
	st, err := store.Open(home, repo)
	if err != nil {
		t.Fatal(err)
	}
	if v, _ := store.LatestSchema(); v != 11 {
		t.Fatalf("latest schema = %d, want 11", v)
	}
	if v := maxVersion(t, st.DB); v != 11 {
		t.Fatalf("an opened database is at schema %d, want 11", v)
	}
	at11 := schemaOf(t, st.DB)
	var settings int
	st.DB.QueryRow(`SELECT COUNT(*) FROM settings`).Scan(&settings)

	// The way back for a project that never moved: take the row out and the database is the schema 10 a 0.9 program opens.
	if _, err := st.DB.Exec(`DELETE FROM schema_version WHERE version = 11`); err != nil {
		t.Fatal(err)
	}
	if v := maxVersion(t, st.DB); v != 10 {
		t.Fatalf("after the way back the database is at %d, want 10", v)
	}
	if got := schemaOf(t, st.DB); got != at11 {
		t.Fatalf("schema 11 changed a table or index:\nat 11:\n%s\nat 10:\n%s", at11, got)
	}
	st.Close()

	st, err = store.Open(home, repo)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	if v := maxVersion(t, st.DB); v != 11 {
		t.Fatalf("reopening did not raise it again: %d", v)
	}
	var after int
	st.DB.QueryRow(`SELECT COUNT(*) FROM settings`).Scan(&after)
	if after != settings || schemaOf(t, st.DB) != at11 {
		t.Fatal("raising the version again changed data or schema")
	}
}
