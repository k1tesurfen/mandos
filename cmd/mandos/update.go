package main

// `mandos version` mentions a newer release on stderr — at most one GitHub request a
// day (cached), 2 s timeout, silent when offline or when there is no release yet.
// MANDOS_NO_UPDATE_CHECK=1 turns it off (tests). Never touches stdout.

import (
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

const releasesAPI = "https://api.github.com/repos/k1tesurfen/mandos/releases/latest"

func updateHint() {
	if os.Getenv("MANDOS_NO_UPDATE_CHECK") != "" {
		return
	}
	latest := latestRelease()
	if latest != "" && newerVersion(latest, version) {
		fmt.Fprintf(os.Stderr, "mandos: version %s is available — update in the mandos app, or: curl -fsSL https://github.com/k1tesurfen/mandos/releases/latest/download/install.sh | bash\n", latest)
	}
}

// latestRelease returns the newest released version ("" when unknown), cached a day.
func latestRelease() string {
	dir, err := os.UserCacheDir()
	if err != nil {
		return ""
	}
	cache := filepath.Join(dir, "mandos", "latest-release")
	if fi, err := os.Stat(cache); err == nil && time.Since(fi.ModTime()) < 24*time.Hour {
		b, _ := os.ReadFile(cache)
		return strings.TrimSpace(string(b))
	}
	c := http.Client{Timeout: 2 * time.Second}
	req, _ := http.NewRequest("GET", releasesAPI, nil)
	req.Header.Set("Accept", "application/vnd.github+json")
	req.Header.Set("User-Agent", "mandos/"+version)
	resp, err := c.Do(req)
	if err != nil {
		return "" // offline: try again next time
	}
	defer resp.Body.Close()
	var r struct {
		Tag string `json:"tag_name"`
	}
	if resp.StatusCode == http.StatusOK {
		_ = json.NewDecoder(resp.Body).Decode(&r)
	}
	v := strings.TrimPrefix(r.Tag, "v")
	_ = os.MkdirAll(filepath.Dir(cache), 0o755)
	_ = os.WriteFile(cache, []byte(v+"\n"), 0o644) // also caches "no release yet"
	return v
}

// newerVersion reports whether a > b for dotted numeric versions ("0.10.0" > "0.9.1").
func newerVersion(a, b string) bool {
	pa, pb := strings.Split(a, "."), strings.Split(b, ".")
	for i := 0; i < len(pa) || i < len(pb); i++ {
		var x, y int
		if i < len(pa) {
			x, _ = strconv.Atoi(pa[i])
		}
		if i < len(pb) {
			y, _ = strconv.Atoi(pb[i])
		}
		if x != y {
			return x > y
		}
	}
	return false
}
