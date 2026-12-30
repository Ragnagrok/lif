// live has many browsers look at things that change, in several servers of the same database, and says how late what
// each one sees is, and whether all of them end with what there is:
//
//	hago build bench/live/Server.hgo -i . -o /tmp/live && go run ./bench/live -server /tmp/live -browsers 1000
//
// DATABASE_URL is an empty database. With -proxy what is asked goes through that address, whose servers are those of
// -ports. With -kill one of the servers is killed in the middle, and starts again two seconds later.
package main

import (
	"bufio"
	"context"
	"flag"
	"fmt"
	"io"
	"math/rand/v2"
	"net"
	"net/http"
	"os"
	"os/exec"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

type counter struct {
	mu    sync.Mutex
	times map[int]time.Time // when each number was answered to who wrote it
	last  int
}

type server struct {
	port string
	cmd  *exec.Cmd
}

func main() {
	program := flag.String("server", "", "the server, built")
	ports := flag.String("ports", "18501,18502", "where they are")
	proxy := flag.String("proxy", "", "what is in front of them, as http://127.0.0.1:18500")
	browsers := flag.Int("browsers", 1000, "how many look")
	things := flag.Int("things", 1, "at how many things, each one at one")
	writes := flag.Int("writes", 20, "changes in a second, among all")
	seconds := flag.Int("seconds", 8, "for how long")
	path := flag.String("path", "live", "how they look: /counters/1/live")
	kill := flag.Bool("kill", false, "kill a server in the middle")
	flag.Parse()

	var servers []*server
	for _, p := range strings.Split(*ports, ",") {
		s := &server{port: p}
		s.start(*program)
		servers = append(servers, s)
	}
	defer func() {
		for _, s := range servers {
			_ = s.cmd.Process.Kill()
			_ = s.cmd.Wait()
		}
	}()
	at := func(i int) string {
		if *proxy != "" {
			return *proxy
		}
		return "http://127.0.0.1:" + servers[i%len(servers)].port
	}

	counters := make([]*counter, *things+1)
	for i := range counters {
		counters[i] = &counter{times: map[int]time.Time{}}
	}
	client := &http.Client{Transport: &http.Transport{MaxIdleConnsPerHost: 200, DialContext: (&net.Dialer{Timeout: 3 * time.Second}).DialContext}}
	ctx, stop := context.WithCancel(context.Background())
	seen := make([]atomic.Int64, *browsers)
	var here, messages, came atomic.Int64
	var mu sync.Mutex
	var late, away []time.Duration
	var all sync.WaitGroup
	for i := range *browsers {
		all.Add(1)
		go func() {
			defer all.Done()
			thing := 1 + i%*things
			c := counters[thing]
			var lost time.Time
			for ctx.Err() == nil {
				came.Add(1)
				watch(ctx, client, fmt.Sprintf("%s/counters/%d/%s", at(i), thing, *path), func(first bool, n int) {
					now := time.Now()
					messages.Add(1)
					if first {
						here.Add(1)
						if !lost.IsZero() {
							mu.Lock()
							away = append(away, now.Sub(lost))
							mu.Unlock()
						}
					}
					before := int(seen[i].Swap(int64(n)))
					if first || n <= before {
						return
					}
					// how long ago the first that it had not seen was done
					c.mu.Lock()
					t, known := c.times[before+1]
					c.mu.Unlock()
					if !known {
						t = now
					}
					mu.Lock()
					late = append(late, now.Sub(t))
					mu.Unlock()
				}, func() { here.Add(-1); lost = time.Now() })
				select { // as a browser, but not three seconds
				case <-ctx.Done():
				case <-time.After(time.Duration(100+rand.IntN(400)) * time.Millisecond):
				}
			}
		}()
	}
	began := time.Now()
	for here.Load() < int64(*browsers) && time.Since(began) < 20*time.Second {
		time.Sleep(10 * time.Millisecond)
	}
	fmt.Printf("%d of %d look, in %d ms\n", here.Load(), *browsers, time.Since(began).Milliseconds())
	time.Sleep(time.Second)
	messages.Store(0)
	before, asked := servers[0].cpu()+servers[len(servers)-1].cpu(), came.Load()

	var took []time.Duration
	var failed atomic.Int64
	var writing sync.WaitGroup
	tick := time.NewTicker(time.Second / time.Duration(*writes))
	start := time.Now()
	killed := false
	for k := 0; time.Since(start) < time.Duration(*seconds)*time.Second; k++ {
		<-tick.C
		if *kill && !killed && time.Since(start) > time.Duration(*seconds)*time.Second/3 {
			killed = true
			s := servers[0]
			_ = s.cmd.Process.Kill()
			_ = s.cmd.Wait()
			writing.Add(1)
			go func() { defer writing.Done(); time.Sleep(2 * time.Second); s.start(*program) }()
		}
		writing.Add(1)
		go func() {
			defer writing.Done()
			thing, t := 1+k%*things, time.Now()
			to := at(k)
			if *kill && *proxy == "" {
				to = at(1)
			}
			r, err := client.Post(fmt.Sprintf("%s/counters/%d", to, thing), "", nil)
			if err != nil {
				failed.Add(1)
				return
			}
			defer r.Body.Close()
			b, _ := io.ReadAll(r.Body)
			n, err := strconv.Atoi(strings.TrimSpace(string(b)))
			if err != nil {
				failed.Add(1)
				return
			}
			now := time.Now()
			c := counters[thing]
			c.mu.Lock()
			c.times[n], c.last = now, max(c.last, n)
			c.mu.Unlock()
			mu.Lock()
			took = append(took, now.Sub(t))
			mu.Unlock()
		}()
	}
	writing.Wait()
	spent := time.Since(start)
	if !*kill {
		after := servers[0].cpu() + servers[len(servers)-1].cpu()
		fmt.Printf("the servers took %.2f processors, and %d MB each\n", (after-before).Seconds()/spent.Seconds(), servers[0].memory())
	}
	fmt.Printf("%d changes, %d failed; a change took half %s, 99 of 100 %s\n", len(took), failed.Load(), at50(took), at99(took))

	// all of them have to end with what there is
	last := func() (behind int) {
		for i := range seen {
			c := counters[1+i%*things]
			c.mu.Lock()
			if seen[i].Load() < int64(c.last) {
				behind++
			}
			c.mu.Unlock()
		}
		return behind
	}
	t := time.Now()
	for last() > 0 && time.Since(t) < 10*time.Second {
		time.Sleep(5 * time.Millisecond)
	}
	mu.Lock()
	fmt.Printf("%.0f messages in a second; what they see is late by half %s, 99 of 100 %s, the most %s\n", float64(messages.Load())/spent.Seconds(), at50(late), at99(late), slices.Max(append(late, 0)).Round(time.Millisecond))
	if len(away) > 0 {
		fmt.Printf("%d lost what they looked at, and had it again after half %s, 99 of 100 %s, the most %s\n", len(away), at50(away), at99(away), slices.Max(away).Round(time.Millisecond))
	}
	mu.Unlock()
	fmt.Printf("%d asked again; %d ms after the last change, %d are behind\n", came.Load()-asked, time.Since(t).Milliseconds(), last())
	behind := last()
	stop()
	all.Wait()
	if behind > 0 {
		for _, s := range servers {
			_ = s.cmd.Process.Kill()
		}
		os.Exit(1)
	}
}

func (s *server) start(program string) {
	s.cmd = exec.Command(program)
	s.cmd.Env = append(os.Environ(), "PORT="+s.port)
	s.cmd.Stderr = os.Stderr
	if err := s.cmd.Start(); err != nil {
		panic(err)
	}
	for range 200 {
		if r, err := http.Get("http://127.0.0.1:" + s.port + "/up"); err == nil {
			_ = r.Body.Close()
			return
		}
		time.Sleep(50 * time.Millisecond)
	}
	panic("the server does not answer")
}

func (s *server) cpu() time.Duration {
	b, _ := os.ReadFile(fmt.Sprintf("/proc/%d/stat", s.cmd.Process.Pid))
	f := strings.Fields(string(b[strings.LastIndexByte(string(b), ')')+1:]))
	user, _ := strconv.Atoi(f[11])
	system, _ := strconv.Atoi(f[12])
	return time.Duration(user+system) * 10 * time.Millisecond
}

func (s *server) memory() int {
	b, _ := os.ReadFile(fmt.Sprintf("/proc/%d/status", s.cmd.Process.Pid))
	_, rest, _ := strings.Cut(string(b), "VmRSS:")
	n, _ := strconv.Atoi(strings.Fields(rest)[0])
	return n / 1024
}

// Reads one stream until it ends.
func watch(ctx context.Context, client *http.Client, url string, got func(first bool, n int), gone func()) {
	request, _ := http.NewRequestWithContext(ctx, "GET", url, nil)
	r, err := client.Do(request)
	if err != nil {
		return
	}
	defer r.Body.Close()
	if r.StatusCode != 200 {
		return
	}
	first := true
	lines := bufio.NewScanner(r.Body)
	for lines.Scan() {
		if data, ok := strings.CutPrefix(lines.Text(), "data: "); ok {
			if n, err := strconv.Atoi(data); err == nil {
				got(first, n)
				first = false
			}
		}
	}
	if !first {
		gone()
	}
}

func at50(ds []time.Duration) time.Duration { return part(ds, 50) }
func at99(ds []time.Duration) time.Duration { return part(ds, 99) }

func part(ds []time.Duration, p int) time.Duration {
	if len(ds) == 0 {
		return 0
	}
	s := slices.Sorted(slices.Values(ds))
	return s[min(len(s)*p/100, len(s)-1)].Round(100 * time.Microsecond)
}
