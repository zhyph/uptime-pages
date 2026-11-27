// Command uptime-pages checks a list of URLs and renders a static status page
// with history, meant to run on a schedule and publish to GitHub Pages.
package main

import (
	"bufio"
	_ "embed"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"html/template"
	"io/fs"
	"log"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

//go:embed index.html.tmpl
var indexTmpl string

type Result struct {
	Time time.Time `json:"t"`
	Up   bool      `json:"up"`
	Ms   int64     `json:"ms"`
	Code int       `json:"code,omitempty"`
}

// History maps a URL to its results, oldest first.
type History map[string][]Result

func check(client *http.Client, url string) Result {
	start := time.Now()
	resp, err := client.Get(url)
	r := Result{Time: start.UTC(), Ms: time.Since(start).Milliseconds()}
	if err != nil {
		return r
	}
	resp.Body.Close()
	r.Code = resp.StatusCode
	r.Up = resp.StatusCode < 400
	return r
}

// checkAll runs every check concurrently and returns results in input order.
func checkAll(client *http.Client, urls []string) []Result {
	out := make([]Result, len(urls))
	var wg sync.WaitGroup
	for i, u := range urls {
		wg.Go(func() { out[i] = check(client, u) })
	}
	wg.Wait()
	return out
}

func uptime(rs []Result) float64 {
	if len(rs) == 0 {
		return 0
	}
	up := 0
	for _, r := range rs {
		if r.Up {
			up++
		}
	}
	return 100 * float64(up) / float64(len(rs))
}

func readSites(path string) ([]string, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	var urls []string
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if line != "" && !strings.HasPrefix(line, "#") {
			urls = append(urls, line)
		}
	}
	return urls, sc.Err()
}

func loadHistory(path string) (History, error) {
	h := History{}
	b, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return h, nil
	}
	if err != nil {
		return nil, err
	}
	return h, json.Unmarshal(b, &h)
}

// update appends new results, trims each series to keep, and drops sites no longer listed.
func update(old History, urls []string, results []Result, keep int) History {
	h := History{}
	for i, u := range urls {
		rs := append(old[u], results[i])
		if len(rs) > keep {
			rs = rs[len(rs)-keep:]
		}
		h[u] = rs
	}
	return h
}

type siteView struct {
	URL     string
	Host    string
	Status  string
	Class   string
	Resp    string
	Uptime  string
	Results []Result
	Pad     int // empty history slots before the first result
}

// status maps a check to its board label: down is CANCELLED, up but slow is DELAYED.
func status(r Result, slow time.Duration) (label, class string) {
	switch {
	case !r.Up:
		return "CANCELLED", "down"
	case time.Duration(r.Ms)*time.Millisecond > slow:
		return "DELAYED", "slow"
	default:
		return "ON TIME", "up"
	}
}

// tiles uppercases s and fits it into exactly n flap tiles, truncating or padding with blanks.
func tiles(s string, n int, alignRight bool) []string {
	r := []rune(strings.ToUpper(s))
	if len(r) > n {
		r = r[:n]
	}
	out := make([]string, n)
	for i := range out {
		out[i] = " "
	}
	pad := 0
	if alignRight {
		pad = n - len(r)
	}
	for i, c := range r {
		out[pad+i] = string(c)
	}
	return out
}

func hostOf(raw string) string {
	u, err := url.Parse(raw)
	if err != nil || u.Host == "" {
		return raw
	}
	return strings.TrimPrefix(u.Host, "www.") + strings.TrimSuffix(u.Path, "/")
}

func render(path string, urls []string, h History, bars int, slow time.Duration, repo string) error {
	tmpl, err := template.New("index").Funcs(template.FuncMap{"tiles": tiles}).Parse(indexTmpl)
	if err != nil {
		return err
	}
	views := make([]siteView, 0, len(urls))
	onTime := 0
	for _, u := range urls {
		rs := h[u]
		last := rs[len(rs)-1]
		recent := rs[max(0, len(rs)-bars):]
		label, class := status(last, slow)
		if class == "up" {
			onTime++
		}
		resp := "--"
		if last.Up || last.Code != 0 {
			resp = fmt.Sprintf("%dMS", last.Ms)
		}
		views = append(views, siteView{
			URL:     u,
			Host:    hostOf(u),
			Status:  label,
			Class:   class,
			Resp:    resp,
			Uptime:  fmt.Sprintf("%.1f%%", uptime(rs)),
			Results: recent,
			Pad:     bars - len(recent),
		})
	}
	f, err := os.Create(path)
	if err != nil {
		return err
	}
	defer f.Close()
	now := time.Now().UTC()
	return tmpl.Execute(f, map[string]any{
		"Sites":      views,
		"OnTime":     onTime,
		"Clock":      now.Format("15:04"),
		"Updated":    now.Format(time.RFC1123),
		"UpdatedISO": now.Format(time.RFC3339),
		"SlowMs":     slow.Milliseconds(),
		"Repo":       repo,
	})
}

func main() {
	sites := flag.String("sites", "sites.txt", "file with one URL per line")
	out := flag.String("out", "site", "output directory (history.json is read from and written here)")
	keep := flag.Int("keep", 672, "results kept per site (672 = 7 days at 15 min)")
	timeout := flag.Duration("timeout", 10*time.Second, "per-request timeout")
	slow := flag.Duration("slow", time.Second, "responses slower than this show as DELAYED")
	flag.Parse()

	urls, err := readSites(*sites)
	if err != nil {
		log.Fatal(err)
	}
	histPath := filepath.Join(*out, "history.json")
	old, err := loadHistory(histPath)
	if err != nil {
		log.Fatal(err)
	}

	client := &http.Client{Timeout: *timeout}
	h := update(old, urls, checkAll(client, urls), *keep)

	if err := os.MkdirAll(*out, 0o755); err != nil {
		log.Fatal(err)
	}
	b, err := json.Marshal(h)
	if err != nil {
		log.Fatal(err)
	}
	if err := os.WriteFile(histPath, b, 0o644); err != nil {
		log.Fatal(err)
	}
	if err := render(filepath.Join(*out, "index.html"), urls, h, 96, *slow, os.Getenv("GITHUB_REPOSITORY")); err != nil {
		log.Fatal(err)
	}
	for _, u := range urls {
		last := h[u][len(h[u])-1]
		log.Printf("%-40s up=%v code=%d %dms", u, last.Up, last.Code, last.Ms)
	}
}
