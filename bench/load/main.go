// load asks a box office (bench/agents/SPEC-1.md) for orders as fast as it answers, and says how many it does in a
// second and how long they take. It starts the server, on a database that it makes and drops:
//
//	go run ./bench/load DIR...        each DIR has a ./run, built
//
// DATABASE_URL is any database of a Postgres with room for some hundred connections. The servers take turns, one
// after another in each round, so that what else the machine does falls on all.
package main

import (
	"bytes"
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"

	"github.com/jackc/pgx/v5"
)

type load struct {
	name    string
	clients int
	events  int // how many events the orders are of
	read    bool
}

var loads = []load{
	{"one buyer", 1, 1, false},
	{"100 buyers, one event", 100, 1, false},
	{"400 buyers, one event", 400, 1, false},
	{"100 buyers, 100 events", 100, 100, false},
	{"100 readers of an order", 100, 1, true},
}

type result struct {
	rate      float64
	half, p99 time.Duration
	cpu       time.Duration // of the server, for each answer
	bad       int64
}

func main() {
	rounds := flag.Int("rounds", 2, "how many times each server takes its turn")
	seconds := flag.Float64("seconds", 3, "how long each load lasts")
	only := flag.String("only", "", "only the loads whose name has this")
	flag.Parse()
	all := map[string][]result{}
	for range *rounds {
		for _, dir := range flag.Args() {
			for l, r := range measure(dir, *seconds, *only) {
				key := l + "|" + dir
				all[key] = append(all[key], r)
			}
		}
	}
	for _, l := range loads {
		if !strings.Contains(l.name, *only) {
			continue
		}
		fmt.Println(l.name)
		for _, dir := range flag.Args() {
			rs := all[l.name+"|"+dir]
			slices.SortFunc(rs, func(a, b result) int { return int(b.rate - a.rate) })
			best := rs[0]
			fmt.Printf("  %-28s %6.0f a second   half in %6.2f ms, 99 of 100 in %7.2f   %5.0f µs of processor   (rounds:", filepath.Base(dir), best.rate, ms(best.half), ms(best.p99), float64(best.cpu.Microseconds()))
			for _, r := range rs {
				fmt.Printf(" %.0f", r.rate)
			}
			fmt.Print(")")
			if best.bad > 0 {
				fmt.Printf("  %d BAD ANSWERS", best.bad)
			}
			fmt.Println()
		}
	}
}

func ms(d time.Duration) float64 { return float64(d.Microseconds()) / 1000 }

func must[T any](v T, err error) T {
	if err != nil {
		panic(err)
	}
	return v
}

func measure(dir string, seconds float64, only string) map[string]result {
	ctx := context.Background()
	base := os.Getenv("DATABASE_URL")
	admin := must(pgx.Connect(ctx, base))
	defer admin.Close(ctx)
	name := fmt.Sprintf("load_%d", time.Now().UnixNano())
	must(admin.Exec(ctx, "create database "+name))
	defer admin.Exec(ctx, "drop database "+name+" with (force)")
	u := must(url.Parse(base))
	u.Path = "/" + name

	// the services of others, which are never asked by these loads
	other := must(net.Listen("tcp", "127.0.0.1:0"))
	defer other.Close()
	go http.Serve(other, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		io.WriteString(w, `{"status":"approved"}`)
	}))
	free := must(net.Listen("tcp", "127.0.0.1:0"))
	port := free.Addr().(*net.TCPAddr).Port
	free.Close()
	cmd := exec.Command("./run", "start")
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), "DATABASE_URL="+u.String(), fmt.Sprintf("PORT=%d", port), "PAYMENTS_URL=http://"+other.Addr().String(), "MAIL_URL=http://"+other.Addr().String())
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	if err := cmd.Start(); err != nil {
		panic(err)
	}
	defer func() { syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL); cmd.Wait() }()
	at := fmt.Sprintf("http://127.0.0.1:%d", port)
	client := &http.Client{Transport: &http.Transport{MaxIdleConnsPerHost: 1000}, Timeout: 60 * time.Second}
	for i := 0; ; i++ {
		if r, err := client.Get(at + "/events/1"); err == nil {
			r.Body.Close()
			break
		}
		if i > 300 {
			panic(dir + " does not listen")
		}
		time.Sleep(50 * time.Millisecond)
	}
	order := func(event int, key string) (int, bool) {
		req, _ := http.NewRequest("POST", at+"/orders", strings.NewReader(fmt.Sprintf(`{"event": %d, "email": "ana@example.com", "quantity": 1}`, event)))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Idempotency-Key", key)
		return ask(client, req, 201)
	}
	out := map[string]result{}
	for _, l := range loads {
		if !strings.Contains(l.name, only) {
			continue
		}
		events := make([]int, l.events)
		for i := range events {
			req, _ := http.NewRequest("POST", at+"/events", strings.NewReader(`{"name": "Hamlet", "price": 2500, "capacity": 100000}`))
			req.Header.Set("Content-Type", "application/json")
			id, ok := ask(client, req, 201)
			if !ok {
				panic("no event")
			}
			events[i] = id
		}
		one := 0
		if l.read {
			one, _ = order(events[0], "to read "+l.name)
		}
		var done, bad atomic.Int64
		var wg sync.WaitGroup
		times := make([][]time.Duration, l.clients)
		stop := time.Now().Add(time.Duration(seconds * float64(time.Second)))
		start, before := time.Now(), processor(cmd.Process.Pid)
		for c := range l.clients {
			wg.Go(func() {
				for n := 0; time.Now().Before(stop); n++ {
					t := time.Now()
					var ok bool
					if l.read {
						req, _ := http.NewRequest("GET", fmt.Sprintf("%s/orders/%d", at, one), nil)
						_, ok = ask(client, req, 200)
					} else {
						_, ok = order(events[c%len(events)], fmt.Sprintf("%s-%d-%d", l.name, c, n))
					}
					if ok {
						done.Add(1)
						times[c] = append(times[c], time.Since(t))
					} else {
						bad.Add(1)
					}
				}
			})
		}
		wg.Wait()
		took := time.Since(start)
		every := slices.Concat(times...)
		slices.Sort(every)
		if len(every) == 0 {
			every = []time.Duration{0}
		}
		n := max(1, done.Load())
		out[l.name] = result{float64(done.Load()) / took.Seconds(), every[len(every)/2], every[len(every)*99/100], (processor(cmd.Process.Pid) - before) / time.Duration(n), bad.Load()}
	}
	return out
}

func ask(client *http.Client, req *http.Request, want int) (int, bool) {
	r, err := client.Do(req)
	if err != nil {
		return 0, false
	}
	defer r.Body.Close()
	body, _ := io.ReadAll(r.Body)
	var v struct{ ID int }
	_ = json.NewDecoder(bytes.NewReader(body)).Decode(&v)
	return v.ID, r.StatusCode == want
}

// The time of processor of a group of processes: ./run may not be the server itself.
func processor(group int) time.Duration {
	var ticks int64
	dirs, _ := filepath.Glob("/proc/[0-9]*/stat")
	for _, p := range dirs {
		b, err := os.ReadFile(p)
		if err != nil {
			continue
		}
		f := strings.Fields(string(b[bytes.LastIndexByte(b, ')')+1:]))
		var pgrp, user, system int64
		fmt.Sscan(f[2], &pgrp)
		if pgrp != int64(group) {
			continue
		}
		fmt.Sscan(f[11], &user)
		fmt.Sscan(f[12], &system)
		ticks += user + system
	}
	return time.Duration(ticks) * 10 * time.Millisecond
}
