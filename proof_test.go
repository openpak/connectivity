// SPDX-License-Identifier: AGPL-3.0-only
package connectivity

import (
	"context"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net"
	"os"
	"os/exec"
	"strings"
	"testing"
	"time"
)

func proofPair(t *testing.T) (*Service, Relay, [2]ProofGrant) {
	s := newService(t, relayConfig(t))
	p, q := register(t, s, "nex", registration("one")), register(t, s, "nex", registration("two"))
	r, err := s.AllocateRelay("nex", RelayRequest{Participants: [2]string{p.ID, q.ID}, TTLSeconds: 30})
	if err != nil {
		t.Fatal(err)
	}
	var grants [2]ProofGrant
	for i, id := range r.Participants {
		path := "/v1/relays/" + r.ID + "/proof"
		body := fmt.Sprintf(`{"participant":%q}`, id)
		if w := request(t, s.Handler(), "POST", path, strings.Repeat("b", 32), body); w.Code != 404 {
			t.Fatal("wrong owner", w.Code)
		}
		w := request(t, s.Handler(), "POST", path, strings.Repeat("a", 32), body)
		if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &grants[i]) != nil || len(grants[i].Key) != 64 || grants[i].Endpoint != r.Endpoint {
			t.Fatal("grant", w.Code)
		}
	}
	return s, r, grants
}
func response(t *testing.T, c *net.UDPConn, g ProofGrant) string {
	t.Helper()
	raw, _ := hex.DecodeString(g.Key)
	k := [32]byte(raw)
	send(t, c, g.Endpoint, "OPR1\x01"+string(proofMAC(k, "hello", nil)))
	var buf [64]byte
	c.SetReadDeadline(time.Now().Add(time.Second))
	n, src, err := c.ReadFromUDP(buf[:])
	if err != nil || n != 37 || src.String() != g.Endpoint || string(buf[:5]) != "OPR1\x02" {
		t.Fatal("challenge", err)
	}
	return "OPR1\x03" + string(proofMAC(k, "prove", buf[5:n]))
}
func TestSocketProof(t *testing.T) {
	s, r, g := proofPair(t)
	a, b, foreign := socket(t), socket(t), socket(t)
	proof := response(t, a, g[0])
	send(t, foreign, r.Endpoint, proof)
	send(t, b, r.Endpoint, response(t, b, g[1]))
	send(t, foreign, r.Endpoint, "foreign")
	silent(t, b)
	send(t, a, r.Endpoint, proof)
	send(t, a, r.Endpoint, "a")
	receive(t, b, "a")
	send(t, b, r.Endpoint, "b")
	receive(t, a, "b")
	send(t, a, r.Endpoint, proof)
	silent(t, b)
	if _, err := s.IssueProof("nex", r.ID, r.Participants[0]); err == nil {
		t.Fatal("bound relay reissued")
	}
	register(t, s, "nex", registration("one"))
	send(t, a, r.Endpoint, "old")
	silent(t, b)
}
func TestProofRotation(t *testing.T) {
	s, r, g := proofPair(t)
	a, b := socket(t), socket(t)
	old := response(t, a, g[0])
	if _, err := s.IssueProof("nex", r.ID, r.Participants[0]); err != nil {
		t.Fatal(err)
	}
	send(t, a, r.Endpoint, old)
	send(t, b, r.Endpoint, response(t, b, g[1]))
	send(t, a, r.Endpoint, "old")
	silent(t, b)
}
func TestHarborTransport(t *testing.T) {
	bin := os.Getenv("HARBOR_RELAY_TEST_CLIENT")
	if bin == "" {
		t.Skip("set HARBOR_RELAY_TEST_CLIENT to the Harbor transport self-test")
	}
	_, _, g := proofPair(t)
	var cmd [2]*exec.Cmd
	for i, v := range g {
		cmd[i] = exec.Command(bin)
		cmd[i].Stdin = strings.NewReader(fmt.Sprintf("%s %s %d\n", v.Endpoint, v.Key, i))
		if err := cmd[i].Start(); err != nil {
			t.Fatal(err)
		}
	}
	for _, c := range cmd {
		if err := c.Wait(); err != nil {
			t.Error(err)
		}
	}
}

// A Harbor BSD self-check driver exits successfully only if its two guest
// descriptor tables can both exchange data through the endpoint.
func TestHarborBSD(t *testing.T) {
	driver := os.Getenv("HARBOR_BSD_TEST_CLIENT")
	if driver == "" {
		t.Skip("set HARBOR_BSD_TEST_CLIENT to the Harbor BSD self-check driver")
	}
	s, r, g := proofPair(t)
	_, port, err := net.SplitHostPort(r.Endpoint)
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	file := dir + "/grants"
	if err := os.WriteFile(file, []byte(port+" "+g[0].Key+" "+g[1].Key+"\n"), 0600); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, driver)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), "HOME="+dir, "XDG_DATA_HOME="+dir, "XDG_CONFIG_HOME="+dir, "XDG_CACHE_HOME="+dir, "HARBOR_RELAY_CHECK_FILE="+file)
	cmd.Stdout = os.Stdout
	cmd.Stderr = os.Stderr
	if err := cmd.Run(); err != nil {
		t.Error(err)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if link := s.relays[r.ID]; link == nil || !link.Bound || link.forwarded < 4 {
		t.Fatal("no guest socket exchange")
	}
}

func TestProofExpiryAndScope(t *testing.T) {
	s, r, g := proofPair(t)
	a, b := socket(t), socket(t)
	old := response(t, a, g[0])
	s.mu.Lock()
	s.relays[r.ID].proofs[0].until = time.Now().Add(-time.Second)
	s.mu.Unlock()
	send(t, a, r.Endpoint, old)
	send(t, b, r.Endpoint, response(t, b, g[1]))
	send(t, a, r.Endpoint, "expired")
	silent(t, b)
	grant, err := s.IssueProof("nex", r.ID, r.Participants[0])
	if err != nil {
		t.Fatal(err)
	}
	send(t, a, r.Endpoint, response(t, a, grant))
	send(t, a, r.Endpoint, "verified")
	receive(t, b, "verified")
	for _, tc := range []struct {
		owner, title string
		count        int
	}{
		{strings.Repeat("a", 32), "game", 1}, {strings.Repeat("a", 32), "other", 0}, {strings.Repeat("b", 32), "game", 0},
	} {
		w := request(t, s.Handler(), "GET", "/v1/relays/bound?title="+tc.title, tc.owner, "")
		var rows []Relay
		if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &rows) != nil || len(rows) != tc.count || strings.Contains(w.Body.String(), grant.Key) {
			t.Fatal("bound relay scope mismatch")
		}
	}
}

func TestAbandonedProofReclamation(t *testing.T) {
	s, r, _ := proofPair(t)
	s.mu.Lock()
	defer s.mu.Unlock()
	s.relays[r.ID].proofDeadline = time.Now().Add(-time.Second)
	s.expireLocked(time.Now())
	if s.relays[r.ID] != nil {
		t.Fatal("abandoned proof retained the relay port")
	}
}
