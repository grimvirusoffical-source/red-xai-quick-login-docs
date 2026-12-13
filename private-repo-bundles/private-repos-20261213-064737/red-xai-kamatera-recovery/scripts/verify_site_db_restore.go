// This task-specific verifier opens only the isolated restore named below.
// It never opens the live database or prints account/database contents.
package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"redx/engine"
)

func main() {
	root := "/srv/red-xai/backups/db-console-d9da1a3-20261103/restore-check"
	resolved, err := filepath.EvalSymlinks(root)
	if err != nil || resolved != root {
		os.Exit(2)
	}
	dbRoot := root + "/dbs"
	resolved, err = filepath.EvalSymlinks(dbRoot)
	if err != nil || resolved != dbRoot {
		os.Exit(2)
	}
	dirs, err := os.ReadDir(dbRoot)
	if err != nil {
		os.Exit(3)
	}
	count, matched := 0, false
	for _, entry := range dirs {
		if !entry.IsDir() {
			os.Exit(4)
		}
		db, err := engine.OpenDatabase(filepath.Join(root, "dbs", entry.Name()), engine.Config{Durability: "sync"})
		if err != nil {
			os.Exit(5)
		}
		value, readErr := db.Get("access.red-xai.db:Check[ID=1].Name")
		if readErr == nil && value.Str == "website-session-check" {
			matched = true
		}
		if db.Close() != nil {
			os.Exit(6)
		}
		count++
	}
	if count == 0 {
		os.Exit(7)
	}
	json.NewEncoder(os.Stdout).Encode(map[string]any{
		"ok": true, "restoredDatabasesOpened": count,
		"syntheticAccessRecordMatched": matched, "liveDataOpened": false,
	})
}
