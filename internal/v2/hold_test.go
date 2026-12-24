package v2

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/jthingelstad/elixir-mcp-collector/internal/breaker"
	"github.com/jthingelstad/elixir-mcp-collector/internal/crapi"
)

// holdDoor serves today's config (the hub's 300 s cooldown), a job on
// every lease, and counts each route.
type holdDoor struct {
	*httptest.Server
	configs, leases, submits int
}

func newHoldDoor() *holdDoor {
	d := &holdDoor{}
	d.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case strings.HasSuffix(r.URL.Path, "/config"):
			d.configs++
			_, _ = w.Write([]byte(`{"pacing_ms":1500,"breaker":{"threshold_403":5,"cooldown_s":300},
				"overflow_bytes":250000,
				"min_client_version":"2.0.0","gateway":{"name":"t","channel":"bulk","status":"active"},"update":{}}`))
		case strings.HasSuffix(r.URL.Path, "/lease"):
			d.leases++
			_, _ = w.Write([]byte(`{"job":{"endpoint":"player","entity_key":"k","lane":"bulk"},
				"cr_path":"/players/k","lease":"x.y","next_check_in_s":0}`))
		case strings.HasSuffix(r.URL.Path, "/submit"):
			d.submits++
			_, _ = w.Write([]byte(`{"ok":true}`))
		}
	}))
	return d
}

// tickingClock is a fake clock that, like a real one, never stands still:
// every reading is a millisecond after the last, and a sleep moves it on
// by the sleep. A frozen clock hides the watchdog firing after a wait of
// exactly WatchdogTimeout.
type tickingClock struct {
	t     time.Time
	slept []time.Duration
}

func (k *tickingClock) Now() time.Time {
	k.t = k.t.Add(time.Millisecond)
	return k.t
}

func (k *tickingClock) Sleep(d time.Duration) {
	k.slept = append(k.slept, d)
	k.t = k.t.Add(d)
}

// An open breaker used to be waited out in one sleep of the whole
// cooldown with no door contact. The hub's cooldown is 300 s and the
// watchdog's limit is 5 minutes, so Run came back from the sleep to a
// watchdog that fired: the process exited, the restart forgot the
// breaker, and a collector with a bad key made five more forbidden calls
// every five minutes. Now the wait is taken in slices with a door read
// after each, so the watchdog sees a live process and the breaker
// half-opens when its cooldown ends.
func TestV2RunWaitsOutAnOpenBreakerWithoutTrippingTheWatchdog(t *testing.T) {
	door := newHoldDoor()
	defer door.Close()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	clock := &tickingClock{t: time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)}

	fired := false
	defer func(old func()) { watchdogExit = old }(watchdogExit)
	watchdogExit = func() { fired = true; cancel() }

	var fetchedAt []time.Time
	var leasesAtOpen, configsAtOpen int
	c := &Client{
		Base: door.URL, Token: "emcg_t", Version: "dev", HTTP: door.Client(),
		Fetch: func(context.Context, string) crapi.Result {
			fetchedAt = append(fetchedAt, clock.t)
			switch len(fetchedAt) {
			case breaker.DefaultThreshold:
				leasesAtOpen, configsAtOpen = door.leases, door.configs
			case breaker.DefaultThreshold + 1:
				cancel() // the half-open probe: the story is told
			}
			return crapi.Result{Kind: "http", Status: 403}
		},
		Log: func(string, string) {}, Now: clock.Now, Sleep: clock.Sleep,
	}
	if err := c.Run(ctx); err != context.Canceled {
		t.Fatalf("Run: %v", err)
	}
	if fired {
		t.Fatalf("the watchdog fired while the breaker was open (after %d fetches)", len(fetchedAt))
	}
	if len(fetchedAt) != breaker.DefaultThreshold+1 {
		t.Fatalf("%d fetches, want the five that opened the breaker and one probe", len(fetchedAt))
	}
	cooldown := breaker.DefaultCooldownS * time.Second
	waited := fetchedAt[breaker.DefaultThreshold].Sub(fetchedAt[breaker.DefaultThreshold-1])
	if waited < cooldown || waited > cooldown+holdSlice {
		t.Fatalf("the probe came %s after the breaker opened, want the %s cooldown", waited, cooldown)
	}
	// Nothing was leased while it was open, and the door heard from the
	// collector in every slice: that contact is what feeds the watchdog.
	if got := door.leases - leasesAtOpen; got != 1 {
		t.Fatalf("%d leases after the breaker opened, want only the probe's", got)
	}
	if got := door.configs - configsAtOpen; got < int(cooldown/holdSlice)-1 {
		t.Fatalf("%d door reads while the breaker was open, want one per %s slice", got, holdSlice)
	}
	for _, d := range clock.slept {
		if d > holdSlice {
			t.Fatalf("slept %s in one go; no wait may outlast a %s slice", d, holdSlice)
		}
	}
}

