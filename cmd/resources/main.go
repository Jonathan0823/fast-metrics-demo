// Command resources measures the memory and CPU the API needs for each mode.
// For every case it starts a fresh API process, so one case cannot leave memory
// behind for the next. It prints a Markdown table for each range and runs on
// Linux only, as it reads /proc.
package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"
)

const defaultModes = "raw,daily,lttb,stream,packed"

// knownModes are the modes the page shows. timescale needs its own table.
var knownModes = []string{"raw", "daily", "lttb", "stream", "packed", "timescale"}

const day = 24 * time.Hour

type config struct {
	users, days             []int
	modes                   []string
	requests                int
	container, containerCLI string
}

func main() {
	// ctx is cancelled by Ctrl+C.
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	err := run(ctx, os.Args[1:], os.Stdout, os.Stderr)
	if err != nil && !errors.Is(err, flag.ErrHelp) {
		if ctx.Err() != nil {
			err = errors.New("interrupted, no results")
		}
		fmt.Fprintln(os.Stderr, "error:", err)
		os.Exit(1)
	}
}

// parseFlags reads and checks the command line.
func parseFlags(args []string, stderr io.Writer) (config, error) {
	var c config
	var users, days, modes string
	flags := flag.NewFlagSet("resources", flag.ContinueOnError)
	flags.SetOutput(stderr)
	flags.StringVar(&users, "users", "1,10", "numbers of concurrent users, comma separated")
	flags.StringVar(&days, "days", "30", "ranges in days, comma separated")
	flags.StringVar(&modes, "modes", defaultModes, "modes to measure, comma separated: "+strings.Join(knownModes, ", "))
	flags.IntVar(&c.requests, "requests", 100, "measured requests per case, shared by the users")
	flags.StringVar(&c.container, "container", "", "PostgreSQL container, to also measure its CPU")
	flags.StringVar(&c.containerCLI, "container-tool", "podman", "command that runs in the container")
	if err := flags.Parse(args); err != nil {
		return c, err
	}
	if flags.NArg() > 0 {
		return c, fmt.Errorf("unexpected argument %q", flags.Arg(0))
	}
	if c.requests < 1 {
		return c, errors.New("-requests must be at least 1")
	}
	for _, mode := range strings.Split(modes, ",") {
		mode = strings.TrimSpace(mode)
		if !slices.Contains(knownModes, mode) || slices.Contains(c.modes, mode) {
			return c, fmt.Errorf("-modes must be different names out of %s", strings.Join(knownModes, ", "))
		}
		c.modes = append(c.modes, mode)
	}
	var err error
	if c.users, err = parseList("-users", users); err != nil {
		return c, err
	}
	c.days, err = parseList("-days", days)
	return c, err
}

// parseList reads different positive whole numbers, like "1,10".
func parseList(name, text string) (list []int, err error) {
	for _, part := range strings.Split(text, ",") {
		n, err := strconv.Atoi(strings.TrimSpace(part))
		if err != nil || n < 1 || slices.Contains(list, n) {
			return nil, fmt.Errorf("%s must be different positive whole numbers, like 1,10", name)
		}
		list = append(list, n)
	}
	return list, nil
}

// info is the reply of /api/info.
type info struct {
	Dataset struct {
		Start time.Time `json:"start"`
		End   time.Time `json:"end"` // excluded
	} `json:"dataset"`
	Servers []struct {
		ID int32 `json:"id"`
	} `json:"servers"`
}

