package prepare

import "testing"

func TestMigrationAdvisory(t *testing.T) {
	for path, want := range map[string]bool{
		"app/migrations/001.go": true,
		"db/migrate/002.rb":     true,
		"schema.SQL":            true,
		"sql.go":                false,
		"migrations.md":         false,
	} {
		if migration.MatchString(path) != want {
			t.Error(path)
		}
	}
}
