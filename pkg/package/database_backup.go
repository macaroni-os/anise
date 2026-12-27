/*
Copyright © 2019-2026 Macaroni OS Linux
See AUTHORS and LICENSE for the license details and contributors.
*/

package pkg

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"time"

	fileHelper "github.com/macaroni-os/anise/pkg/helpers/file"

	"github.com/pkg/errors"
	"go.etcd.io/bbolt"
)

const (
	backupTimeFormat = "20060102-150405"
)

// Only the files with this name are handled by the retention.
var backupFileRegex = regexp.MustCompile(`^anise-[0-9]{8}-[0-9]{6}\.db$`)

// Backup creates a consistent copy of the database under the
// specified directory and returns the path of the created file.
func (db *BoltDatabase) Backup(dir string) (string, error) {
	// NOTE: The open creates the database if it doesn't exist.
	if !fileHelper.Exists(db.Path) {
		return "", fmt.Errorf("database %s not found", db.Path)
	}

	bolt, err := db.open()
	if err != nil {
		return "", errors.Wrap(err, "Error opening boltdb "+db.Path)
	}

	err = os.MkdirAll(dir, 0755)
	if err != nil {
		return "", errors.Wrap(err, "Error on create directory "+dir)
	}

	// Using UTC to have the names always sorted by time.
	target := filepath.Join(dir, fmt.Sprintf("anise-%s.db",
		time.Now().UTC().Format(backupTimeFormat)))
	if fileHelper.Exists(target) {
		return "", fmt.Errorf("backup %s already present", target)
	}

	// Write a temporary file to avoid partial backups on errors.
	tmpfile, err := os.CreateTemp(dir, ".anise-backup-*")
	if err != nil {
		return "", errors.Wrap(err, "Error on create temporary file")
	}
	defer os.Remove(tmpfile.Name())
	defer tmpfile.Close()

	err = bolt.Bolt.View(func(tx *bbolt.Tx) error {
		_, err := tx.WriteTo(tmpfile)
		return err
	})
	if err != nil {
		return "", errors.Wrap(err, "Error on write backup")
	}

	if err = tmpfile.Sync(); err != nil {
		return "", errors.Wrap(err, "Error on sync backup")
	}
	if err = tmpfile.Close(); err != nil {
		return "", errors.Wrap(err, "Error on close backup")
	}

	if err = os.Rename(tmpfile.Name(), target); err != nil {
		return "", errors.Wrap(err, "Error on rename backup")
	}

	return target, nil
}

// PurgeBackups maintains only the last backups of the specified
// directory and returns the list of the removed files.
// With a retention equal to zero nothing is removed.
func PurgeBackups(dir string, retention int) ([]string, error) {
	ans := []string{}

	if retention < 0 {
		return ans, errors.New("Invalid retention value")
	}
	if retention == 0 {
		return ans, nil
	}

	entries, err := os.ReadDir(dir)
	if err != nil {
		return ans, errors.Wrap(err, "Error on read directory "+dir)
	}

	backups := []string{}
	for _, e := range entries {
		if e.Type().IsRegular() && backupFileRegex.MatchString(e.Name()) {
			backups = append(backups, e.Name())
		}
	}
	sort.Strings(backups)

	for len(backups) > retention {
		f := filepath.Join(dir, backups[0])
		if err := os.Remove(f); err != nil {
			return ans, errors.Wrap(err, "Error on remove backup "+f)
		}
		ans = append(ans, f)
		backups = backups[1:]
	}

	return ans, nil
}
