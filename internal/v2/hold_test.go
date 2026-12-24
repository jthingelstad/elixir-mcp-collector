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
