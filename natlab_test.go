// SPDX-License-Identifier: AGPL-3.0-only
package connectivity

import (
	"net"
	"testing"
	"time"
)

// Test-only, userspace NAT model. Each public mapping uses its own real UDP
// socket. The inner tuple identifies a client even behind the same gateway.
type labNAT struct {
	symmetric, filter, blocked bool
	mappings                   map[[2]string]*net.UDPConn
	permissions                map[string]bool
}

func (n *labNAT) outbound(t *testing.T, inner, dst string) *net.UDPConn {
	if n.blocked {
		return nil
	}
	if n.mappings == nil {
		n.mappings = map[[2]string]*net.UDPConn{}
		n.permissions = map[string]bool{}
	}
	key := [2]string{inner, ""}
	if n.symmetric {
		key[1] = dst
	}
	if n.mappings[key] == nil {
		n.mappings[key] = socket(t)
	}
	c := n.mappings[key]
	n.permissions[c.LocalAddr().String()+"/"+dst] = true
	return c
}
func (n *labNAT) permits(pub, src string) bool {
	return !n.blocked && (!n.filter || n.permissions[pub+"/"+src])
}

func TestNATLab(t *testing.T) {
	for _, tc := range []struct {
		name                                             string
		symmetric, filter, shared, double, blocked, loss bool
		delay                                            time.Duration
	}{
		{name: "open"}, {name: "moderate", filter: true}, {name: "symmetric", filter: true, symmetric: true},
		{name: "carrier-shared", shared: true, filter: true, symmetric: true},
		{name: "double", double: true, filter: true, symmetric: true},
		{name: "udp-blocked", blocked: true}, {name: "latency-and-loss", delay: 10 * time.Millisecond, loss: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s, r, g := proofPair(t)
			a := &labNAT{filter: tc.filter, symmetric: tc.symmetric, blocked: tc.blocked}
			b := &labNAT{filter: tc.filter, symmetric: tc.symmetric}
			if tc.shared {
				b = a
			}
			var sockets [2]*net.UDPConn
			for i, n := range []*labNAT{a, b} {
				inner := []string{"192.168.1.10:4000", "192.168.1.11:4000"}[i]
				if tc.double {
					home := labNAT{filter: true}
					inner = home.outbound(t, inner, r.Endpoint).LocalAddr().String()
					if !home.permits(inner, r.Endpoint) {
						t.Fatal("inner NAT denied return")
					}
				}
				stun := n.outbound(t, inner, "192.0.2.1:3478")
				c := n.outbound(t, inner, r.Endpoint)
				if c == nil {
					if !tc.blocked {
						t.Fatal("unexpected UDP failure")
					}
					v, err := s.AllocateRelay("nex", RelayRequest{Participants: r.Participants, TTLSeconds: 20})
					if err != nil || v.Bound {
						t.Fatal("blocked path became usable")
					}
					return
				}
				if (c != stun) != tc.symmetric {
					t.Fatal("mapping class mismatch")
				}
				pub := c.LocalAddr().String()
				if !n.permits(pub, r.Endpoint) || n.permits(pub, "192.0.2.99:4567") == tc.filter {
					t.Fatal("filter mismatch")
				}
				sockets[i] = c
				proof := response(t, c, g[i])
				if tc.loss { // Lose the first response and retry from the same mapping.
					time.Sleep(tc.delay)
					proof = response(t, c, g[i])
				}
				send(t, c, r.Endpoint, proof)
			}
			if sockets[0] == sockets[1] {
				t.Fatal("players collapsed")
			}
			// Wait for both proofs before measuring the application path.
			deadline := time.Now().Add(time.Second)
			for {
				v, err := s.AllocateRelay("nex", RelayRequest{Participants: r.Participants, TTLSeconds: 20})
				if err != nil || time.Now().After(deadline) {
					t.Fatal("binding timeout", err)
				}
				if v.Bound {
					break
				}
				time.Sleep(time.Millisecond)
			}
			for i, c := range sockets {
				time.Sleep(tc.delay)
				send(t, c, r.Endpoint, "frame")
				receive(t, sockets[1-i], "frame")
			}
		})
	}
}
