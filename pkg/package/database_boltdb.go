/*
Copyright © 2019-2026 Macaroni OS Linux
See AUTHORS and LICENSE for the license details and contributors.
*/

package pkg

import (
	"encoding/base64"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"sync"
	"time"

	storm "github.com/asdine/storm"
	"github.com/asdine/storm/q"
	"github.com/pkg/errors"
	"go.etcd.io/bbolt"
)

//var BoltInstance PackageDatabase

const (
	boltdbCollFiles     = "files"
	boltdbCollFinalizer = "finalizers"
)

type BoltDatabase struct {
	sync.Mutex
	Path             string
	ProvidesDatabase map[string]map[string]*DefaultPackage

	DB *storm.DB
}

func NewBoltDatabase(path string) PackageDatabase {
	// if BoltInstance == nil {
	// 	BoltInstance = &BoltDatabase{Path: path}
	// }
	//return BoltInstance, nil
	return &BoltDatabase{Path: path, ProvidesDatabase: map[string]map[string]*DefaultPackage{}}
}

func (db *BoltDatabase) Clone(to PackageDatabase) error {
	return clone(db, to)
}

func (db *BoltDatabase) Copy() (PackageDatabase, error) {
	return copy(db)
}

func (db *BoltDatabase) RebuildIndexes() error {
	bolt, err := db.open()
	if err != nil {
		return err
	}

	// Rebuild DefaultPackage index
	bolt.ReIndex(&DefaultPackage{})

	// Reindex a new collections goes in SIGSEGV.
	// The workaround is to add always a temporary object
	// before reindex and remove it.
	p := &DefaultPackage{
		Category: "maintenance",
		Name:     "macaronifinalizer",
		Version:  "1.0",
	}
	pf := &PackageFinalizer{
		PackageFingerprint: p.GetFingerPrint(),
		Shell:              []string{"/bin/bash", "-c"},
		Install:            []string{},
		Uninstall:          []string{},
	}
	finalizers := bolt.From(boltdbCollFinalizer)
	finalizers.Save(pf)
	finalizers.DeleteStruct(pf)
	finalizers.ReIndex(&PackageFinalizer{})

	files := bolt.From(boltdbCollFiles)
	files.ReIndex(&PackageFile{})

	return nil
}

func (db *BoltDatabase) Close() error {
	db.Lock()
	defer db.Unlock()
	if db.DB != nil {
		db.DB.Close()
		db.DB = nil
	}
	return nil
}

func (db *BoltDatabase) open() (*storm.DB, error) {
	db.Lock()
	defer db.Unlock()

	if db.DB != nil {
		return db.DB, nil
	}

	err := os.MkdirAll(filepath.Dir(db.Path), os.ModePerm)
	if err != nil {
		return nil, err
	}

	bolt, err := storm.Open(db.Path, storm.BoltOptions(0600, &bbolt.Options{Timeout: 30 * time.Second}))
	if err != nil {
		return nil, err
	}

	db.DB = bolt
	return db.DB, nil
}

func (db *BoltDatabase) Get(s string) (string, error) {
	bolt, err := db.open()
	if err != nil {
		return "", err
	}
	var str string
	bolt.Get("solver", s, &str)

	return str, errors.New("Not implemented")
}

func (db *BoltDatabase) Set(k, v string) error {
	bolt, err := db.open()
	if err != nil {
		return err
	}
	return bolt.Set("solver", k, v)
}
func (db *BoltDatabase) Create(id string, v []byte) (string, error) {
	enc := base64.StdEncoding.EncodeToString(v)

	return id, db.Set(id, enc)
}

func (db *BoltDatabase) Retrieve(ID string) ([]byte, error) {
	pa, err := db.Get(ID)
	if err != nil {
		return nil, err
	}

	enc, err := base64.StdEncoding.DecodeString(pa)
	if err != nil {
		return nil, err
	}
	return enc, nil
}

// GetRevdeps uses a new inmemory db to calcuate revdeps
// TODO: Have a memory instance for boltdb, so we don't compute each time we get called
// as this is REALLY expensive. But we don't perform usually those operations in a file db.
func (db *BoltDatabase) GetRevdeps(p *DefaultPackage) (Packages, error) {
	memory, err := db.Copy()
	if err != nil {
		return nil, errors.New("Failed copying bolt db to memory")
	}
	return memory.GetRevdeps(p)
}