// run measures every case, then writes the whole report at once, so a failure
// or Ctrl+C leaves no partial table.
func run(ctx context.Context, args []string, stdout, stderr io.Writer) error {
	cfg, err := parseFlags(args, stderr)
	if err != nil {
		return err
	}
	if runtime.GOOS != "linux" {
		return fmt.Errorf("resources reads /proc, so it runs on Linux only, not %s", runtime.GOOS)
	}

	dir, err := os.MkdirTemp("", "resources-*")
	if err != nil {
		return err
	}
	defer os.RemoveAll(dir)
	binary := filepath.Join(dir, "api")
	fmt.Fprintln(stderr, "building the API")
	if out, err := exec.CommandContext(ctx, "go", "build", "-o", binary, "./cmd/api").CombinedOutput(); err != nil {
		return fmt.Errorf("go build ./cmd/api (run from the project's root): %w\n%s", err, out)
	}

	var report strings.Builder
	fmt.Fprintf(&report, "Settings: metric cpu, %d requests per case, a fresh API process for each.\n\n", cfg.requests)
	fmt.Fprintf(&report, "Machine: %s, %s/%s, %d CPUs.\n", runtime.Version(), runtime.GOOS, runtime.GOARCH, runtime.NumCPU())
	if cfg.container != "" {
		fmt.Fprintf(&report, "\nPostgreSQL CPU is that of the whole container %q, so it includes anything else running in it.\n", cfg.container)
	}
	for _, days := range cfg.days {
		var results []result
		for _, mode := range cfg.modes {
			for _, users := range cfg.users {
				fmt.Fprintf(stderr, "%d days, %s, %d users\n", days, mode, users)
				r, err := measure(ctx, cfg, binary, mode, users, days)
				if err != nil {
					return fmt.Errorf("%s, %d users, %d days: %w", mode, users, days, err)
				}
				results = append(results, r)
			}
		}
		report.WriteString(table(days, results, cfg.container != ""))
	}

	if err := ctx.Err(); err != nil {
		return err
	}
	_, err = io.WriteString(stdout, report.String())
	return err
}

// measure starts an API process, loads it with one case and stops it.
func measure(ctx context.Context, cfg config, binary, mode string, users, days int) (r result, err error) {
	r = result{mode: mode, users: users}
	server, err := startAPI(binary)
	if err != nil {
		return r, err
	}
	defer func() {
		server.stop()
		if err != nil && server.output.Len() > 0 { // why, as the API saw it
			log := server.output.Bytes()
			err = fmt.Errorf("%w\nend of the API's log:\n%s", err, log[max(len(log)-600, 0):])
		}
	}()

	client := &http.Client{
		Transport: &http.Transport{DisableCompression: true, MaxIdleConnsPerHost: users},
		// A redirect is returned as it is, and fails as a non-200 reply.
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
	defer client.CloseIdleConnections()

	data, err := server.waitReady(ctx, client)
	if err != nil {
		return r, err
	}
	end := data.Dataset.End
	from := end.Add(-time.Duration(days) * day)
	if from.Before(data.Dataset.Start) {
		return r, fmt.Errorf("the range is longer than the dataset")
	}
	if len(data.Servers) == 0 {
		return r, errors.New("there are no servers")
	}
	urls := make([]string, len(data.Servers))
	for i, s := range data.Servers {
		urls[i] = server.url + "/api/metrics?" + url.Values{
			"server": {strconv.Itoa(int(s.ID))},
			"metric": {"cpu"},
			"from":   {from.UTC().Format(time.RFC3339Nano)},
			"to":     {end.UTC().Format(time.RFC3339Nano)},
			"mode":   {mode},
		}.Encode()
	}

	pid := server.cmd.Process.Pid
	if r.idleKB, err = readStatus(pid, "VmRSS"); err != nil {
		return r, err
	}
	// Warm up, with every user at once so that the connections get opened.
	if _, err := load(ctx, client, urls, max(users, 3), users); err != nil {
		return r, err
	}

	// Writing 5 resets the peak RSS to the current one.
	if err := os.WriteFile(fmt.Sprintf("/proc/%d/clear_refs", pid), []byte("5"), 0); err != nil {
		return r, fmt.Errorf("reset peak memory: %w", err)
	}
	var databaseBefore time.Duration
	if cfg.container != "" {
		if databaseBefore, err = containerCPU(ctx, cfg); err != nil {
			return r, err
		}
	}
	before, err := processCPU(pid)
	if err != nil {
		return r, err
	}

	start := time.Now()
	latencies, err := load(ctx, client, urls, cfg.requests, users)
	took := time.Since(start)
	if err != nil {
		return r, err
	}

	after, err := processCPU(pid)
	if err != nil {
		return r, err
	}
	if cfg.container != "" {
		databaseAfter, err := containerCPU(ctx, cfg)
		if err != nil {
			return r, err
		}
		r.databaseCPU = millis(databaseAfter-databaseBefore) / float64(cfg.requests)
	}
	if r.peakKB, err = readStatus(pid, "VmHWM"); err != nil {
		return r, err
	}
	r.apiCPU = millis(after-before) / float64(cfg.requests)
	r.median, r.p95 = percentile(latencies, 50), percentile(latencies, 95)
	r.perSecond = float64(cfg.requests) / took.Seconds()
	return r, nil
}

// process is a running API.
type process struct {
	cmd    *exec.Cmd
	url    string
	output bytes.Buffer // its log, safe to read after exited is closed
	exited chan struct{}
}

// startAPI starts the built API on a free port. It inherits DATABASE_URL.
func startAPI(binary string) (*process, error) {
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return nil, err
	}
	addr := listener.Addr().String()
	listener.Close()

	p := &process{cmd: exec.Command(binary), url: "http://" + addr, exited: make(chan struct{})}
	p.cmd.Env = append(os.Environ(), "ADDR="+addr)
	p.cmd.Stderr = &p.output // the request log on standard output is dropped
	if err := p.cmd.Start(); err != nil {
		return nil, err
	}
	go func() {
		p.cmd.Wait()
		close(p.exited)
	}()
	return p, nil
}

