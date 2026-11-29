package updater

import (
	"os"
	"path/filepath"
	"testing"
)

func TestCleanupLooksBesideTheAppOnlyAfterAnInterruptedUpdate(t *testing.T) {
	cache, apps := t.TempDir(), t.TempDir()
	record := filepath.Join(cache, "staging")
	previous := stagingRecord
	stagingRecord = func() string { return record }
	t.Cleanup(func() { stagingRecord = previous })

	leftover := filepath.Join(apps, ".faro-update-1")
	if err := os.Mkdir(leftover, 0o700); err != nil {
		t.Fatal(err)
	}
	cleanupInstallation()
	if _, err := os.Stat(leftover); err != nil {
		t.Fatal("cleanup touched the app's folder without a staging record")
	}

	if err := os.WriteFile(record, []byte(apps), 0o600); err != nil {
		t.Fatal(err)
	}
	// The only copy of a bundle that is now missing must survive.
	backup := filepath.Join(apps, ".faro-update-2")
	if err := os.MkdirAll(filepath.Join(backup, "previous.app"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(backup, stagingTargetFile), []byte(filepath.Join(apps, "Faro.app")), 0o600); err != nil {
		t.Fatal(err)
	}
	cleanupInstallation()
	if _, err := os.Stat(leftover); !os.IsNotExist(err) {
		t.Fatal("an interrupted update's staging directory was not removed")
	}
	if _, err := os.Stat(backup); err != nil {
		t.Fatal("the only copy of a missing bundle was removed")
	}
	if _, err := os.Stat(record); err != nil {
		t.Fatal("the staging record was removed while a backup is kept")
	}

	if err := os.MkdirAll(filepath.Join(apps, "Faro.app"), 0o700); err != nil {
		t.Fatal(err)
	}
	cleanupInstallation()
	if _, err := os.Stat(backup); !os.IsNotExist(err) {
		t.Fatal("a backup of a bundle that is back in place was kept")
	}
	if _, err := os.Stat(record); !os.IsNotExist(err) {
		t.Fatal("the staging record outlived the cleanup")
	}
}
