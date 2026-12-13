// SPDX-License-Identifier: AGPL-3.0-only
package connectivity

import (
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"net/netip"
	"time"
)

// A backend delivers ONE key to its authenticated participant. No key is
// sent in a datagram. The return-routability cookie is private to this
// socket and participant, and authenticates the exact observed IP and port.
type socketProof struct {
	key, cookie   [32]byte
	until         time.Time
	verified      netip.AddrPort
	nextChallenge time.Time
}
type ProofGrant struct {
	Endpoint  string    `json:"endpoint"`
	Key       string    `json:"key"`
	ExpiresAt time.Time `json:"expires_at"`
}

func (s *Service) IssueProof(owner, id, participant string) (ProofGrant, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	now := time.Now()
	r := s.relays[id]
	if r == nil || r.owner != owner || !now.Before(r.ExpiresAt) {
		return ProofGrant{}, ErrNotFound
	}
	for i, p := range r.Participants {
		if p != participant {
			continue
		}
		if r.Bound {
			return ProofGrant{}, ErrInvalid
		}
		pr := &r.proofs[i]
		*pr = socketProof{until: minTime(r.ExpiresAt, now.Add(30*time.Second))}
		r.proofDeadline = pr.until
		rand.Read(pr.key[:])
		rand.Read(pr.cookie[:])
		return ProofGrant{r.Endpoint, hex.EncodeToString(pr.key[:]), pr.until}, nil
	}
	return ProofGrant{}, ErrNotFound
}
func proofMAC(key [32]byte, label string, data []byte) []byte {
	m := hmac.New(sha256.New, key[:])
	m.Write([]byte(label))
	m.Write(data)
	return m.Sum(nil)
}

// Called under the service lock on an inactive socket. Never forward a proof.
func (r *relayLink) prove(from netip.AddrPort, b []byte, now time.Time, private bool) {
	if len(b) != 37 || string(b[:4]) != "OPR1" || !usableIP(from.Addr(), private) || from.Port() == 0 {
		return
	}
	for i := range r.proofs {
		p := &r.proofs[i]
		if !now.Before(p.until) || p.verified.IsValid() {
			continue
		}
		cookie := proofMAC(p.cookie, "address", []byte(from.String()))
		switch b[4] {
		case 1:
			if !hmac.Equal(b[5:], proofMAC(p.key, "hello", nil)) {
				continue
			}
			// Limit valid hello replays per participant, independently of gameplay.
			if now.Before(p.nextChallenge) {
				return
			}
			p.nextChallenge = now.Add(5 * time.Millisecond)
			r.conn.SetWriteDeadline(now.Add(50 * time.Millisecond))
			_, _ = r.conn.WriteToUDPAddrPort(append([]byte("OPR1\x02"), cookie...), from)
		case 3:
			if !hmac.Equal(b[5:], proofMAC(p.key, "prove", cookie)) {
				continue
			}
			other := r.proofs[1-i]
			if other.verified == from {
				return
			}
			p.verified = from
			if other.verified.IsValid() && now.Before(other.until) {
				r.endpoints = [2]netip.AddrPort{r.proofs[0].verified, r.proofs[1].verified}
				r.Bound = true
				r.proofDeadline = time.Time{}
				r.proofs = [2]socketProof{}
			}
		}
	}
}
