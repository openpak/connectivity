// SPDX-License-Identifier: AGPL-3.0-only
package connectivity

import (
	"fmt"
	"net"
	"os"
	"slices"
	"strconv"
	"sync"
	"testing"
	"time"
)

// Opt-in local load check. A missing reply counts as loss. Never apply
// loopback latency thresholds to real deployments.
func TestRelayLoad(t *testing.T) {
	raw := os.Getenv("RELAY_LOAD_PAIRS")
	if raw == "" {
		t.Skip("set RELAY_LOAD_PAIRS for a loopback load run")
	}
	count, err := strconv.Atoi(raw)
	if err != nil || count < 1 || count > 128 {
		t.Fatal("expected 1..128 pairs")
	}
	cfg := relayConfig(t)
	cfg.RelayPortMin = 24000
	cfg.RelayPortMax = 24999
	cfg.MaxRelaysPerBackend = count
	s := newService(t, cfg)
	const samples = 20
	delays := make(chan time.Duration, count*samples)
	start := make(chan struct{})
	var wg sync.WaitGroup
	// Prepare every pair before starting simultaneous request/reply traffic.
	type path struct {
		a, b *net.UDPConn
		dst  *net.UDPAddr
	}
	var paths []path
	for i := 0; i < count; i++ {
		a, b := socket(t), socket(t)
		p := register(t, s, "nex", registration(fmt.Sprintf("a%d", i)))
		q := register(t, s, "nex", registration(fmt.Sprintf("b%d", i)))
		r, err := s.AllocateRelay("nex", RelayRequest{Participants: [2]string{p.ID, q.ID}, TTLSeconds: 30})
		if err != nil {
			t.Fatal(err)
		}
		for j, c := range []*net.UDPConn{a, b} {
			grant, err := s.IssueProof("nex", r.ID, r.Participants[j])
			if err != nil {
				t.Fatal(err)
			}
			send(t, c, r.Endpoint, response(t, c, grant))
		}
		dst, err := net.ResolveUDPAddr("udp4", r.Endpoint)
		if err != nil {
			t.Fatal(err)
		}
		paths = append(paths, path{a, b, dst})
	}
	for i, p := range paths {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			var payload, buf [512]byte
			payload[0] = byte(i)
			for j := 0; j < samples; j++ {
				payload[1] = byte(j)
				begin := time.Now()
				for _, direction := range [][2]*net.UDPConn{{p.a, p.b}, {p.b, p.a}} {
					if _, err := direction[0].WriteToUDP(payload[:], p.dst); err != nil {
						return
					}
					direction[1].SetReadDeadline(time.Now().Add(time.Second))
					n, src, err := direction[1].ReadFromUDP(buf[:])
					if err != nil || src.String() != p.dst.String() || n != len(payload) || buf != payload {
						return
					}
				}
				delays <- time.Since(begin)
			}
		}()
	}
	close(start)
	wg.Wait()
	close(delays)
	var results []time.Duration
	for d := range delays {
		results = append(results, d)
	}
	if len(results) != count*samples {
		t.Fatalf("completed %d of %d exchanges", len(results), count*samples)
	}
	slices.Sort(results)
	t.Logf("pairs=%d exchanges=%d bytes=%d p50=%s p95=%s max=%s", count, len(results), len(results)*1024, results[len(results)/2], results[len(results)*95/100], results[len(results)-1])
}
