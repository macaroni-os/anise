/*
Copyright © 2019-2026 Macaroni OS Linux
See AUTHORS and LICENSE for the license details and contributors.
*/

package pkg_test

import (
	"os"
	"path/filepath"
	"regexp"

	. "github.com/macaroni-os/anise/pkg/package"
	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
)

var _ = Describe("BoltDB Database", func() {

	tmpfile, _ := os.CreateTemp(os.TempDir(), "tests")
	defer os.Remove(tmpfile.Name()) // clean up
	var db PackageDatabase

	BeforeEach(func() {
		tmpfile, _ = os.CreateTemp(os.TempDir(), "tests")
		defer os.Remove(tmpfile.Name()) // clean up
		db = NewBoltDatabase(tmpfile.Name())
	})
	Context("Simple package", func() {
		a := NewPackage("A", ">=1.0", []*DefaultPackage{}, []*DefaultPackage{})

		It("Find packages", func() {
			ID, err := db.CreatePackage(a)
			Expect(err).ToNot(HaveOccurred())

			pack, err := db.GetPackage(ID)
			Expect(err).ToNot(HaveOccurred())

			Expect(pack).To(Equal(a))
			ids := db.GetPackages()

			Expect(ids).To(Equal([]string{"1"}))

			pack, err = db.FindPackage(a)
			Expect(err).ToNot(HaveOccurred())
			Expect(pack).To(Equal(a))

		})

		It("Find package files", func() {
			a := NewPackage("A", "1.0", []*DefaultPackage{}, []*DefaultPackage{})
			a1 := NewPackage("A", "1.1", []*DefaultPackage{}, []*DefaultPackage{})
			a3 := NewPackage("A", "1.3", []*DefaultPackage{}, []*DefaultPackage{})
			_, err := db.CreatePackage(a)
			Expect(err).ToNot(HaveOccurred())

			_, err = db.CreatePackage(a1)
			Expect(err).ToNot(HaveOccurred())

			_, err = db.CreatePackage(a3)
			Expect(err).ToNot(HaveOccurred())

			err = db.SetPackageFiles(&PackageFile{PackageFingerprint: a.GetFingerPrint(), Files: []string{"foo"}})
			Expect(err).ToNot(HaveOccurred())

			err = db.SetPackageFiles(&PackageFile{PackageFingerprint: a1.GetFingerPrint(), Files: []string{"bar"}})
			Expect(err).ToNot(HaveOccurred())

			pack, err := db.FindPackageByFile("fo")
			Expect(err).ToNot(HaveOccurred())
			Expect(len(pack)).To(Equal(1))
			Expect(pack[0]).To(Equal(a))
		})

		It("Expands correctly", func() {

			a := NewPackage("A", ">=1.0", []*DefaultPackage{}, []*DefaultPackage{})
			a1 := NewPackage("A", "1.0", []*DefaultPackage{}, []*DefaultPackage{})
			a11 := NewPackage("A", "1.1", []*DefaultPackage{}, []*DefaultPackage{})
			a01 := NewPackage("A", "0.1", []*DefaultPackage{}, []*DefaultPackage{})
			re := regexp.MustCompile("project[0-9][=].*")
			for _, p := range []*DefaultPackage{a1, a11, a01} {
				_, err := db.CreatePackage(p)
				Expect(err).ToNot(HaveOccurred())
			}
			lst, err := a.Expand(db)
			Expect(err).ToNot(HaveOccurred())
			Expect(lst).To(ContainElement(a11))
			Expect(lst).To(ContainElement(a1))
			Expect(lst).ToNot(ContainElement(a01))
			Expect(len(lst)).To(Equal(2))
			p := lst.Best(nil)
			Expect(p).To(Equal(a11))
			// Test annotation with null map
			Expect(a.MatchAnnotation(re)).To(Equal(false))
		})

		It("Find best package candidate", func() {
			a := NewPackage("A", "1.0", []*DefaultPackage{}, []*DefaultPackage{})
			a1 := NewPackage("A", "1.1", []*DefaultPackage{}, []*DefaultPackage{})
			a3 := NewPackage("A", "1.3", []*DefaultPackage{}, []*DefaultPackage{})
			_, err := db.CreatePackage(a)
			Expect(err).ToNot(HaveOccurred())

			_, err = db.CreatePackage(a1)
			Expect(err).ToNot(HaveOccurred())

			_, err = db.CreatePackage(a3)
			Expect(err).ToNot(HaveOccurred())
			s := NewPackage("A", ">=1.0", []*DefaultPackage{}, []*DefaultPackage{})

			pack, err := db.FindPackageCandidate(s)
			Expect(err).ToNot(HaveOccurred())
			Expect(pack).To(Equal(a3))

		})

		It("Find specific package candidate", func() {
			a := NewPackage("A", "1.0", []*DefaultPackage{}, []*DefaultPackage{})
			a1 := NewPackage("A", "1.1", []*DefaultPackage{}, []*DefaultPackage{})
			a3 := NewPackage("A", "1.3", []*DefaultPackage{}, []*DefaultPackage{})
			_, err := db.CreatePackage(a)
			Expect(err).ToNot(HaveOccurred())

			_, err = db.CreatePackage(a1)
			Expect(err).ToNot(HaveOccurred())

			_, err = db.CreatePackage(a3)
			Expect(err).ToNot(HaveOccurred())
			s := NewPackage("A", "=1.0", []*DefaultPackage{}, []*DefaultPackage{})

			pack, err := db.FindPackageCandidate(s)
			Expect(err).ToNot(HaveOccurred())
			Expect(pack).To(Equal(a))

		})

		It("Provides replaces definitions", func() {
			a := NewPackage("A", "1.0", []*DefaultPackage{}, []*DefaultPackage{})
			a1 := NewPackage("A", "1.1", []*DefaultPackage{}, []*DefaultPackage{})
			a3 := NewPackage("A", "1.3", []*DefaultPackage{}, []*DefaultPackage{})

			a3.SetProvides([]*DefaultPackage{{Name: "A", Category: "", Version: "1.0"}})
			Expect(a3.GetProvides()).To(Equal([]*DefaultPackage{{Name: "A", Category: "", Version: "1.0"}}))

			_, err := db.CreatePackage(a)
			Expect(err).ToNot(HaveOccurred())

			_, err = db.CreatePackage(a1)
			Expect(err).ToNot(HaveOccurred())

			_, err = db.CreatePackage(a3)
			Expect(err).ToNot(HaveOccurred())

			s := NewPackage("A", "1.0", []*DefaultPackage{}, []*DefaultPackage{})

			pack, err := db.FindPackage(s)
			Expect(err).ToNot(HaveOccurred())
			Expect(pack).To(Equal(a3))
		})

		Context("Provides", func() {

			It("replaces definitions", func() {
				a := NewPackage("A", "1.0", []*DefaultPackage{}, []*DefaultPackage{})
				a1 := NewPackage("A", "1.1", []*DefaultPackage{}, []*DefaultPackage{})
				a3 := NewPackage("A", "1.3", []*DefaultPackage{}, []*DefaultPackage{})

				a3.SetProvides([]*DefaultPackage{{Name: "A", Category: "", Version: "1.0"}})
				Expect(a3.GetProvides()).To(Equal([]*DefaultPackage{{Name: "A", Category: "", Version: "1.0"}}))

				_, err := db.CreatePackage(a)
				Expect(err).ToNot(HaveOccurred())

				_, err = db.CreatePackage(a1)
				Expect(err).ToNot(HaveOccurred())

				_, err = db.CreatePackage(a3)
				Expect(err).ToNot(HaveOccurred())

				s := NewPackage("A", "1.0", []*DefaultPackage{}, []*DefaultPackage{})

				pack, err := db.FindPackage(s)
				Expect(err).ToNot(HaveOccurred())
				Expect(pack).To(Equal(a3))
			})

			It("replaces definitions", func() {
				a := NewPackage("A", "1.0", []*DefaultPackage{}, []*DefaultPackage{})
				a1 := NewPackage("A", "1.1", []*DefaultPackage{}, []*DefaultPackage{})
				a3 := NewPackage("A", "1.3", []*DefaultPackage{}, []*DefaultPackage{})

				a3.SetProvides([]*DefaultPackage{{Name: "A", Category: "", Version: "1.0"}})
				Expect(a3.GetProvides()).To(Equal([]*DefaultPackage{{Name: "A", Category: "", Version: "1.0"}}))

				_, err := db.CreatePackage(a)
				Expect(err).ToNot(HaveOccurred())

				_, err = db.CreatePackage(a1)
				Expect(err).ToNot(HaveOccurred())

				_, err = db.CreatePackage(a3)
				Expect(err).ToNot(HaveOccurred())

				s := NewPackage("A", "1.0", []*DefaultPackage{}, []*DefaultPackage{})

				packs, err := db.FindPackages(s)
				Expect(err).ToNot(HaveOccurred())
				Expect(packs).To(ContainElement(a3))
			})

			It("replaces definitions", func() {
				a := NewPackage("A", "1.0", []*DefaultPackage{}, []*DefaultPackage{})
				a1 := NewPackage("A", "1.1", []*DefaultPackage{}, []*DefaultPackage{})
				z := NewPackage("Z", "1.3", []*DefaultPackage{}, []*DefaultPackage{})

				z.SetProvides([]*DefaultPackage{{Name: "A", Category: "", Version: ">=1.0"}})
				Expect(z.GetProvides()).To(Equal([]*DefaultPackage{{Name: "A", Category: "", Version: ">=1.0"}}))

				_, err := db.CreatePackage(a)
				Expect(err).ToNot(HaveOccurred())

				_, err = db.CreatePackage(a1)
				Expect(err).ToNot(HaveOccurred())

				_, err = db.CreatePackage(z)
				Expect(err).ToNot(HaveOccurred())

				s := NewPackage("A", "1.0", []*DefaultPackage{}, []*DefaultPackage{})

				packs, err := db.FindPackages(s)
				Expect(err).ToNot(HaveOccurred())
				Expect(packs).To(ContainElement(z))
			})

			It("replaces definitions of unexisting packages", func() {
				a1 := NewPackage("A", "1.1", []*DefaultPackage{}, []*DefaultPackage{})
				z := NewPackage("Z", "1.3", []*DefaultPackage{}, []*DefaultPackage{})

				z.SetProvides([]*DefaultPackage{{Name: "A", Category: "", Version: ">=1.0"}})
				Expect(z.GetProvides()).To(Equal([]*DefaultPackage{{Name: "A", Category: "", Version: ">=1.0"}}))

				_, err := db.CreatePackage(a1)
				Expect(err).ToNot(HaveOccurred())

				_, err = db.CreatePackage(z)
				Expect(err).ToNot(HaveOccurred())

				s := NewPackage("A", "1.0", []*DefaultPackage{}, []*DefaultPackage{})

				packs, err := db.FindPackages(s)
				Expect(err).ToNot(HaveOccurred())
				Expect(packs).To(ContainElement(z))
			})

			It("replaces definitions of a required package", func() {

				c := NewPackage("C", "1.1", []*DefaultPackage{{Name: "A", Category: "", Version: ">=0"}}, []*DefaultPackage{})
				z := NewPackage("Z", "1.3", []*DefaultPackage{}, []*DefaultPackage{})

				z.SetProvides([]*DefaultPackage{{Name: "A", Category: "", Version: ">=1.0"}})
				Expect(z.GetProvides()).To(Equal([]*DefaultPackage{{Name: "A", Category: "", Version: ">=1.0"}}))

				_, err := db.CreatePackage(z)
				Expect(err).ToNot(HaveOccurred())
				_, err = db.CreatePackage(c)
				Expect(err).ToNot(HaveOccurred())

				s := NewPackage("A", "1.0", []*DefaultPackage{}, []*DefaultPackage{})

				packs, err := db.FindPackages(s)
				Expect(err).ToNot(HaveOccurred())
				Expect(packs).To(ContainElement(z))
			})

			When("Searching with selectors", func() {
				It("replaces definitions of a required package", func() {

					c := NewPackage("C", "1.1", []*DefaultPackage{{Name: "A", Category: "", Version: ">=0"}}, []*DefaultPackage{})
					z := NewPackage("Z", "1.3", []*DefaultPackage{}, []*DefaultPackage{})

					z.SetProvides([]*DefaultPackage{{Name: "A", Category: "", Version: ">=1.0"}})
					Expect(z.GetProvides()).To(Equal([]*DefaultPackage{{Name: "A", Category: "", Version: ">=1.0"}}))

					_, err := db.CreatePackage(z)
					Expect(err).ToNot(HaveOccurred())
					_, err = db.CreatePackage(c)
					Expect(err).ToNot(HaveOccurred())

					s := NewPackage("A", ">=1.0", []*DefaultPackage{}, []*DefaultPackage{})

					packs, err := db.FindPackages(s)
					Expect(err).ToNot(HaveOccurred())
					Expect(packs).To(ContainElement(z))
				})
			})

		})

	})

	Context("New database", func() {
		It("Is created only when it's used", func() {
			dir := filepath.Join(GinkgoT().TempDir(), "var", "db")
			newdb := NewBoltDatabase(filepath.Join(dir, "anise.db"))

			Expect(newdb.Close()).ToNot(HaveOccurred())
			_, err := os.Stat(dir)
			Expect(os.IsNotExist(err)).To(BeTrue())

			_, err = newdb.CreatePackage(NewPackageWithCatThin("cat", "a", "1.0"))
			Expect(err).ToNot(HaveOccurred())
			Expect(newdb.Close()).ToNot(HaveOccurred())
			_, err = os.Stat(filepath.Join(dir, "anise.db"))
			Expect(err).ToNot(HaveOccurred())
		})
	})

	Context("Existing database", func() {

		var olddb PackageDatabase
		var dbfile string

		// NOTE: The fixture has been created when Package was
		//       an interface. The names of the structs are used
		//       by storm as bucket names and can't be changed.
		BeforeEach(func() {
			data, err := os.ReadFile("../../tests/fixtures/boltdb/anise.db")
			Expect(err).ToNot(HaveOccurred())

			// Use a copy to avoid changes to the fixture.
			dbfile = filepath.Join(GinkgoT().TempDir(), "anise.db")
			err = os.WriteFile(dbfile, data, 0600)
			Expect(err).ToNot(HaveOccurred())

			olddb = NewBoltDatabase(dbfile)
		})

		AfterEach(func() {
			olddb.Close()
		})

		It("Reads a database created by a previous release", func() {
			Expect(len(olddb.World())).To(Equal(2))

			b, err := olddb.FindPackage(NewPackageWithCatThin("cat", "b", "1.1"))
			Expect(err).ToNot(HaveOccurred())
			Expect(b.ID).To(Equal(2))
			Expect(b.GetRequires()[0].HumanReadableString()).To(Equal("cat/a->=1.0"))
			Expect(b.GetConflicts()[0].HumanReadableString()).To(Equal("cat/c-<2.0"))
			Expect(b.GetProvides()[0].HumanReadableString()).To(Equal("virtual/b-1.0"))
			Expect(b.GetLabels()).To(Equal(map[string]string{"label1": "value1"}))
			Expect(b.GetAnnotationByKey("annotation1")).To(Equal("value1"))
			Expect(b.GetUses()).To(Equal([]string{"use1"}))

			files, err := olddb.GetPackageFiles(b)
			Expect(err).ToNot(HaveOccurred())
			Expect(files).To(Equal([]string{"usr/bin/b"}))

			finalizer, err := olddb.GetPackageFinalizer(b)
			Expect(err).ToNot(HaveOccurred())
			Expect(finalizer.Install).To(Equal([]string{"echo b"}))
		})

		It("Updates a database created by a previous release", func() {
			Expect(olddb.RebuildIndexes()).ToNot(HaveOccurred())

			// Add a new package
			c := NewPackageWithCatThin("cat", "c", "3.0")
			ID, err := olddb.CreatePackage(c)
			Expect(err).ToNot(HaveOccurred())
			Expect(ID).To(Equal("3"))
			err = olddb.SetPackageFiles(&PackageFile{
				PackageFingerprint: c.GetFingerPrint(),
				Files:              []string{"usr/bin/c"},
			})
			Expect(err).ToNot(HaveOccurred())

			// Update an existing package
			a, err := olddb.FindPackage(NewPackageWithCatThin("cat", "a", "1.0"))
			Expect(err).ToNot(HaveOccurred())
			a.AddLabel("label2", "value2")
			Expect(olddb.UpdatePackage(a)).ToNot(HaveOccurred())

			// Remove an existing package
			b, err := olddb.FindPackage(NewPackageWithCatThin("cat", "b", "1.1"))
			Expect(err).ToNot(HaveOccurred())
			Expect(olddb.RemovePackageFiles(b)).ToNot(HaveOccurred())
			Expect(olddb.RemovePackageFinalizer(b)).ToNot(HaveOccurred())
			Expect(olddb.RemovePackage(b)).ToNot(HaveOccurred())

			// Reopen the database to check the stored data
			Expect(olddb.Close()).ToNot(HaveOccurred())
			olddb = NewBoltDatabase(dbfile)

			Expect(len(olddb.World())).To(Equal(2))

			a, err = olddb.FindPackage(a)
			Expect(err).ToNot(HaveOccurred())
			Expect(a.GetLabels()).To(Equal(map[string]string{"label2": "value2"}))

			c, err = olddb.FindPackage(c)
			Expect(err).ToNot(HaveOccurred())
			files, err := olddb.GetPackageFiles(c)
			Expect(err).ToNot(HaveOccurred())
			Expect(files).To(Equal([]string{"usr/bin/c"}))

			_, err = olddb.FindPackage(b)
			Expect(err).To(HaveOccurred())
			_, err = olddb.GetPackageFiles(b)
			Expect(err).To(HaveOccurred())
		})
	})

})
