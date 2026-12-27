/*
Copyright © 2019-2026 Macaroni OS Linux
See AUTHORS and LICENSE for the license details and contributors.
*/

package pkg

import (
	"encoding/base64"
	"encoding/json"
	"fmt"
	"regexp"
	"sync"

	"github.com/pkg/errors"
)

var DBInMemoryInstance = &InMemoryDatabase{
	Mutex:             &sync.Mutex{},
	FileDatabase:      map[string][]string{},
	FinalizerDatabase: map[string]*PackageFinalizer{},
	Database:          map[string]string{},
	CacheNoVersion:    map[string]map[string]interface{}{},
	ProvidesDatabase:  map[string]map[string]*DefaultPackage{},
	RevDepsDatabase:   map[string]map[string]*DefaultPackage{},
	cached:            map[string]interface{}{},
}

type InMemoryDatabase struct {
	*sync.Mutex
	Database          map[string]string
	FileDatabase      map[string][]string
	FinalizerDatabase map[string]*PackageFinalizer
	CacheNoVersion    map[string]map[string]interface{}
	ProvidesDatabase  map[string]map[string]*DefaultPackage
	RevDepsDatabase   map[string]map[string]*DefaultPackage
	cached            map[string]interface{}
}

func NewInMemoryDatabase(singleton bool) PackageDatabase {
	// In memoryDB is a singleton
	if !singleton {
		return &InMemoryDatabase{
			Mutex:            &sync.Mutex{},
			FileDatabase:     map[string][]string{},
			Database:         map[string]string{},
			CacheNoVersion:   map[string]map[string]interface{}{},
			ProvidesDatabase: map[string]map[string]*DefaultPackage{},
			RevDepsDatabase:  map[string]map[string]*DefaultPackage{},
			cached:           map[string]interface{}{},
		}
	}
	return DBInMemoryInstance
}

func (db *InMemoryDatabase) Close() error {
	return nil
}

func (db *InMemoryDatabase) RebuildIndexes() error {
	return nil
}

func (db *InMemoryDatabase) Get(s string) (string, error) {
	db.Lock()
	defer db.Unlock()
	pa, ok := db.Database[s]
	if !ok {
		return "", errors.New(fmt.Sprintf("No key found for: %s", s))
	}
	return pa, nil
}

func (db *InMemoryDatabase) Set(k, v string) error {
	db.Lock()
	defer db.Unlock()
	db.Database[k] = v

	return nil
}

func (db *InMemoryDatabase) Create(id string, v []byte) (string, error) {
	enc := base64.StdEncoding.EncodeToString(v)

	return id, db.Set(id, enc)
}

