# Connectivity Server

OpenPak's Connectivity Server.

| | |
| --- | --- |
| Network | Console-neutral; serves any game backend |
| Role | Shared endpoint leases, TURN credentials and native UDP relay allocations for game backends, behind one authenticated internal HTTP API |
| Image | `localhost/openpak-connectivity` |
| Licence | AGPL-3.0-only |

## What it serves

| Capability | What |
| --- | --- |
| Participant leases | Register and renew endpoint candidates per backend namespace, title, room and player |
| ICE credentials | Regional STUN/TURN endpoints with coturn REST HMAC-SHA1 credentials |
| Native UDP relays | Optional pool, one socket per participant pair, inactive until verified destination-specific binds |
| Classic STUN | RFC 3489 Binding responder for the PS3 NAT check |
| Quotas and reports | Per-backend budgets, per-relay bandwidth limits and bounded stage counters |

## Run

```sh
cp config.example.json config.json   # replace backend tokens and relay_public_ip first
chmod 600 config.json
GOWORK=off go run ./cmd/connectivityd -config ./config.json
```

## Docs

- [Protocol](docs/protocol.md)
- [Deploy](docs/deploy.md)

## Local testing and contributing

Run the clean-checkout check without owner credentials or production access:

```sh
GOWORK=off go vet ./... && GOWORK=off go test -race ./...
```

All unit tests run locally with synthetic configs and zero production secrets.

- **Quickstart & starter tasks:** [Repository quickstarts](https://docs.openpak.org/contributors/quickstarts/) · [Contributor backlog](https://docs.openpak.org/contributors/backlog/) · [Ports](https://docs.openpak.org/contributors/ports/)
- **Owner & triage:** `core` team · [Issues](https://github.com/openpak/connectivity/issues) · [CONTRIBUTING.md](https://github.com/openpak/.github/blob/main/CONTRIBUTING.md) · [SECURITY.md](https://github.com/openpak/.github/blob/main/SECURITY.md)

## Licence

AGPL-3.0-only. See [LICENSE](LICENSE).

### Proof lifetime and local capacity checks

An unbound relay with an outstanding socket proof is reclaimed on the
expiry sweep after its last grant expires. A successful proof retains the
original lease deadline. A participant update revokes its previous proof.
Duplicate authenticated hellos are throttled per participant. Normal
forwarding retains the configured per-pair bandwidth and backend limits.

Set TMPDIR to a scratch directory. Run the opt-in loopback load check with
`GOWORK=off RELAY_LOAD_PAIRS=32 go test -race -count=1 -run '^TestRelayLoad$' -v .`.
The test uses 1–128 pairs, a port pool of 24000–24999 on loopback and
20 bidirectional exchanges of 512-byte packets per pair. It reports elapsed
round-trip percentiles and fails on missing, mismatched or misrouted data.
This is a functional concurrency check. Size a production pool from measured
regional traffic and capacity under sustained load.
