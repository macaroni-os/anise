/*
Copyright © 2019-2026 Macaroni OS Linux
See AUTHORS and LICENSE for the license details and contributors.
*/
package server

import (
	"context"
	"crypto/sha256"
	"crypto/subtle"
	"crypto/tls"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"strings"
	"sync"
	"time"

	. "github.com/macaroni-os/anise/pkg/logger"
	"github.com/macaroni-os/anise/pkg/repeater"

	"github.com/geaaru/rest-guard/pkg/guard"
	"github.com/geaaru/rest-guard/pkg/specs"
)

const (
	maxUpstreams = 16
	maxNameLen   = 80

	// A file just retrieved isn't requested again to the upstream also
	// if it's different from the expected file.
	minRefetch = 30 * time.Second
)

var (
	errNotFound  = errors.New("file not found")
	errNotCached = errors.New("file not available in the cache")
	errMismatch  = errors.New("the file of the upstream has a different checksum")
)

// upstreamError is an invalid response of the upstream.
type upstreamError struct{ code int }

func (e *upstreamError) Error() string {
	return fmt.Sprintf("the upstream answered with the code %d", e.code)
}

// Server is the HTTP server of the repeater.
type Server struct {
	Config *Config
	Cache  *Cache

	rg *guard.RestGuard
	// Used for the repositories not configured (use_client_upstream).
	rgUnknown *guard.RestGuard

	// Downloads in progress. There is only a download for every file.
	mutex     sync.Mutex
	transfers map[string]*transfer
}

func NewServer(c *Config) (*Server, error) {
	cache, err := NewCache(c.CacheDir)
	if err != nil {
		return nil, err
	}

	ans := &Server{
		Config:    c,
		Cache:     cache,
		transfers: make(map[string]*transfer, 0),
	}

	// Avoid that a redirect permits to reach servers not configured.
	ans.rg, err = newRestGuard(c, func(req, prev *http.Request) bool {
		return c.permitRedirect(req.URL)
	})
	if err != nil {
		return nil, err
	}
	ans.rgUnknown, err = newRestGuard(c, func(req, prev *http.Request) bool {
		return req.URL.Scheme == "https" || req.URL.Scheme == prev.URL.Scheme
	})
	if err != nil {
		return nil, err
	}
	return ans, nil
}

func newRestGuard(c *Config,
	permit func(req, prev *http.Request) bool) (*guard.RestGuard, error) {

	cfg := specs.NewConfig()
	cfg.UserAgent = "anise-repeater"
	cfg.ReqsTimeout = c.Client.Timeout
	// Maintain the size of the file sent by the upstream.
	cfg.DisableCompression = true
	rg, err := guard.NewRestGuard(cfg)
	if err != nil {
		return nil, err
	}
	transport := rg.Client.Transport.(*http.Transport)
	transport.TLSHandshakeTimeout = 10 * time.Second
	transport.DialContext = repeater.DialIdleTimeout(10*time.Second,
		time.Duration(c.Client.IdleTimeout)*time.Second)
	rg.Client.CheckRedirect = func(req *http.Request, via []*http.Request) error {
		if len(via) >= 5 {
			return errors.New("too many redirects")
		}
		if !permit(req, via[len(via)-1]) {
			return fmt.Errorf("redirect to %s not permitted", req.URL.Host)
		}
		return nil
	}
	return rg, nil
}

func (s *Server) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET "+repeater.HealthPath,
		func(w http.ResponseWriter, r *http.Request) { fmt.Fprintln(w, "ok") })
	mux.HandleFunc("GET "+repeater.FilesPath+"{file}",
		func(w http.ResponseWriter, r *http.Request) { s.handle(w, r, false) })
	mux.HandleFunc("POST "+repeater.PrefetchPath+"{file}",
		func(w http.ResponseWriter, r *http.Request) { s.handle(w, r, true) })
	mux.HandleFunc("POST "+repeater.RepositoriesPath+"{name}/flush",
		func(w http.ResponseWriter, r *http.Request) { s.handleClean(w, r, s.FlushRepoVersion) })
	mux.HandleFunc("POST "+repeater.RepositoriesPath+"flush",
		func(w http.ResponseWriter, r *http.Request) {
			s.handleClean(w, r, func(string) (int, error) { return s.FlushAllRepoVersions() })
		})
	mux.HandleFunc("DELETE "+strings.TrimSuffix(repeater.RepositoriesPath, "/"),
		func(w http.ResponseWriter, r *http.Request) {
			s.handleClean(w, r, func(string) (int, error) { return s.PurgeAll() })
		})
	mux.HandleFunc("DELETE "+repeater.RepositoriesPath+"{name}",
		func(w http.ResponseWriter, r *http.Request) { s.handleClean(w, r, s.PurgeRepository) })
	return mux
}