func (db *InMemoryDatabase) Retrieve(ID string) ([]byte, error) {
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

func (db *InMemoryDatabase) GetPackage(ID string) (*DefaultPackage, error) {

	enc, err := db.Retrieve(ID)
	if err != nil {
		return nil, err
	}

	p := &DefaultPackage{}

	rawIn := json.RawMessage(enc)
	bytes, err := rawIn.MarshalJSON()
	if err != nil {
		return &DefaultPackage{}, err
	}

	if err := json.Unmarshal(bytes, &p); err != nil {
		return nil, err
	}
	return p, nil
}

func (db *InMemoryDatabase) GetAllPackages(packages chan *DefaultPackage) error {
	packs := db.GetPackages()
	for _, p := range packs {
		pack, err := db.GetPackage(p)
		if err != nil {
			return err
		}
		packages <- pack
	}
	return nil
}

func (db *InMemoryDatabase) getRevdeps(p *DefaultPackage, visited map[string]interface{}) (Packages, error) {
	var versionsInWorld Packages
	if _, ok := visited[p.HumanReadableString()]; ok {
		return versionsInWorld, nil
	}
	visited[p.HumanReadableString()] = true

	var res Packages
	packs, err := db.FindPackages(p)
	if err != nil {
		return res, err
	}

	for _, pp := range packs {
		//	db.Lock()
		list := db.RevDepsDatabase[pp.GetFingerPrint()]
		//	db.Unlock()
		for _, revdep := range list {
			dep, err := db.FindPackage(revdep)
			if err != nil {
				return res, err
			}
			res = append(res, dep)

			packs, err := db.getRevdeps(dep, visited)
			if err != nil {
				return res, err
			}
			res = append(res, packs...)

		}
	}
	return res.Unique(), nil
}

// GetRevdeps returns the package reverse dependencies,
// matching also selectors in versions (>, <, >=, <=)
// TODO: Code should use db explictly
func (db *InMemoryDatabase) GetRevdeps(p *DefaultPackage) (Packages, error) {
	return db.getRevdeps(p, make(map[string]interface{}))
}

// Encode encodes the package to string.
// It returns an ID which can be used to retrieve the package later on.
func (db *InMemoryDatabase) CreatePackage(p *DefaultPackage) (string, error) {
	res, err := p.JSON()
	if err != nil {
		return "", err
	}

	ID, err := db.Create(p.GetFingerPrint(), res)
	if err != nil {
		return "", err
	}

	db.populateCaches(p)

	return ID, nil
}

func (db *InMemoryDatabase) updateRevDep(k, v string, b *DefaultPackage) {
	_, ok := db.RevDepsDatabase[k]
	if !ok {
		db.RevDepsDatabase[k] = make(map[string]*DefaultPackage)
	}
	db.RevDepsDatabase[k][v] = b.Clone()
}

func (db *InMemoryDatabase) populateCaches(p *DefaultPackage) {
	// Create extra cache between package -> []versions
	db.Lock()
	if db.cached == nil {
		db.cached = map[string]interface{}{}
	}

	if _, ok := db.cached[p.GetFingerPrint()]; ok {
		db.Unlock()
		return
	}
	db.cached[p.GetFingerPrint()] = nil

	// Provides: Store package provides, we will reuse this when walking deps
	for _, provide := range p.Provides {
		if _, ok := db.ProvidesDatabase[provide.GetPackageName()]; !ok {
			db.ProvidesDatabase[provide.GetPackageName()] = make(map[string]*DefaultPackage)

		}

		db.ProvidesDatabase[provide.GetPackageName()][provide.GetVersion()] = p
	}

	_, ok := db.CacheNoVersion[p.GetPackageName()]
	if !ok {
		db.CacheNoVersion[p.GetPackageName()] = make(map[string]interface{})
	}
	db.CacheNoVersion[p.GetPackageName()][p.GetVersion()] = p

	db.Unlock()

	// Updating Revdeps
	// Given that when we populate the cache we don't have the full db at hand
	// We cycle over reverse dependency of a package to update their entry if they are matching
	// the version selector
	db.Lock()
	toUpdate, ok := db.RevDepsDatabase[p.GetPackageName()]
	if ok {
		for _, pp := range toUpdate {
			for _, re := range pp.GetRequires() {
				if match, _ := p.VersionMatchSelector(re.GetVersion(), nil); match {
					db.updateRevDep(p.GetFingerPrint(), pp.GetFingerPrint(), pp)
				}
			}
		}
	}
	db.Unlock()

	for _, re := range p.GetRequires() {
		packages, _ := db.FindPackages(re)
		db.Lock()
		for _, pa := range packages {
			db.updateRevDep(pa.GetFingerPrint(), p.GetFingerPrint(), p)
			db.updateRevDep(pa.GetPackageName(), p.GetPackageName(), p)
		}
		db.updateRevDep(re.GetFingerPrint(), p.GetFingerPrint(), p)
		db.updateRevDep(re.GetPackageName(), p.GetPackageName(), p)
		db.Unlock()
	}
}

func (db *InMemoryDatabase) getProvide(p *DefaultPackage) (*DefaultPackage, error) {

	db.Lock()

	pa, ok := db.ProvidesDatabase[p.GetPackageName()][p.GetVersion()]
	if !ok {
		versions, ok := db.ProvidesDatabase[p.GetPackageName()]
		defer db.Unlock()

		if !ok {
			return nil, errors.New("No versions found for package")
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
					return nil, errors.New("No versions found for package")
				}
				return pa, nil
			}
		}

		return nil, errors.New("No package provides this")
	}
	db.Unlock()

	return db.FindPackage(pa)
}

