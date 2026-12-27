/*
Copyright © 2019-2026 Macaroni OS Linux
See AUTHORS and LICENSE for the license details and contributors.
*/

package pkg_test

import (
	"os"
	"path/filepath"

	. "github.com/macaroni-os/anise/pkg/package"
	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
)

var _ = Describe("Database backup", func() {

	var dir string

	BeforeEach(func() {
		dir = GinkgoT().TempDir()
	})

	Context("Backup", func() {
		It("Creates a readable copy of the database", func() {
			db := NewBoltDatabase(filepath.Join(dir, "anise.db"))
			defer db.Close()

			a := NewPackageWithCatThin("cat", "a", "1.0")
			_, err := db.CreatePackage(a)
			Expect(err).ToNot(HaveOccurred())
			err = db.SetPackageFiles(&PackageFile{
				PackageFingerprint: a.GetFingerPrint(),
				Files:              []string{"usr/bin/a"},
			})
			Expect(err).ToNot(HaveOccurred())

			backupDir := filepath.Join(dir, "backups")
			f, err := db.(*BoltDatabase).Backup(backupDir)
			Expect(err).ToNot(HaveOccurred())

			// The changes after the backup must not be visible.
			Expect(db.RemovePackage(a)).ToNot(HaveOccurred())

			// Check that the temporary file has been removed
			entries, err := os.ReadDir(backupDir)
			Expect(err).ToNot(HaveOccurred())
			Expect(len(entries)).To(Equal(1))

			backup := NewBoltDatabase(f)
			defer backup.Close()
			Expect(len(backup.World())).To(Equal(1))
			files, err := backup.GetPackageFiles(a)
			Expect(err).ToNot(HaveOccurred())
			Expect(files).To(Equal([]string{"usr/bin/a"}))
		})

		It("Fails without creating a missing database", func() {
			dbfile := filepath.Join(dir, "anise.db")
			db := NewBoltDatabase(dbfile)
			defer db.Close()

			_, err := db.(*BoltDatabase).Backup(filepath.Join(dir, "backups"))
			Expect(err).To(HaveOccurred())
			_, err = os.Stat(dbfile)
			Expect(os.IsNotExist(err)).To(BeTrue())
		})
	})

	Context("Retention", func() {
		names := []string{
			"anise-20250101-100000.db",
			"anise-20251231-235959.db",
			"anise-20260101-000000.db",
			"anise-manual.db",
			"anise.db",
		}

		list := func() []string {
			ans := []string{}
			entries, err := os.ReadDir(dir)
			Expect(err).ToNot(HaveOccurred())
			for _, e := range entries {
				ans = append(ans, e.Name())
			}
			return ans
		}

		BeforeEach(func() {
			for _, n := range names {
				err := os.WriteFile(filepath.Join(dir, n), []byte{}, 0600)
				Expect(err).ToNot(HaveOccurred())
			}
		})

		It("Removes only the oldest backups", func() {
			removed, err := PurgeBackups(dir, 2)
			Expect(err).ToNot(HaveOccurred())
			Expect(removed).To(Equal([]string{filepath.Join(dir, names[0])}))
			Expect(list()).To(Equal(names[1:]))
		})

		It("Maintains all backups", func() {
			for _, retention := range []int{0, 3, 10} {
				removed, err := PurgeBackups(dir, retention)
				Expect(err).ToNot(HaveOccurred())
				Expect(removed).To(BeEmpty())
			}
			Expect(list()).To(Equal(names))
		})

		It("Rejects a negative retention", func() {
			_, err := PurgeBackups(dir, -1)
			Expect(err).To(HaveOccurred())
			Expect(list()).To(Equal(names))
		})
	})
})