func (db *BoltDatabase) FindPackage(tofind *DefaultPackage) (*DefaultPackage, error) {
	// Provides: Return the replaced package here
	if provided, err := db.getProvide(tofind); err == nil {
		return provided, nil
	}

	p := &DefaultPackage{}
	bolt, err := db.open()
	if err != nil {
		return nil, err
	}

	err = bolt.Select(
		q.Eq("Name", tofind.GetName()),
		q.Eq("Category", tofind.GetCategory()),
		q.Eq("Version", tofind.GetVersion())).Limit(1).First(p)
	if err != nil {
		return nil, err
	}
	return p, nil
}

func (db *BoltDatabase) UpdatePackage(p *DefaultPackage) error {
	// TODO: Change, but by query we cannot update by ID
	err := db.RemovePackage(p)
	if err != nil {
		return err
	}
	_, err = db.CreatePackage(p)

	if err != nil {
		return err
	}

	return nil
}

func (db *BoltDatabase) GetPackage(ID string) (*DefaultPackage, error) {
	p := &DefaultPackage{}
	bolt, err := db.open()
	if err != nil {
		return nil, err
	}
	iid, err := strconv.Atoi(ID)
	if err != nil {
		return nil, err
	}
	err = bolt.Select(q.Eq("ID", iid)).Limit(1).First(p)

	//err = bolt.One("id", iid, p)
	return p, err
}

func (db *BoltDatabase) GetPackages() []string {
	ids := []string{}
	bolt, err := db.open()
	if err != nil {
		return []string{}
	}
	// Fetching records one by one (useful when the bucket contains a lot of records)
	query := bolt.Select()

	query.Each(new(DefaultPackage), func(record interface{}) error {
		u := record.(*DefaultPackage)
		ids = append(ids, strconv.Itoa(u.ID))
		return nil
	})
	return ids
}

func (db *BoltDatabase) GetAllPackages(packages chan *DefaultPackage) error {
	bolt, err := db.open()
	if err != nil {
		return err
	}
	var packs []DefaultPackage
	err = bolt.All(&packs)
	if err != nil {
		return err
	}

	for _, r := range packs {
		packages <- &r
	}

	return nil
}

// Encode encodes the package to string.
// It returns an ID which can be used to retrieve the package later on.
func (db *BoltDatabase) CreatePackage(p *DefaultPackage) (string, error) {
	bolt, err := db.open()
	if err != nil {
		return "", errors.Wrap(err, "Error opening boltdb "+db.Path)
	}

	err = bolt.Save(p)
	if err != nil {
		return "", errors.Wrap(err, "Error saving package to "+db.Path)
	}

	// Create extra cache between package -> []versions
	db.Lock()
	defer db.Unlock()
	// TODO: Replace with a bolt implementation (and not in memory)
	// Provides: Store package provides, we will reuse this when walking deps
	for _, provide := range p.Provides {
		if _, ok := db.ProvidesDatabase[provide.GetPackageName()]; !ok {
			db.ProvidesDatabase[provide.GetPackageName()] = make(map[string]*DefaultPackage)

		}

		db.ProvidesDatabase[provide.GetPackageName()][provide.GetVersion()] = p
	}

	return strconv.Itoa(p.ID), err
}

// Dup from memory implementation
func (db *BoltDatabase) getProvide(p *DefaultPackage) (*DefaultPackage, error) {
	db.Lock()
	pa, ok := db.ProvidesDatabase[p.GetPackageName()][p.GetVersion()]
	if !ok {
		versions, ok := db.ProvidesDatabase[p.GetPackageName()]
		db.Unlock()

		if !ok {
			return nil, errors.New(fmt.Sprintf("No versions found for: %s", p.HumanReadableString()))
		}

		for ve, _ := range versions {

			var match bool
			var err error

			if p.IsSelector() {
				match, err = p.SelectorMatchVersion(ve, nil)
			} else {
				match, err = p.VersionMatchSelector(ve, nil)
			}
			if err != nil {
				return nil, errors.Wrap(err, "Error on match version")
			}
			if match {
				pa, ok := db.ProvidesDatabase[p.GetPackageName()][ve]
				if !ok {
					return nil, errors.New(fmt.Sprintf("No versions found for: %s", p.HumanReadableString()))
				}
				return pa, nil //pick the first (we shouldn't have providers that are conflicting)
				// TODO: A find dbcall here would recurse, but would give chance to have providers of providers
			}
		}

		return nil, errors.New("No package provides this")
	}
	db.Unlock()
	return db.FindPackage(pa)
}

