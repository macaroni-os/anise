/*
Copyright © 2019-2026 Macaroni OS Linux
See AUTHORS and LICENSE for the license details and contributors.
*/
package installer

import (
	"errors"
	"fmt"
	"sync"

	"github.com/macaroni-os/anise/pkg/helpers/progress"
	. "github.com/macaroni-os/anise/pkg/logger"
	artifact "github.com/macaroni-os/anise/pkg/v2/compiler/types/artifact"
	wagon "github.com/macaroni-os/anise/pkg/v2/repository"

	"github.com/logrusorgru/aurora"
)

// parallelClient is implemented by the repository clients that
// support parallel downloads.
type parallelClient interface {
	MaxParallelDownloads() int
}

type downloadJob struct {
	idx int
	art *artifact.PackageArtifact
}

// getWagonRepository returns the repository of the artifacts from the
// map or reads the repository identity and stores it in the map.
func (m *ArtifactsManager) getWagonRepository(repoName string,
	mapRepos map[string]*wagon.WagonRepository) (*wagon.WagonRepository, error) {

	if wr, ok := mapRepos[repoName]; ok {
		return wr, nil
	}

	repo, err := m.Config.GetSystemRepository(repoName)
	if err != nil {
		return nil, err
	}

	wr := wagon.NewWagonRepository(repo)
	err = wr.ReadWagonIdentify(m.Config.GetSystem().GetRepoDatabaseDirPath(repoName))
	if err != nil {
		return nil, fmt.Errorf("Error on read repository identity file: %s",
			err.Error())
	}

	mapRepos[repoName] = wr

	return wr, nil
}

// downloadArtifacts downloads the artifacts in input. The downloads of
// different repositories are executed in parallel and for every
// repository are executed in parallel up to the downloads supported
// by the client (client_multifetch for HTTP repositories).
func (m *ArtifactsManager) downloadArtifacts(arts []*artifact.PackageArtifact,
	mapRepos map[string]*wagon.WagonRepository) error {

	fail := false
	ndownloads := len(arts)
	repoJobs := make(map[string][]*downloadJob, 0)
	repoNames := []string{}

	// The repositories are prepared before starting the downloads
	// because the map is not thread safe.
	for idx, art := range arts {
		repoName := art.GetRepository()

		if repoName == "" {
			return fmt.Errorf(
				"Unexpected repository string for package %s",
				art.GetPackage().PackageName())
		}

		_, err := m.getWagonRepository(repoName, mapRepos)
		if err != nil {
			Error(fmt.Sprintf("Error on repository for artefact %s: %s",
				art.GetPackage().HumanReadableString(), err.Error()))
			fail = true
			continue
		}

		if _, ok := repoJobs[repoName]; !ok {
			repoNames = append(repoNames, repoName)
		}
		repoJobs[repoName] = append(repoJobs[repoName], &downloadJob{
			idx: idx,
			art: art,
		})
	}

	// Show the progress bars of the downloads (only on terminal).
	ui := progress.NewDownloads(m.Config.GetLogging().Color)
	ui.Start()

	var wg sync.WaitGroup
	var mutex sync.Mutex

	// The downloads of the repositories are executed in parallel.
	for _, repoName := range repoNames {
		// The same client is used by all the downloads of the repository
		// in order to share the connections and the rate limiter.
		c := mapRepos[repoName].Client()
		if c == nil {
			Error(fmt.Sprintf("No client could be generated from repository %s",
				repoName))
			fail = true
			continue
		}

		wg.Add(1)
		go func(c wagon.Client, jobs []*downloadJob) {
			defer wg.Done()
			if !m.downloadJobs(c, jobs, ndownloads) {
				mutex.Lock()
				fail = true
				mutex.Unlock()
			}
		}(c, repoJobs[repoName])
	}

	wg.Wait()
	ui.Stop()

	if fail {
		return errors.New("Error on download phase.")
	}

	return nil
}

// downloadJobs downloads the artifacts of a repository with the client
// in input. If the client supports parallel downloads the artifacts are
// downloaded in parallel. It returns false if a download fails.
func (m *ArtifactsManager) downloadJobs(c wagon.Client, jobs []*downloadJob,
	ndownloads int) bool {

	nworkers := 1
	if pc, ok := c.(parallelClient); ok {
		nworkers = pc.MaxParallelDownloads()
	}
	if nworkers > len(jobs) {
		nworkers = len(jobs)
	}

	ch := make(chan *downloadJob, len(jobs))
	for _, job := range jobs {
		ch <- job
	}
	close(ch)

	var wg sync.WaitGroup
	var mutex sync.Mutex
	ans := true

	for i := 0; i < nworkers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()

			for job := range ch {
				err := m.downloadArtifact(c, job.art, job.idx, ndownloads)
				if err != nil {
					mutex.Lock()
					ans = false
					mutex.Unlock()
				}
			}
		}()
	}

	wg.Wait()

	return ans
}

func (m *ArtifactsManager) downloadArtifact(c wagon.Client,
	art *artifact.PackageArtifact, idx, ndownloads int) error {

	msg := fmt.Sprintf(
		"[%3d of %3d] %-65s - %-15s",
		aurora.Bold(aurora.BrightMagenta(idx+1)),
		aurora.Bold(aurora.BrightMagenta(ndownloads)),
		fmt.Sprintf("%s::%s", art.GetPackage().PackageName(),
			art.GetPackage().Repository,
		),
		art.GetPackage().GetVersion())

	err := m.downloadPackageWithClient(c, art, msg)
	if err != nil {
		// Using the logger to print the message above the progress bars.
		Msg("error", true, true, fmt.Sprintf(
			"Error on download artifact %s: %s",
			art.GetPackage().HumanReadableString(),
			err.Error()))
		Error(fmt.Sprintf(":package:%s # download failed :fire:",
			msg))
		return err
	}

	Info(fmt.Sprintf(":package:%s # downloaded :check_mark:",
		msg))

	return nil
}