// stop asks the API to shut down, and kills it if that takes too long.
func (p *process) stop() {
	p.cmd.Process.Signal(syscall.SIGTERM)
	select {
	case <-p.exited:
	case <-time.After(5 * time.Second):
		p.cmd.Process.Kill()
		<-p.exited
	}
}

// waitReady asks for /api/info until it answers.
func (p *process) waitReady(ctx context.Context, client *http.Client) (data info, err error) {
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	for {
		request, err := http.NewRequestWithContext(ctx, http.MethodGet, p.url+"/api/info", nil)
		if err != nil {
			return data, err
		}
		response, err := client.Do(request)
		if err == nil {
			defer response.Body.Close()
			if response.StatusCode != http.StatusOK {
				return data, fmt.Errorf("/api/info: status %d", response.StatusCode)
			}
			return data, json.NewDecoder(response.Body).Decode(&data)
		}
		select {
		case <-p.exited:
			return data, fmt.Errorf("the API stopped: %s", p.output.String())
		case <-ctx.Done():
			return data, fmt.Errorf("the API did not answer: %w", err)
		case <-time.After(20 * time.Millisecond):
		}
	}
}

// load sends total requests from users concurrent users, going round the urls,
// and returns how long each took in milliseconds. The first failure stops it.
func load(ctx context.Context, client *http.Client, urls []string, total, users int) ([]float64, error) {
	ctx, cancel := context.WithCancelCause(ctx)
	defer cancel(nil)

	latencies := make([]float64, total)
	numbers := make(chan int)
	var wg sync.WaitGroup
	for range users {
		wg.Go(func() {
			for i := range numbers {
				start := time.Now()
				if err := get(ctx, client, urls[i%len(urls)]); err != nil {
					cancel(err) // only the first cause is kept
					return
				}
				latencies[i] = millis(time.Since(start))
			}
		})
	}
send:
	for i := range total {
		select {
		case numbers <- i:
		case <-ctx.Done():
			break send
		}
	}
	close(numbers)
	wg.Wait()
	return latencies, context.Cause(ctx)
}

// get reads one reply and throws it away.
func get(ctx context.Context, client *http.Client, address string) error {
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, address, nil)
	if err != nil {
		return err
	}
	response, err := client.Do(request)
	if err != nil {
		return err
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		body, _ := io.ReadAll(io.LimitReader(response.Body, 200))
		return fmt.Errorf("GET %s: status %d: %s", address, response.StatusCode, body)
	}
	_, err = io.Copy(io.Discard, response.Body)
	return err
}

func millis(d time.Duration) float64 { return float64(d) / float64(time.Millisecond) }