// throttledOnce answers the first fetch with a 429 naming retryAfter
// seconds (nil names none), and every later one with a 200.
func throttledOnce(retryAfter *int, fetches *int) func(context.Context, string) crapi.Result {
	return func(context.Context, string) crapi.Result {
		if *fetches++; *fetches == 1 {
			return crapi.Result{Kind: "http", Status: 429, RetryAfterSeconds: retryAfter}
		}
		return crapi.Result{Kind: "http", Status: 200, BodyText: `{}`}
	}
}

// After a 429 the hold used to be served by the pacing sleep, which runs
// after the next lease is taken: a Retry-After longer than the 90 s lease
// TTL held a job this collector could no longer submit. The hold is now
// served before leasing, a slice per check-in with a door read after
// each, and nothing is leased until it is over.
func TestV2HoldAfter429IsServedBeforeTheNextLease(t *testing.T) {
	door := newHoldDoor()
	defer door.Close()
	clock := &tickingClock{t: time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)}
	fetches, retryAfter := 0, 150
	var logs []string
	c := &Client{
		Base: door.URL, Token: "emcg_t", Version: "dev", HTTP: door.Client(),
		Fetch: throttledOnce(&retryAfter, &fetches),
		Log:   func(level, msg string) { logs = append(logs, level+" "+msg) },
		Now:   clock.Now, Sleep: clock.Sleep,
	}
	if err := c.LoadConfig(false); err != nil {
		t.Fatal(err)
	}
	out, err := c.PollOnce(context.Background())
	if err != nil || out.State != "job" {
		t.Fatalf("the throttled job is still submitted: %+v %v", out, err)
	}
	if door.submits != 1 || !strings.Contains(strings.Join(logs, "\n"), "holding fetches 150s") {
		t.Fatalf("submits=%d logs=%v", door.submits, logs)
	}
	throttledAt, configs, sleeps := clock.t, door.configs, len(clock.slept)

	holds := 0
	for {
		if out, err = c.PollOnce(context.Background()); err != nil {
			t.Fatal(err)
		}
		if out.State != "holding" {
			break
		}
		if holds++; holds > 10 {
			t.Fatal("the hold never ended")
		}
		if door.leases != 1 {
			t.Fatalf("leased during the hold (%d leases)", door.leases)
		}
		if age := clock.t.Sub(c.lastProgress); age > holdSlice {
			t.Fatalf("no door contact for %s during the hold", age)
		}
	}
	if out.State != "job" || door.leases != 2 || fetches != 2 {
		t.Fatalf("after the hold: %+v, %d leases, %d fetches", out, door.leases, fetches)
	}
	if holds != 3 || door.configs-configs != 3 {
		t.Fatalf("150 s is three slices with a door read each: %d holds, %d reads", holds, door.configs-configs)
	}
	var held time.Duration
	for _, d := range clock.slept[sleeps : sleeps+holds] {
		if d > holdSlice {
			t.Fatalf("one wait of %s outlasts a slice", d)
		}
		held += d
	}
	if want := 150 * time.Second; held < want-time.Second || held > want {
		t.Fatalf("held %s, want %s", held, want)
	}
	// The lease that follows is fetched at once: only the ordinary pacing
	// stands between them, well inside the lease's 90 s.
	for _, d := range clock.slept[sleeps+holds:] {
		if d > time.Duration(defaultPacingMS)*time.Millisecond {
			t.Fatalf("the job leased after the hold waited %s before its fetch", d)
		}
	}
	if clock.t.Sub(throttledAt) > 150*time.Second+5*time.Second {
		t.Fatalf("resumed %s after the 429", clock.t.Sub(throttledAt))
	}
}

// Retry-After is the CR API's to name, but not without limit: an hour
// (or a nonsense value) must not park a collector that long.
func TestV2HoldAfter429IsCapped(t *testing.T) {
	for name, retryAfter := range map[string]*int{"an hour": ptr(3600), "none named": nil} {
		door := newHoldDoor()
		clock := &tickingClock{t: time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)}
		fetches := 0
		c := &Client{
			Base: door.URL, Token: "emcg_t", Version: "dev", HTTP: door.Client(),
			Fetch: throttledOnce(retryAfter, &fetches),
			Log:   func(string, string) {}, Now: clock.Now, Sleep: clock.Sleep,
		}
		if err := c.LoadConfig(false); err != nil {
			t.Fatal(err)
		}
		if _, err := c.PollOnce(context.Background()); err != nil {
			t.Fatal(err)
		}
		start := clock.t
		for i := 0; ; i++ {
			out, err := c.PollOnce(context.Background())
			if err != nil {
				t.Fatal(err)
			}
			if out.State != "holding" {
				break
			}
			if i > 20 {
				t.Fatalf("%s: the hold never ended", name)
			}
		}
		want := maxFetchHold
		if retryAfter == nil {
			want = 60 * time.Second
		}
		if got := clock.t.Sub(start); got < want-time.Second || got > want+5*time.Second {
			t.Fatalf("%s: held %s, want %s", name, got, want)
		}
		door.Close()
	}
}

func ptr(n int) *int { return &n }
