//go:build window

// Package window measures the window of a runtime's message history: how
// fast DIF's history grows under the trace profile all, at 10, 100 and
// 1,000 messages a second, and so how far back 512 MiB reach. It runs a real
// dif on its own:
//
//	AIF_DIF_BIN=/path/to/dif go test -tags window -count=1 -v -run TestHistoryWindow ./e2e/window/
//
// AIF_WINDOW_SECONDS sets how long each rate is measured (default 20).
package window

import (
	"context"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/skin27/aif/internal/orchestrator"
)

// flow is the measured flow: an order made from a timer's tick, routed by
// its amount, priced, and approved; four steps change the message, two of
// them the body, as a small integration does.
const flow = `flow window(name: "History window") {
  timer:tick(period: %d) as tick
    -> setheader(name: "orderId", value: "order-${body}") as key
    -> setbody(language: "simple", expression: ` + "`" + `{"id":"ORD-${body}","amount":${body},"customer":"customer-${body}","items":[{"sku":"A-1","qty":2},{"sku":"B-7","qty":1}],"note":"standard delivery"}` + "`" + `) as make-order
    -> setheader(name: "status", language: "constant", value: "validated") as validate
    -> setbody(language: "simple", expression: ` + "`" + `{"total":${jq('.amount')},"order":"${header.orderId}","currency":"EUR"}` + "`" + `) as price
}
`

type status struct {
	Ready   bool `json:"ready"`
	History *struct {
		Bytes    int64 `json:"bytes"`
		Records  int64 `json:"records"`
		Segments int   `json:"segments"`
	} `json:"history"`
	Flows []struct {
		ID        string `json:"ID"`
		Completed int64  `json:"Completed"`
		Failed    int64  `json:"Failed"`
	} `json:"flows"`
}

func freePort(t *testing.T) int {
	t.Helper()
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	return l.Addr().(*net.TCPAddr).Port
}

func read(t *testing.T, url string) status {
	t.Helper()
	resp, err := http.Get(url + "/status")
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	var s status
	if err := json.NewDecoder(resp.Body).Decode(&s); err != nil {
		t.Fatal(err)
	}
	return s
}

func completed(s status) int64 {
	var n int64
	for _, f := range s.Flows {
		n += f.Completed + f.Failed
	}
	return n
}

// TestHistoryWindow runs the flow at each rate on a dif that records every
// flow, as the profile all does, with the history of a runtime of the
// Factory (512 MiB, 24 h, values up to 256 KiB), and reports the bytes per
// message, the growth per second, and the window of 512 MiB.
func TestHistoryWindow(t *testing.T) {
	bin := os.Getenv("AIF_DIF_BIN")
	if bin == "" {
		t.Skip("AIF_DIF_BIN is not set: the window is measured with a real dif")
	}
	seconds := 20
	if v := os.Getenv("AIF_WINDOW_SECONDS"); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n < 2 {
			t.Fatalf("AIF_WINDOW_SECONDS %q", v)
		}
		seconds = n
	}
	var report []string
	for _, rate := range []int{10, 100, 1000} {
		t.Run(fmt.Sprintf("%d per second", rate), func(t *testing.T) {
			dir := t.TempDir()
			doc := filepath.Join(dir, "window.dil")
			if err := os.WriteFile(doc, []byte(fmt.Sprintf(flow, 1000/rate)), 0o600); err != nil {
				t.Fatal(err)
			}
			channels := orchestrator.Channels(filepath.Join(dir, "channels"), orchestrator.TraceAll)
			config, _ := json.MarshalIndent(map[string]any{"files": []string{doc}, "channels": channels}, "", "  ")
			cfgPath := filepath.Join(dir, "service.json")
			if err := os.WriteFile(cfgPath, config, 0o600); err != nil {
				t.Fatal(err)
			}
			port := freePort(t)
			url := "http://127.0.0.1:" + strconv.Itoa(port)
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			cmd := exec.CommandContext(ctx, bin, "run", "--config", cfgPath, "--monitor-address", "127.0.0.1:"+strconv.Itoa(port), "--log-format", "json")
			cmd.Dir = dir
			logFile, err := os.Create(filepath.Join(dir, "dif.log"))
			if err != nil {
				t.Fatal(err)
			}
			defer logFile.Close()
			cmd.Stdout, cmd.Stderr = logFile, logFile
			if err := cmd.Start(); err != nil {
				t.Fatal(err)
			}
			defer func() {
				cancel()
				_ = cmd.Wait()
			}()
			deadline := time.Now().Add(30 * time.Second)
			for {
				resp, err := http.Get(url + "/readyz")
				if err == nil {
					resp.Body.Close()
					if resp.StatusCode == http.StatusOK {
						break
					}
				}
				if time.Now().After(deadline) {
					raw, _ := os.ReadFile(filepath.Join(dir, "dif.log"))
					t.Fatalf("dif did not become ready:\n%s", raw)
				}
				time.Sleep(100 * time.Millisecond)
			}
			// Warm up, then measure.
			time.Sleep(2 * time.Second)
			before, began := read(t, url), time.Now()
			if before.History == nil {
				t.Fatal("dif reports no history in /status")
			}
			time.Sleep(time.Duration(seconds) * time.Second)
			after, elapsed := read(t, url), time.Since(began)
			messages := completed(after) - completed(before)
			grew := after.History.Bytes - before.History.Bytes
			if messages <= 0 || grew <= 0 {
				t.Fatalf("messages %d, bytes %d", messages, grew)
			}
			perSecond := float64(grew) / elapsed.Seconds()
			perMessage := float64(grew) / float64(messages)
			window := time.Duration(float64(orchestrator.HistoryMaxBytes) / perSecond * float64(time.Second))
			// The rate a timer reaches depends on the machine: the window at
			// the target rate is projected from the bytes per message too.
			atTarget := time.Duration(float64(orchestrator.HistoryMaxBytes) / (perMessage * float64(rate)) * float64(time.Second))
			line := fmt.Sprintf("target %4d/s: measured %7.1f msg/s, %6.0f bytes/message, %9.0f bytes/s, window of 512 MiB %s (at %d/s: %s)",
				rate, float64(messages)/elapsed.Seconds(), perMessage, perSecond, window.Round(time.Second), rate, atTarget.Round(time.Second))
			t.Log(line)
			report = append(report, line)
		})
	}
	t.Logf("history window, profile all (%d s per rate):\n%s", seconds, strings.Join(report, "\n"))
}
