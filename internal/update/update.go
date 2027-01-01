// Package update tells the user when a newer Actilo is out. It asks GitHub for
// the latest release at most once a day, sends nothing about the user, and
// never downloads or installs anything.
package update

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"
)

const (
	latestURL = "https://api.github.com/repos/HosniBelfeki/actilo/releases/latest"
	// PageURL is where the user gets the new version.
	PageURL = "https://github.com/HosniBelfeki/actilo/releases/latest"

	every = 24 * time.Hour
)

// Checker remembers the last answer in a small file, so opening Actilo ten
// times a day asks once. A nil Checker never asks.
type Checker struct {
	current string
	file    string
	url     string
	client  *http.Client
	mu      sync.Mutex
}

// Enabled reports whether the user allows the check (ACTILO_UPDATE_CHECK=off
// turns it off).
func Enabled() bool {
	switch strings.ToLower(strings.TrimSpace(os.Getenv("ACTILO_UPDATE_CHECK"))) {
	case "off", "0", "false", "no":
		return false
	}
	return true
}

// New returns a checker for this version, or nil when the check is off.
func New(current, dataDir string) *Checker {
	if !Enabled() {
		return nil
	}
	return &Checker{current: current, file: filepath.Join(dataDir, "update.json"), url: latestURL, client: &http.Client{Timeout: 10 * time.Second}}
}

type saved struct {
	Checked time.Time `json:"checked"`
	Latest  string    `json:"latest"`
}

// Newer returns the latest version when it is newer than this one, else "".
// Without a connection it answers from the last check and stays quiet.
func (c *Checker) Newer(ctx context.Context) string {
	if c == nil {
		return ""
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	var last saved
	if data, err := os.ReadFile(c.file); err == nil {
		_ = json.Unmarshal(data, &last)
	}
	if age := time.Since(last.Checked); age > every || age < 0 {
		if v, err := c.ask(ctx); err == nil {
			last.Latest = v
		}
		// A failed check also counts: no connection must not mean a request
		// each time the menu opens.
		last.Checked = time.Now().UTC()
		if data, err := json.Marshal(last); err == nil && os.MkdirAll(filepath.Dir(c.file), 0o700) == nil {
			_ = os.WriteFile(c.file, data, 0o600)
		}
	}
	if newer(last.Latest, c.current) {
		return last.Latest
	}
	return ""
}

func (c *Checker) ask(ctx context.Context) (string, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.url, nil)
	if err != nil {
		return "", err
	}
	req.Header.Set("User-Agent", "Actilo")
	req.Header.Set("Accept", "application/vnd.github+json")
	res, err := c.client.Do(req)
	if err != nil {
		return "", err
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		return "", fmt.Errorf("HTTP %d", res.StatusCode)
	}
	var out struct {
		Tag string `json:"tag_name"`
	}
	if err := json.NewDecoder(io.LimitReader(res.Body, 1<<20)).Decode(&out); err != nil {
		return "", err
	}
	v := strings.TrimPrefix(out.Tag, "v")
	if parts(v) == nil {
		return "", fmt.Errorf("unexpected version")
	}
	return v, nil
}

var plain = regexp.MustCompile(`^(\d{1,6})\.(\d{1,6})\.(\d{1,6})$`)

// parts splits "1.2.3". Test versions such as "1.2.3-rc1" give nil: people who
// run one know where to find the next.
func parts(v string) []int {
	m := plain.FindStringSubmatch(v)
	if m == nil {
		return nil
	}
	out := make([]int, 3)
	for i := range out {
		out[i], _ = strconv.Atoi(m[i+1])
	}
	return out
}

func newer(a, b string) bool {
	x, y := parts(a), parts(b)
	if x == nil || y == nil {
		return false
	}
	for i := range x {
		if x[i] != y[i] {
			return x[i] > y[i]
		}
	}
	return false
}