func (db *BoltDatabase) Clean() error {
	db.Close()
	db.Lock()
	defer db.Unlock()
	return os.RemoveAll(db.Path)
}

func (db *BoltDatabase) GetPackageFinalizer(p *DefaultPackage) (*PackageFinalizer, error) {
	bolt, err := db.open()
	if err != nil {
		return nil, errors.Wrap(err, "Error opening boltdb "+db.Path)
	}

	finalizers := bolt.From(boltdbCollFinalizer)
	var pf PackageFinalizer
	err = finalizers.One("PackageFingerprint", p.GetFingerPrint(), &pf)
	if err != nil {
		if err.Error() == "not found" {
			return nil, nil
		}
		return nil, errors.Wrap(err, "While finding finalizer")
	}
	return &pf, nil
}
func (db *BoltDatabase) SetPackageFinalizer(p *PackageFinalizer) error {
	bolt, err := db.open()
	if err != nil {
		return errors.Wrap(err, "Error opening boltdb "+db.Path)
	}

	finalizers := bolt.From(boltdbCollFinalizer)
	return finalizers.Save(p)
}

func (db *BoltDatabase) RemovePackageFinalizer(p *DefaultPackage) error {
	bolt, err := db.open()
	if err != nil {
		return errors.Wrap(err, "Error opening boltdb "+db.Path)
	}

	finalizer := bolt.From(boltdbCollFinalizer)
	var pf PackageFinalizer
	err = finalizer.One("PackageFingerprint", p.GetFingerPrint(), &pf)
	if err != nil {
		if err.Error() == "not found" {
			return nil
		}
		return errors.Wrap(err, "While finding finalizer")
	}
	return finalizer.DeleteStruct(&pf)
}

func (db *BoltDatabase) GetPackageFiles(p *DefaultPackage) ([]string, error) {
	bolt, err := db.open()
	if err != nil {
		return []string{}, errors.Wrap(err, "Error opening boltdb "+db.Path)
	}

	files := bolt.From(boltdbCollFiles)
	var pf PackageFile
	err = files.One("PackageFingerprint", p.GetFingerPrint(), &pf)
	if err != nil {
		return []string{}, errors.Wrap(err, "While retrieving files")
	}
	return pf.Files, nil
}
func (db *BoltDatabase) SetPackageFiles(p *PackageFile) error {
	bolt, err := db.open()
	if err != nil {
		return errors.Wrap(err, "Error opening boltdb "+db.Path)
	}

	files := bolt.From(boltdbCollFiles)
	return files.Save(p)
}
func (db *BoltDatabase) RemovePackageFiles(p *DefaultPackage) error {
	bolt, err := db.open()
	if err != nil {
		return errors.Wrap(err, "Error opening boltdb "+db.Path)
	}

	files := bolt.From(boltdbCollFiles)
	var pf PackageFile
	err = files.One("PackageFingerprint", p.GetFingerPrint(), &pf)
	if err != nil {
		return errors.Wrap(err, "While finding files")
	}
	return files.DeleteStruct(&pf)
}

func (db *BoltDatabase) RemovePackage(p *DefaultPackage) error {
	bolt, err := db.open()
	if err != nil {
		return errors.Wrap(err, "Error opening boltdb "+db.Path)
	}
	var found DefaultPackage
	err = bolt.Select(q.Eq("Name", p.GetName()), q.Eq("Category", p.GetCategory()), q.Eq("Version", p.GetVersion())).Limit(1).Delete(&found)
	if err != nil {
		return errors.New(fmt.Sprintf("Package not found: %s", p.HumanReadableString()))
	}
	return nil
}