// TlsConfig returns the config of the server or nil if the TLS is disabled.
func (s *Server) TlsConfig() (*tls.Config, error) {
	c := s.Config.Tls
	if c.Disable {
		return nil, nil
	}
	cert, err := tls.LoadX509KeyPair(c.Cert, c.Key)
	if err != nil {
		return nil, err
	}
	ans := &tls.Config{
		MinVersion:   tls.VersionTLS12,
		Certificates: []tls.Certificate{cert},
	}
	if c.ClientCA != "" {
		ans.ClientCAs, err = repeater.LoadCertPool(c.ClientCA)
		if err != nil {
			return nil, err
		}
		ans.ClientAuth = tls.RequireAndVerifyClientCert
	}
	return ans, nil
}

// Run executes the server until the context is closed.
func (s *Server) Run(ctx context.Context) error {
	tlsConfig, err := s.TlsConfig()
	if err != nil {
		return err
	}

	srv := &http.Server{
		Addr:              s.Config.Listen,
		Handler:           s.Handler(),
		TLSConfig:         tlsConfig,
		ReadHeaderTimeout: 10 * time.Second,
		IdleTimeout:       60 * time.Second,
		MaxHeaderBytes:    64 << 10,
	}

	identified := s.Config.Tls.ClientCA != "" || len(s.Config.Auth.Tokens) > 0
	// In mode passive only the loader contacts the upstreams.
	onlyLoader := s.Config.Mode == ModePassive && len(s.Config.Auth.LoaderTokens) > 0
	if s.Config.UseClientUpstream && !identified && !onlyLoader && len(s.Config.Acl) == 0 {
		Warning("All the clients could retrieve files from every url: " +
			"define auth.tokens, acl or tls.client_ca.")
	}
	if !identified && len(s.Config.Acl) == 0 {
		for _, r := range s.Config.Repositories {
			if len(r.Auth) > 0 && len(r.Acl) == 0 {
				Warning("Private repository available to all the clients: " +
					"define auth.tokens, acl or tls.client_ca.")
				break
			}
		}
	}

	go s.gcLoop(ctx)
	go func() {
		<-ctx.Done()
		sctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		srv.Shutdown(sctx)
	}()

	Info(fmt.Sprintf("Repeater available on %s (mode %s).",
		s.Config.Listen, s.Config.Mode))
	if tlsConfig != nil {
		err = srv.ListenAndServeTLS("", "")
	} else {
		Warning("TLS disabled: the clients can't identify the repeater.")
		err = srv.ListenAndServe()
	}
	if errors.Is(err, http.ErrServerClosed) {
		return nil
	}
	return err
}