func (db *InMemoryDatabase) Clone(to PackageDatabase) error {
	return clone(db, to)
}

func (db *InMemoryDatabase) Copy() (PackageDatabase, error) {
	return copy(db)
}

func (db *InMemoryDatabase) encodePackage(p *DefaultPackage) (string, string, error) {
	res, err := p.JSON()
	if err != nil {
		return "", "", err
	}
	enc := base64.StdEncoding.EncodeToString(res)

	return p.GetFingerPrint(), enc, nil
}

func (db *InMemoryDatabase) FindPackage(p *DefaultPackage) (*DefaultPackage, error) {

	// Provides: Return the replaced package here
	if provided, err := db.getProvide(p); err == nil {
		return provided, nil
	}

	return db.GetPackage(p.GetFingerPrint())
}

// FindPackages return the list of the packages beloging to cat/name
func (db *InMemoryDatabase) FindPackageVersions(p *DefaultPackage) (Packages, error) {
	// Provides: Treat as the replaced package here
	if provided, err := db.getProvide(p); err == nil {
		p = provided
	}
	db.Lock()
	defer db.Unlock()
	versions, ok := db.CacheNoVersion[p.GetPackageName()]
	if !ok {
		return nil, errors.New("No versions found for package")
	}
	var versionsInWorld []*DefaultPackage
	for _, i := range versions {
		w := i.(*DefaultPackage)
		versionsInWorld = append(versionsInWorld, w)
	}

	return Packages(versionsInWorld), nil
}

// FindPackages return the list of the packages beloging to cat/name (any versions in requested range)
func (db *InMemoryDatabase) FindPackages(p *DefaultPackage) (Packages, error) {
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

	db.Lock()
	var matches []*DefaultPackage
	versions, ok := db.CacheNoVersion[p.GetPackageName()]
	for ve := range versions {
		match, _ := p.SelectorMatchVersion(ve, nil)
		if match {
			matches = append(matches, &DefaultPackage{Name: p.GetName(), Category: p.GetCategory(), Version: ve})
		}
	}
	db.Unlock()
	if !ok {
		return nil, errors.New(fmt.Sprintf("No versions found for: %s", p.HumanReadableString()))
	}
	var versionsInWorld []*DefaultPackage
	for _, p := range matches {
		w, err := db.FindPackage(p)
		if err != nil {
			return nil, errors.Wrap(err, "Cache mismatch - this shouldn't happen")
		}
		versionsInWorld = append(versionsInWorld, w)
	}
	return Packages(versionsInWorld), nil
}

func (db *InMemoryDatabase) UpdatePackage(p *DefaultPackage) error {

	_, enc, err := db.encodePackage(p)
	if err != nil {
		return err
	}

	return db.Set(p.GetFingerPrint(), enc)

	return errors.New(fmt.Sprintf("Package not found: %s", p.HumanReadableString()))
}

func (db *InMemoryDatabase) GetPackages() []string {
	keys := []string{}
	db.Lock()
	defer db.Unlock()
	for k, _ := range db.Database {
		keys = append(keys, k)
	}
	return keys
}

func (db *InMemoryDatabase) Clean() error {
	db.Database = map[string]string{}
	return nil
}