func (db *BoltDatabase) World() Packages {
	var packs []DefaultPackage

	bolt, err := db.open()
	if err != nil {
		return Packages([]*DefaultPackage{})
	}
	err = bolt.All(&packs)
	if err != nil {
		return Packages([]*DefaultPackage{})
	}
	models := make([]*DefaultPackage, len(packs))
	for i, _ := range packs {
		models[i] = &packs[i]
	}

	return Packages(models)
}

func (db *BoltDatabase) FindPackageCandidate(p *DefaultPackage) (*DefaultPackage, error) {

	required, err := db.FindPackage(p)
	if err != nil {
		err = nil
		//	return nil, errors.Wrap(err, "Couldn't find required package in db definition")
		packages, err := p.Expand(db)
		//	Info("Expanded", packages, err)
		if err != nil || len(packages) == 0 {
			required = p
			err = errors.Wrap(err, "Candidate not found")
		} else {
			required = packages.Best(nil)

		}
		return required, err
		//required = &DefaultPackage{Name: "test"}
	}

	return required, err

}

// FindPackages return the list of the packages beloging to cat/name  (any versions in requested range)
// FIXME: Optimize, see inmemorydb
func (db *BoltDatabase) FindPackages(p *DefaultPackage) (Packages, error) {
	if !p.IsSelector() {
		pack, err := db.FindPackage(p)
		if err != nil {
			return []*DefaultPackage{}, err
		}
		return []*DefaultPackage{pack}, nil
	}

	// Provides: Treat as the replaced package here
	if provided, err := db.getProvide(p); err == nil {
		p = provided
		if !provided.IsSelector() {
			return Packages{provided}, nil
		}
	}

	var versionsInWorld []*DefaultPackage
	for _, w := range db.World() {
		if w.GetName() != p.GetName() || w.GetCategory() != p.GetCategory() {
			continue
		}

		match, err := p.SelectorMatchVersion(w.GetVersion(), nil)
		if err != nil {
			return nil, errors.Wrap(err, "Error on match selector")
		}
		if match {
			versionsInWorld = append(versionsInWorld, w)
		}
	}
	return Packages(versionsInWorld), nil
}

// FindPackageVersions return the list of the packages beloging to cat/name
func (db *BoltDatabase) FindPackageVersions(p *DefaultPackage) (Packages, error) {
	// Provides: Treat as the replaced package here
	if provided, err := db.getProvide(p); err == nil {
		p = provided
	}

	var versionsInWorld []*DefaultPackage
	for _, w := range db.World() {
		if w.GetName() != p.GetName() || w.GetCategory() != p.GetCategory() {
			continue
		}

		versionsInWorld = append(versionsInWorld, w)
	}
	return Packages(versionsInWorld), nil
}

func (db *BoltDatabase) FindPackageLabel(labelKey string) (Packages, error) {
	var ans []*DefaultPackage

	for _, pack := range db.World() {
		if pack.HasLabel(labelKey) {
			ans = append(ans, pack)
		}
	}
	return Packages(ans), nil
}

func (db *BoltDatabase) FindPackageLabelMatch(pattern string) (Packages, error) {
	var ans []*DefaultPackage

	re, err := regexp.Compile(pattern)
	if err != nil {
		return nil, errors.Wrap(err, "Invalid regex "+pattern+"!")
	}

	for _, pack := range db.World() {
		if pack.MatchLabel(re) {
			ans = append(ans, pack)
		}
	}

	return Packages(ans), nil
}

func (db *BoltDatabase) FindPackageByFile(pattern string) (Packages, error) {
	return findPackageByFile(db, pattern)
}
func (db *BoltDatabase) FindPackageMatch(pattern string) (Packages, error) {
	var ans []*DefaultPackage

	re, err := regexp.Compile(pattern)
	if err != nil {
		return nil, errors.Wrap(err, "Invalid regex "+pattern+"!")
	}

	for _, pack := range db.World() {
		if re.MatchString(pack.HumanReadableString()) {
			ans = append(ans, pack)
		}
	}

	return Packages(ans), nil
}