func (s *Server) gcLoop(ctx context.Context) {
	ticker := time.NewTicker(s.Config.gcInterval)
	defer ticker.Stop()
	for {
		n, err := s.Cache.Gc(s.Config)
		if err != nil {
			Error("Error on cleanup of the cache: " + err.Error())
		} else if n > 0 {
			Info(fmt.Sprintf("Removed %d expired files.", n))
		}
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}

func hasToken(tokens []string, token string) bool {
	ans := 0
	sum := sha256.Sum256([]byte(token))
	for _, t := range tokens {
		tsum := sha256.Sum256([]byte(t))
		ans |= subtle.ConstantTimeCompare(tsum[:], sum[:])
	}
	return ans == 1
}

// clean removes the files of the repository also from the downloads in
// progress: the clients receive them but they aren't stored.
// With all the name is ignored.
func (s *Server) clean(name string, all bool, remove func(file string) bool) (int, error) {
	s.mutex.Lock()
	defer s.mutex.Unlock()
	for key, t := range s.transfers {
		if (all || t.name == name) && remove(t.file) {
			t.discard = true
			delete(s.transfers, key)
		}
	}
	if all {
		return s.Cache.CleanAll(remove)
	}
	return s.Cache.Clean(name, remove)
}

func isRepoVersion(file string) bool { return !repeater.IsPackageFile(file) }
func anyFile(string) bool            { return true }

// FlushRepoVersion removes the files that describe the version of the
// repository (repository.yaml, tree.tar.zst, compilertree.tar.zst, etc.).
// The packages are maintained.
func (s *Server) FlushRepoVersion(name string) (int, error) {
	return s.clean(name, false, isRepoVersion)
}

// PurgeRepository removes all the files of the repository.
func (s *Server) PurgeRepository(name string) (int, error) {
	return s.clean(name, false, anyFile)
}

// FlushAllRepoVersions executes FlushRepoVersion for all the repositories.
func (s *Server) FlushAllRepoVersions() (int, error) {
	return s.clean("", true, isRepoVersion)
}

// PurgeAll removes all the files of the cache.
func (s *Server) PurgeAll() (int, error) {
	return s.clean("", true, anyFile)
}

func (s *Server) handleClean(w http.ResponseWriter, r *http.Request,
	clean func(string) (int, error)) {

	name := r.PathValue("name")
	code, msg := http.StatusOK, ""
	addr, err := remoteAddr(r.RemoteAddr)
	token, _ := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
	switch {
	case err != nil || !s.Config.Acl.Permit(addr, OpAdmin):
		code, msg = http.StatusForbidden, "address not permitted"
	case len(s.Config.Auth.AdminTokens) == 0:
		code, msg = http.StatusForbidden, "operation disabled: no admin_tokens defined"
	case !hasToken(s.Config.Auth.AdminTokens, token):
		code, msg = http.StatusUnauthorized, "unauthorized"
	case len(name) > maxNameLen:
		code, msg = http.StatusBadRequest, "invalid name of the repository"
	default:
		n, err := clean(name)
		if err != nil {
			Error(fmt.Sprintf("Error on clean the repository %q: %s", name, err.Error()))
			code, msg = http.StatusInternalServerError, "error on clean the repository"
			break
		}
		msg = fmt.Sprintf("%d files removed", n)
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(&repeater.CleanResult{Repository: name, Removed: n})
	}
	if code != http.StatusOK {
		http.Error(w, msg, code)
	}
	Info(fmt.Sprintf("%s %s %q: %d %s", r.RemoteAddr, r.Method, r.URL.Path, code, msg))
}

// authorized checks the token. The certificate of the client is already
// verified by the TLS connection.
func (s *Server) authorized(r *http.Request, prefetch bool) bool {
	auth := s.Config.Auth
	token, _ := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
	if len(auth.LoaderTokens) > 0 {
		if hasToken(auth.LoaderTokens, token) {
			return true
		}
		if prefetch {
			return false
		}
	}
	return len(auth.Tokens) == 0 || hasToken(auth.Tokens, token)
}

func (s *Server) handle(w http.ResponseWriter, r *http.Request, prefetch bool) {
	file := r.PathValue("file")
	name := r.Header.Get(repeater.HeaderRepository)
	op := OpDownload
	if prefetch {
		op = OpPrefetch
	}

	log := func(code int, msg string) {
		Info(fmt.Sprintf("%s %s %q %q: %d %s",
			r.RemoteAddr, r.Method, name, file, code, msg))
	}
	fail := func(code int, msg string) {
		log(code, msg)
		http.Error(w, msg, code)
	}

	addr, err := remoteAddr(r.RemoteAddr)
	if err != nil || !s.Config.Acl.Permit(addr, op) {
		fail(http.StatusForbidden, "address not permitted")
		return
	}
	if !s.authorized(r, prefetch) {
		fail(http.StatusUnauthorized, "unauthorized")
		return
	}
	if !repeater.ValidFile(file) || len(name) > maxNameLen {
		fail(http.StatusBadRequest, "invalid name of the file or of the repository")
		return
	}
	sums, err := repeater.ParseChecksums(r.Header.Get(repeater.HeaderChecksum))
	if err != nil {
		fail(http.StatusBadRequest, err.Error())
		return
	}
	upstreams, err := s.upstreams(name, r.Header.Values(repeater.HeaderUpstream))
	if err != nil {
		fail(http.StatusBadRequest, err.Error())
		return
	}
	if len(upstreams) == 0 {
		fail(http.StatusForbidden, "upstream not permitted")
		return
	}
	permitted := []*Upstream{}
	for _, u := range upstreams {
		if u.Repo.Acl.Permit(addr, op) {
			permitted = append(permitted, u)
		}
	}
	if len(permitted) == 0 {
		fail(http.StatusForbidden, "address not permitted for the repository")
		return
	}

	res := s.retrieve(name, file, permitted, sums, prefetch)
	defer res.close()

	switch err = res.err; {
	case err == nil:
	case errors.Is(err, errNotCached):
		// The client distinguishes it from a file missing in the upstream.
		w.Header().Set(repeater.HeaderCache, repeater.CacheAbsent)
		fail(http.StatusNotFound, err.Error())
		return
	case errors.Is(err, errNotFound):
		fail(http.StatusNotFound, err.Error())
		return
	case errors.Is(err, errMismatch):
		fail(http.StatusConflict, err.Error())
		return
	default:
		var upErr *upstreamError
		msg := "error on retrieve the file from the upstream"
		if errors.As(err, &upErr) {
			msg = upErr.Error()
		} else {
			// The details could contain information about the upstream.
			Error(fmt.Sprintf("Error on retrieve %q: %s", file, err.Error()))
		}
		fail(http.StatusBadGateway, msg)
		return
	}

	log(http.StatusOK, res.status)
	w.Header().Set(repeater.HeaderCache, res.status)
	if res.entry != nil {
		w.Header().Set(repeater.HeaderChecksum,
			repeater.FormatChecksums(res.entry.Checksums))
	}
	switch {
	case prefetch:
	case res.transfer != nil:
		err = res.transfer.sendTo(w, r.Method != http.MethodHead)
		if err != nil {
			Error(fmt.Sprintf("%s %q %q: response interrupted: %s",
				r.RemoteAddr, name, file, err.Error()))
			// Close the connection: the client must not use a partial file.
			panic(http.ErrAbortHandler)
		}
	default:
		w.Header().Set("Content-Type", "application/octet-stream")
		http.ServeContent(w, r, "", res.entry.Fetched, res.fd)
	}
}

// upstreams returns the upstreams permitted by the configuration.
func (s *Server) upstreams(name string, urls []string) ([]*Upstream, error) {
	if len(urls) == 0 || len(urls) > maxUpstreams {
		return nil, fmt.Errorf("invalid number of %s headers", repeater.HeaderUpstream)
	}
	ans := []*Upstream{}
	for _, uri := range urls {
		u, err := repeater.NormalizeUpstream(uri)
		if err != nil {
			return nil, errors.New("invalid upstream")
		}
		if up := s.Config.Resolve(name, u); up != nil {
			ans = append(ans, up)
		}
	}
	return ans, nil
}

// result contains the file of the cache (fd) or the download in progress.
type result struct {
	status   string
	entry    *Entry
	fd       *os.File
	transfer *transfer
	err      error
}

func (r *result) close() {
	if r.fd != nil {
		r.fd.Close()
	}
	if r.transfer != nil {
		r.transfer.release()
	}
}

// retrieve returns the file of the first upstream that has it. An expired
// file is used only if it has the expected checksum and it isn't possible
// to refresh it.
func (s *Server) retrieve(name, file string, upstreams []*Upstream,
	sums map[string]string, prefetch bool) *result {

	var stale *result
	for _, u := range upstreams {
		e, fd := s.Cache.Open(name, u.Url.String(), file)
		if e == nil {
			continue
		}
		if e.Match(sums) && !u.Repo.Expired(file, e.Fetched) {
			if stale != nil {
				stale.close()
			}
			return &result{status: repeater.CacheHit, entry: e, fd: fd}
		}
		if e.Match(sums) && len(sums) > 0 && stale == nil {
			stale = &result{status: repeater.CacheStale, entry: e, fd: fd}
		} else {
			fd.Close()
		}
	}

	var ans error = errNotCached
	if prefetch || s.Config.Mode == ModeActive {
		ans = errNotFound
		for _, u := range upstreams {
			res := s.fetch(name, file, u, sums, prefetch)
			if res.err == nil {
				if stale != nil {
					stale.close()
				}
				return res
			}
			if ans == errNotFound {
				ans = res.err
			}
		}
	}

	if stale != nil {
		return stale
	}
	return &result{err: ans}
}

// fetch starts the download or uses the one in progress. For the clients it
// returns with the first response of the upstream, for the prefetch at the
// end of the download.
func (s *Server) fetch(name, file string, u *Upstream,
	sums map[string]string, prefetch bool) *result {

	t, err := s.join(name, file, u, sums)
	if err != nil {
		return &result{err: err}
	}
	if t == nil {
		// The file is been stored by another request.
		e, fd := s.Cache.Open(name, u.Url.String(), file)
		if e == nil {
			return &result{err: errNotFound}
		}
		return &result{status: repeater.CacheHit, entry: e, fd: fd}
	}

	res := &result{status: repeater.CacheMiss, transfer: t}
	if prefetch {
		res.entry, res.err = t.wait()
		if res.err == nil && !res.entry.Match(sums) {
			res.err = errMismatch
		}
	} else {
		res.err = t.waitStart()
	}
	if res.err != nil {
		res.close()
		return &result{err: res.err}
	}
	return res
}

// join returns the download in progress of the file or starts it. It
// returns nil if the file is available in the cache.
func (s *Server) join(name, file string, u *Upstream,
	sums map[string]string) (*transfer, error) {

	uri := u.Url.String()
	key := name + "\n" + uri + "\n" + file

	s.mutex.Lock()
	defer s.mutex.Unlock()

	if t, ok := s.transfers[key]; ok {
		t.acquire()
		return t, nil
	}

	if e := s.Cache.Get(name, uri, file); e != nil && !u.Repo.Expired(file, e.Fetched) {
		if e.Match(sums) {
			return nil, nil
		}
		if time.Since(e.Fetched) < minRefetch {
			return nil, errMismatch
		}
	}

	tmpFile, err := s.Cache.tempFile()
	if err != nil {
		return nil, err
	}
	t, err := newTransfer(tmpFile)
	if err != nil {
		os.Remove(tmpFile)
		return nil, err
	}
	t.name, t.file = name, file
	t.acquire()
	s.transfers[key] = t

	go func() {
		e, err := s.download(name, file, u, tmpFile, t)
		s.mutex.Lock()
		if err == nil && !t.discard {
			err = s.Cache.Store(e, tmpFile)
		}
		// The next requests use the file of the cache.
		if s.transfers[key] == t {
			delete(s.transfers, key)
		}
		s.mutex.Unlock()
		os.Remove(tmpFile)
		t.finish(e, err)
	}()
	return t, nil
}

// download retrieves the file from the upstream. The file is accepted also if
// it's different from the file expected by the client: the checksum received
// can't be used to choose the content of the cache.
func (s *Server) download(name, file string, u *Upstream,
	tmpFile string, tr *transfer) (*Entry, error) {

	node := specs.NewRestNode(u.Url.String(), u.Url.Host+u.Url.Path,
		u.Url.Scheme == "https")
	node.Schema = u.Url.Scheme

	service := specs.NewRestService(u.Url.String())
	service.Retries = s.Config.Client.Retries
	service.AddNode(node)
	service.RespValidatorCb = func(t *specs.RestTicket) (bool, error) {
		switch t.Response.StatusCode {
		case http.StatusOK:
			return true, nil
		case http.StatusNotFound:
			// Stop the retries: the file isn't available.
			t.Retries = t.Service.Retries
			return false, errNotFound
		default:
			return false, &upstreamError{code: t.Response.StatusCode}
		}
	}

	p := url.PathEscape(file)
	if u.Repo.EncodeUrl == nil || *u.Repo.EncodeUrl {
		p = strings.ReplaceAll(p, "+", "%2B")
	}

	rg := s.rg
	if u.Repo == s.Config.unknown {
		rg = s.rgUnknown
	}
	t := service.GetTicket()
	_, err := rg.CreateRequest(t, "GET", p)
	if err != nil {
		return nil, err
	}
	defer t.Rip()

	if val, ok := u.Repo.Auth["token"]; ok {
		t.Request.Header.Set("Authorization", "token "+val)
	} else if val, ok := u.Repo.Auth["basic"]; ok {
		t.Request.Header.Set("Authorization", "Basic "+val)
	}

	artefact, err := rg.DoDownloadWithOpts(t, tmpFile, &specs.DownloadOpts{
		Hashes: []string{specs.HashSha256, specs.HashSha512, specs.HashBlake2b},
		WriterCb: func(t *specs.RestTicket) (io.Writer, error) {
			tr.start(t.Response.ContentLength)
			return tr, nil
		},
	})
	if err != nil {
		return nil, err
	}

	return &Entry{
		Repository: name,
		Source:     u.Source,
		Upstream:   u.Url.String(),
		File:       file,
		Size:       artefact.Size,
		Checksums:  artefact.Checksums,
		Fetched:    time.Now(),
	}, nil
}