func (db *InMemoryDatabase) GetPackageFinalizer(p *DefaultPackage) (*PackageFinalizer, error) {

	db.Lock()
	defer db.Unlock()

	pa, ok := db.FinalizerDatabase[p.GetFingerPrint()]
	if !ok {
		return pa, errors.New(fmt.Sprintf("No key found for: %s", p.HumanReadableString()))
	}

	return pa, nil
}

func (db *InMemoryDatabase) SetPackageFinalizer(p *PackageFinalizer) error {
	db.Lock()
	defer db.Unlock()
	db.FinalizerDatabase[p.PackageFingerprint] = p
	return nil
}

func (db *InMemoryDatabase) RemovePackageFinalizer(p *DefaultPackage) error {
	db.Lock()
	defer db.Unlock()
	delete(db.FinalizerDatabase, p.GetFingerPrint())
	return nil
}

func (db *InMemoryDatabase) GetPackageFiles(p *DefaultPackage) ([]string, error) {

	db.Lock()
	defer db.Unlock()

	pa, ok := db.FileDatabase[p.GetFingerPrint()]
	if !ok {
		return pa, errors.New(fmt.Sprintf("No key found for: %s", p.HumanReadableString()))
	}

	return pa, nil
}
func (db *InMemoryDatabase) SetPackageFiles(p *PackageFile) error {
	db.Lock()
	defer db.Unlock()
	db.FileDatabase[p.PackageFingerprint] = p.Files
	return nil
}
func (db *InMemoryDatabase) RemovePackageFiles(p *DefaultPackage) error {
	db.Lock()
	defer db.Unlock()
	delete(db.FileDatabase, p.GetFingerPrint())
	return nil
}

func (db *InMemoryDatabase) RemovePackage(p *DefaultPackage) error {
	db.Lock()
	defer db.Unlock()

	delete(db.CacheNoVersion[p.GetPackageName()], p.GetVersion())

	delete(db.Database, p.GetFingerPrint())
	return nil
}
func (db *InMemoryDatabase) World() Packages {
	var all []*DefaultPackage
	// FIXME: This should all be locked in the db - for now forbid the solver to be run in threads.
	for _, k := range db.GetPackages() {
		pack, err := db.GetPackage(k)
		if err == nil {
			all = append(all, pack)
		}
	}
	return Packages(all)
}

func (db *InMemoryDatabase) FindPackageCandidate(p *DefaultPackage) (*DefaultPackage, error) {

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

func (db *InMemoryDatabase) FindPackageLabel(labelKey string) (Packages, error) {
	var ans []*DefaultPackage

	for _, k := range db.GetPackages() {
		pack, err := db.GetPackage(k)
		if err != nil {
			return ans, err
		}
		if pack.HasLabel(labelKey) {
			ans = append(ans, pack)
		}
	}

	return Packages(ans), nil
}

func (db *InMemoryDatabase) FindPackageLabelMatch(pattern string) (Packages, error) {
	var ans []*DefaultPackage

	re := regexp.MustCompile(pattern)
	if re == nil {
		return nil, errors.New("Invalid regex " + pattern + "!")
	}

	for _, k := range db.GetPackages() {
		pack, err := db.GetPackage(k)
		if err != nil {
			return ans, err
		}
		if pack.MatchLabel(re) {
			ans = append(ans, pack)
		}
	}

	return Packages(ans), nil
}

func (db *InMemoryDatabase) FindPackageMatch(pattern string) (Packages, error) {
	var ans []*DefaultPackage

	re := regexp.MustCompile(pattern)
	if re == nil {
		return nil, errors.New("Invalid regex " + pattern + "!")
	}

	for _, k := range db.GetPackages() {
		pack, err := db.GetPackage(k)
		if err != nil {
			return ans, err
		}

		if re.MatchString(pack.HumanReadableString()) {
			ans = append(ans, pack)
		}
	}

	return Packages(ans), nil
}

func (db *InMemoryDatabase) FindPackageByFile(pattern string) (Packages, error) {
	return findPackageByFile(db, pattern)
}
