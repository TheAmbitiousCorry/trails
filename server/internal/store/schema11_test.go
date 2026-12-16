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

// Schema 11 exists so that a 0.9 program, which knows 10, refuses a database this version has opened. It changes nothing else: a database at 11 holds exactly the tables and settings of one at 10.
func TestSchema11RaisesTheVersionAndChangesNothingElse(t *testing.T) {
	at := func(limit int) (string, int, int) {
		st, err := store.OpenAtSchema(t.TempDir(), t.TempDir(), limit)
		if err != nil {
			t.Fatal(err)
		}
		defer st.Close()
		var settings int
		st.DB.QueryRow(`SELECT COUNT(*) FROM settings`).Scan(&settings)
		return schemaOf(t, st.DB), settings, maxVersion(t, st.DB)
	}
	s10, n10, v10 := at(10)
	s11, n11, v11 := at(11)
	if v10 != 10 || v11 != 11 {
		t.Fatalf("versions %d and %d, want 10 and 11", v10, v11)
	}
	if s10 != s11 || n10 != n11 {
		t.Fatalf("schema 11 changed a table or a setting:\nat 10:\n%s\nat 11:\n%s", s10, s11)
	}
}
