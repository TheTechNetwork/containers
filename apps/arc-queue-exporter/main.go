// arc-queue-exporter lists the GitHub Actions jobs that are waiting for one of
// our self-hosted runner scale sets and serves them as Prometheus metrics, so a
// dashboard can show each waiting job and its place in the queue.
//
// It uses the same GitHub App as the scale sets (it needs Actions: Read on
// repositories) and only the Go standard library. Conditional requests with
// ETags keep it within the API rate limit: a 304 does not count against it.
package main

import (
	"crypto"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"os"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

// Config is the JSON file named by CONFIG_FILE.
type Config struct {
	AppID          string   `json:"app_id"` // numeric ID or client ID
	PrivateKeyFile string   `json:"private_key_file"`
	Targets        []Target `json:"targets"`
}

// Target is one installation of the App: an org, or one repo of it, and our
// scale sets there.
type Target struct {
	Owner          string     `json:"owner"`
	Repo           string     `json:"repo,omitempty"`
	InstallationID int64      `json:"installation_id"`
	ScaleSets      []ScaleSet `json:"scale_sets"`
}

// ScaleSet is one runner scale set and the runs-on labels that reach it.
type ScaleSet struct {
	Name   string   `json:"name"`
	Labels []string `json:"labels"`
}

type job struct {
	Owner, Repo, Workflow, Name, ScaleSet, URL, Status string
	RunID, JobID                                       int64
	Created                                            time.Time
}

// Repos checked at once in a poll.
const parallel = 16

type cached struct {
	etag string
	body []byte
}

type exporter struct {
	cfg    Config
	key    *rsa.PrivateKey
	client *http.Client
	api    string

	mu       sync.Mutex
	tokens   map[int64]tokenEntry
	cache    map[string]cached
	jobs     []job
	lastPoll time.Time
	errors   map[string]int64
	rate     map[string]int64
}

type tokenEntry struct {
	token   string
	expires time.Time
}

func main() {
	slog.SetDefault(slog.New(slog.NewJSONHandler(os.Stdout, nil)))
	cfgFile := envOr("CONFIG_FILE", "/config/config.json")
	interval, err := time.ParseDuration(envOr("POLL_INTERVAL", "30s"))
	if err != nil {
		fatal("POLL_INTERVAL", err)
	}
	raw, err := os.ReadFile(cfgFile)
	if err != nil {
		fatal("read config", err)
	}
	var cfg Config
	if err := json.Unmarshal(raw, &cfg); err != nil {
		fatal("parse config", err)
	}
	keyPEM, err := os.ReadFile(cfg.PrivateKeyFile)
	if err != nil {
		fatal("read private key", err)
	}
	key, err := parseKey(keyPEM)
	if err != nil {
		fatal("parse private key", err)
	}
	e := &exporter{
		cfg:    cfg,
		key:    key,
		client: &http.Client{Timeout: 30 * time.Second},
		api:    envOr("GITHUB_API_URL", "https://api.github.com"),
		tokens: map[int64]tokenEntry{},
		cache:  map[string]cached{},
		errors: map[string]int64{},
		rate:   map[string]int64{},
	}
	go func() {
		for {
			e.poll()
			time.Sleep(interval)
		}
	}()
	http.HandleFunc("/metrics", e.metrics)
	http.HandleFunc("/healthz", func(w http.ResponseWriter, _ *http.Request) { io.WriteString(w, "ok\n") })
	addr := envOr("LISTEN_ADDRESS", ":8080")
	slog.Info("listening", "addr", addr, "targets", len(cfg.Targets))
	fatal("serve", http.ListenAndServe(addr, nil))
}

func envOr(name, def string) string {
	if v := os.Getenv(name); v != "" {
		return v
	}
	return def
}

func fatal(msg string, err error) {
	slog.Error(msg, "err", err)
	os.Exit(1)
}

func parseKey(b []byte) (*rsa.PrivateKey, error) {
	block, _ := pem.Decode(b)
	if block == nil {
		return nil, errors.New("no PEM block")
	}
	if k, err := x509.ParsePKCS1PrivateKey(block.Bytes); err == nil {
		return k, nil
	}
	k, err := x509.ParsePKCS8PrivateKey(block.Bytes)
	if err != nil {
		return nil, err
	}
	rk, ok := k.(*rsa.PrivateKey)
	if !ok {
		return nil, errors.New("not an RSA key")
	}
	return rk, nil
}

func (e *exporter) jwt() (string, error) {
	now := time.Now()
	enc := base64.RawURLEncoding
	header := enc.EncodeToString([]byte(`{"alg":"RS256","typ":"JWT"}`))
	claims, _ := json.Marshal(map[string]any{
		"iat": now.Add(-60 * time.Second).Unix(),
		"exp": now.Add(9 * time.Minute).Unix(),
		"iss": e.cfg.AppID,
	})
	signing := header + "." + enc.EncodeToString(claims)
	sum := sha256.Sum256([]byte(signing))
	sig, err := rsa.SignPKCS1v15(rand.Reader, e.key, crypto.SHA256, sum[:])
	if err != nil {
		return "", err
	}
	return signing + "." + enc.EncodeToString(sig), nil
}

func (e *exporter) token(installation int64) (string, error) {
	e.mu.Lock()
	t, ok := e.tokens[installation]
	e.mu.Unlock()
	if ok && time.Until(t.expires) > 5*time.Minute {
		return t.token, nil
	}
	j, err := e.jwt()
	if err != nil {
		return "", err
	}
	req, _ := http.NewRequest(http.MethodPost, fmt.Sprintf("%s/app/installations/%d/access_tokens", e.api, installation), nil)
	req.Header.Set("Authorization", "Bearer "+j)
	req.Header.Set("Accept", "application/vnd.github+json")
	resp, err := e.client.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(resp.Body)
	if resp.StatusCode != http.StatusCreated {
		return "", fmt.Errorf("installation token: %s: %s", resp.Status, truncate(body))
	}
	var out struct {
		Token     string    `json:"token"`
		ExpiresAt time.Time `json:"expires_at"`
	}
	if err := json.Unmarshal(body, &out); err != nil {
		return "", err
	}
	e.mu.Lock()
	e.tokens[installation] = tokenEntry{out.Token, out.ExpiresAt}
	e.mu.Unlock()
	return out.Token, nil
}

// get fetches a GitHub API path with the installation's token. A 304 returns
// the cached body.
func (e *exporter) get(t Target, path string, out any) error {
	tok, err := e.token(t.InstallationID)
	if err != nil {
		return err
	}
	url := e.api + path
	req, _ := http.NewRequest(http.MethodGet, url, nil)
	req.Header.Set("Authorization", "Bearer "+tok)
	req.Header.Set("Accept", "application/vnd.github+json")
	req.Header.Set("X-GitHub-Api-Version", "2022-11-28")
	e.mu.Lock()
	c, hit := e.cache[url]
	e.mu.Unlock()
	if hit {
		req.Header.Set("If-None-Match", c.etag)
	}
	resp, err := e.client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if r, err := strconv.ParseInt(resp.Header.Get("X-RateLimit-Remaining"), 10, 64); err == nil {
		e.mu.Lock()
		e.rate[t.Owner] = r
		e.mu.Unlock()
	}
	var body []byte
	switch {
	case resp.StatusCode == http.StatusNotModified && hit:
		body = c.body
	case resp.StatusCode == http.StatusOK:
		body, err = io.ReadAll(resp.Body)
		if err != nil {
			return err
		}
		if etag := resp.Header.Get("ETag"); etag != "" {
			e.mu.Lock()
			e.cache[url] = cached{etag, body}
			e.mu.Unlock()
		}
	default:
		b, _ := io.ReadAll(resp.Body)
		return fmt.Errorf("GET %s: %s: %s", path, resp.Status, truncate(b))
	}
	return json.Unmarshal(body, out)
}

func truncate(b []byte) string {
	s := strings.TrimSpace(string(b))
	if len(s) > 200 {
		s = s[:200]
	}
	return s
}

type repo struct {
	Name     string `json:"name"`
	Archived bool   `json:"archived"`
	Disabled bool   `json:"disabled"`
}

func (e *exporter) repos(t Target) ([]string, error) {
	if t.Repo != "" {
		return []string{t.Repo}, nil
	}
	var names []string
	for page := 1; ; page++ {
		var out struct {
			Repositories []repo `json:"repositories"`
		}
		if err := e.get(t, fmt.Sprintf("/installation/repositories?per_page=100&page=%d", page), &out); err != nil {
			return nil, err
		}
		for _, r := range out.Repositories {
			if !r.Archived && !r.Disabled {
				names = append(names, r.Name)
			}
		}
		if len(out.Repositories) < 100 {
			return names, nil
		}
	}
}

type run struct {
	ID   int64  `json:"id"`
	Name string `json:"name"`
}

type apiJob struct {
	ID        int64     `json:"id"`
	RunID     int64     `json:"run_id"`
	Name      string    `json:"name"`
	Status    string    `json:"status"`
	Labels    []string  `json:"labels"`
	HTMLURL   string    `json:"html_url"`
	CreatedAt time.Time `json:"created_at"`
	Workflow  string    `json:"workflow_name"`
}

// waiting returns the jobs of one repo that wait for one of t's labels.
func (e *exporter) waiting(t Target, name string) ([]job, error) {
	var runs []run
	// A queued job can sit in a run that is already in progress.
	for _, status := range []string{"queued", "in_progress"} {
		var out struct {
			Runs []run `json:"workflow_runs"`
		}
		if err := e.get(t, fmt.Sprintf("/repos/%s/%s/actions/runs?status=%s&per_page=100", t.Owner, name, status), &out); err != nil {
			return nil, err
		}
		runs = append(runs, out.Runs...)
	}
	var jobs []job
	for _, r := range runs {
		var out struct {
			Jobs []apiJob `json:"jobs"`
		}
		if err := e.get(t, fmt.Sprintf("/repos/%s/%s/actions/runs/%d/jobs?filter=latest&per_page=100", t.Owner, name, r.ID), &out); err != nil {
			return nil, err
		}
		for _, j := range out.Jobs {
			if j.Status != "queued" && j.Status != "pending" {
				continue
			}
			scaleSet := ""
			for _, s := range t.ScaleSets {
				if slices.ContainsFunc(j.Labels, func(l string) bool { return slices.Contains(s.Labels, l) }) {
					scaleSet = s.Name
					break
				}
			}
			if scaleSet == "" {
				continue
			}
			wf := j.Workflow
			if wf == "" {
				wf = r.Name
			}
			jobs = append(jobs, job{
				Owner: t.Owner, Repo: name, Workflow: wf, Name: j.Name, ScaleSet: scaleSet,
				URL: j.HTMLURL, Status: j.Status, RunID: j.RunID, JobID: j.ID, Created: j.CreatedAt,
			})
		}
	}
	return jobs, nil
}

// poll lists every repo's waiting jobs, PARALLEL repos at a time: one after
// another, a poll of a few hundred repos takes minutes.
func (e *exporter) poll() {
	began := time.Now()
	type work struct {
		t    Target
		repo string
	}
	var queue []work
	errs := map[string]int64{}
	for _, t := range e.cfg.Targets {
		names, err := e.repos(t)
		if err != nil {
			slog.Warn("list repositories", "owner", t.Owner, "err", err)
			errs[t.Owner]++
			continue
		}
		for _, n := range names {
			queue = append(queue, work{t, n})
		}
	}
	var (
		mu  sync.Mutex
		all []job
		wg  sync.WaitGroup
	)
	sem := make(chan struct{}, parallel)
	for _, w := range queue {
		wg.Add(1)
		sem <- struct{}{}
		go func(w work) {
			defer wg.Done()
			defer func() { <-sem }()
			jobs, err := e.waiting(w.t, w.repo)
			mu.Lock()
			defer mu.Unlock()
			if err != nil {
				slog.Warn("list jobs", "owner", w.t.Owner, "repo", w.repo, "err", err)
				errs[w.t.Owner]++
				return
			}
			all = append(all, jobs...)
		}(w)
	}
	wg.Wait()
	sort.Slice(all, func(i, j int) bool { return all[i].Created.Before(all[j].Created) })
	e.mu.Lock()
	e.jobs = all
	e.lastPoll = time.Now()
	for k, v := range errs {
		e.errors[k] += v
	}
	e.mu.Unlock()
	slog.Info("polled", "repos", len(queue), "waiting", len(all), "took", time.Since(began).Round(time.Millisecond).String())
}

func esc(s string) string {
	return strings.NewReplacer(`\`, `\\`, `"`, `\"`, "\n", `\n`).Replace(s)
}

func (e *exporter) metrics(w http.ResponseWriter, _ *http.Request) {
	e.mu.Lock()
	defer e.mu.Unlock()
	now := time.Now()
	w.Header().Set("Content-Type", "text/plain; version=0.0.4")
	// Jobs are sorted oldest first, so a job's place in its scale set's line
	// is one more than the jobs before it there.
	position := make([]int, len(e.jobs))
	count := map[string]int{}
	for i, j := range e.jobs {
		count[j.ScaleSet]++
		position[i] = count[j.ScaleSet]
	}
	series := func(j job) string {
		return fmt.Sprintf("owner=\"%s\",repository=\"%s\",workflow=\"%s\",job_name=\"%s\",scale_set=\"%s\",status=\"%s\",run_id=\"%d\",job_id=\"%d\",url=\"%s\"",
			esc(j.Owner), esc(j.Owner+"/"+j.Repo), esc(j.Workflow), esc(j.Name), esc(j.ScaleSet), esc(j.Status), j.RunID, j.JobID, esc(j.URL))
	}
	fmt.Fprintln(w, "# HELP arc_queue_job_wait_seconds Seconds a job has waited for one of our runners; one series per waiting job.")
	fmt.Fprintln(w, "# TYPE arc_queue_job_wait_seconds gauge")
	for _, j := range e.jobs {
		fmt.Fprintf(w, "arc_queue_job_wait_seconds{%s} %.0f\n", series(j), now.Sub(j.Created).Seconds())
	}
	fmt.Fprintln(w, "# HELP arc_queue_job_position A waiting job's place in its scale set's queue, 1 being next.")
	fmt.Fprintln(w, "# TYPE arc_queue_job_position gauge")
	for i, j := range e.jobs {
		fmt.Fprintf(w, "arc_queue_job_position{%s} %d\n", series(j), position[i])
	}
	var sets, owners []string
	for _, t := range e.cfg.Targets {
		owners = append(owners, t.Owner)
		for _, s := range t.ScaleSets {
			sets = append(sets, s.Name)
		}
	}
	slices.Sort(sets)
	sets = slices.Compact(sets)
	slices.Sort(owners)
	owners = slices.Compact(owners)
	fmt.Fprintln(w, "# HELP arc_queue_jobs Jobs waiting for each scale set.")
	fmt.Fprintln(w, "# TYPE arc_queue_jobs gauge")
	for _, s := range sets {
		fmt.Fprintf(w, "arc_queue_jobs{scale_set=\"%s\"} %d\n", esc(s), count[s])
	}
	fmt.Fprintln(w, "# HELP arc_queue_last_poll_timestamp_seconds When the last poll of GitHub finished.")
	fmt.Fprintln(w, "# TYPE arc_queue_last_poll_timestamp_seconds gauge")
	fmt.Fprintf(w, "arc_queue_last_poll_timestamp_seconds %d\n", e.lastPoll.Unix())
	fmt.Fprintln(w, "# HELP arc_queue_poll_errors_total GitHub API errors while polling, by owner.")
	fmt.Fprintln(w, "# TYPE arc_queue_poll_errors_total counter")
	for _, o := range owners {
		fmt.Fprintf(w, "arc_queue_poll_errors_total{owner=\"%s\"} %d\n", esc(o), e.errors[o])
	}
	fmt.Fprintln(w, "# HELP arc_queue_rate_limit_remaining GitHub API requests left in the current hour, by owner.")
	fmt.Fprintln(w, "# TYPE arc_queue_rate_limit_remaining gauge")
	for _, o := range owners {
		if r, ok := e.rate[o]; ok {
			fmt.Fprintf(w, "arc_queue_rate_limit_remaining{owner=\"%s\"} %d\n", esc(o), r)
		}
	}
}
