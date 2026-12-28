/*
Copyright © 2019-2026 Macaroni OS Linux
See AUTHORS and LICENSE for the license details and contributors.
*/
package repeater

import (
	"strings"
	"testing"

	"github.com/macaroni-os/anise/pkg/config"
)

func TestMatchUrl(t *testing.T) {
	for _, test := range []struct {
		pattern, url string
		match        bool
	}{
		{"https://cdn.org/repo", "https://cdn.org/repo", true},
		{"https://cdn.org/repo/", "https://CDN.org:443/repo/sub/", true},
		{"https://cdn.org/repo", "https://cdn.org/repo2", false},
		{"https://cdn.org/repo", "http://cdn.org/repo", false},
		{"https://cdn.org/repo", "https://cdn.org:8080/repo", false},
		{"https://*.cdn.org", "https://a.cdn.org/repo", true},
		{"https://*.cdn.org", "https://cdn.org/repo", false},
		{"https://*.cdn.org", "https://a.cdn.org.evil.com/repo", false},
		{"https://*", "https://cdn.org/repo", true},
		{"cdn.org", "https://cdn.org/repo", false},
	} {
		u, err := NormalizeUpstream(test.url)
		if err != nil {
			t.Fatalf("%s: %s", test.url, err)
		}
		if MatchUrl(test.pattern, u) != test.match {
			t.Errorf("%s with %s: expected %v", test.pattern, test.url, test.match)
		}
	}
}

func TestNormalizeUpstreamInvalid(t *testing.T) {
	for _, uri := range []string{
		"file:///etc", "https://", "https://user:pass@cdn.org/repo",
		"https://cdn.org/repo/../private", "https://cdn.org/repo%2f..%2fprivate",
		"https://cdn.org/repo?a=1", "https://cdn.org//repo",
	} {
		if _, err := NormalizeUpstream(uri); err == nil {
			t.Errorf("url %s accepted", uri)
		}
	}
}

func TestValidFile(t *testing.T) {
	for name, valid := range map[string]bool{
		"a-test-1.0+2.package.tar.zst": true,
		"repository.yaml":              true,
		"":                             false,
		"..":                           false,
		".hidden":                      false,
		"a/b":                          false,
		"a?b":                          false,
	} {
		if ValidFile(name) != valid {
			t.Errorf("%q: expected %v", name, valid)
		}
	}
}

func TestChecksums(t *testing.T) {
	sum := strings.Repeat("ab", 32)
	v := FormatChecksums(map[string]string{"sha256": sum, "md5": "1"})
	if v != "sha256="+sum {
		t.Errorf("unexpected value %s", v)
	}
	sums, err := ParseChecksums(v)
	if err != nil || sums["sha256"] != sum {
		t.Errorf("unexpected checksums %v: %v", sums, err)
	}
	for _, v := range []string{"md5=ab", "sha256=ab", "sha256", "sha256=" + sum + ",x"} {
		if _, err := ParseChecksums(v); err == nil {
			t.Errorf("value %s accepted", v)
		}
	}
}

func TestValidateRepeater(t *testing.T) {
	insecure := config.AniseRepeaterTls{InsecureSkipVerify: true}
	all := []string{"*"}
	for name, test := range map[string]struct {
		r     config.AniseRepeater
		valid bool
	}{
		"system CAs":       {config.AniseRepeater{Repositories: all, Url: "https://a"}, true},
		"relaxed":          {config.AniseRepeater{Repositories: all, Url: "https://a", Validation: "relaxed"}, true},
		"insecure strict":  {config.AniseRepeater{Repositories: all, Url: "https://a", Tls: insecure}, true},
		"insecure relaxed": {config.AniseRepeater{Repositories: all, Url: "https://a", Validation: "relaxed", Tls: insecure}, false},
		"insecure token":   {config.AniseRepeater{Repositories: all, Url: "https://a", Token: "t", Tls: insecure}, false},
		"http":             {config.AniseRepeater{Repositories: all, Url: "http://a"}, false},
		"http insecure":    {config.AniseRepeater{Repositories: all, Url: "http://a", Tls: insecure}, true},
		"wrong validation": {config.AniseRepeater{Repositories: all, Url: "https://a", Validation: "none"}, false},
		"cert without key": {config.AniseRepeater{Repositories: all, Url: "https://a", Tls: config.AniseRepeaterTls{Cert: "a"}}, false},
		"no repositories":  {config.AniseRepeater{Url: "https://a"}, false},
		"wrong repository": {config.AniseRepeater{Repositories: []string{"a["}, Url: "https://a"}, false},
	} {
		if err := test.r.Validate(); (err == nil) != test.valid {
			t.Errorf("%s: unexpected result %v", name, err)
		}
	}
}

func TestHasRepository(t *testing.T) {
	for _, test := range []struct {
		pattern, name string
		expected      bool
	}{
		{"*", "main", true}, {"*", "org/main", true},
		{"main", "main", true}, {"main", "main2", false},
		{"macaroni-*", "macaroni-commons", true}, {"macaroni-*", "mydevel", false},
	} {
		r := config.AniseRepeater{Repositories: []string{"other", test.pattern}}
		if r.HasRepository(test.name) != test.expected {
			t.Errorf("%s with %s: expected %v", test.name, test.pattern, test.expected)
		}
	}
}
