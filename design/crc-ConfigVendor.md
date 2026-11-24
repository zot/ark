# ConfigVendor
**Requirements:** R4039-4043

The published `Config`'s only home: a leaf closure actor holding the current
pointer. The DB actor publishes each new `Config` to it synchronously
(`installConfig`); any goroutine vends from it. A leaf: its closures only read
or replace the pointer and it calls no other actor synchronously, which is what
makes a synchronous call into it safe from inside the DB actor.

## Knows
- svc: `*ChanSvc` — its own actor; nothing else posts to it
- cfg: `*Config` — the current published Config, read and written only by its closures
- closed: chan struct{} — closed once, by close(), after `final` is set
- final: `*Config` — the last Config held, written before `closed` is closed

## Does
- newConfigVendor(cfg): start the actor holding cfg
- `get() *Config`: if closed, return final at once; otherwise post a closure
  that reads cfg and wait for it or for closed, whichever comes first (R4043)
- publish(cfg): post a closure that replaces the pointer and wait for it; on a
  closed vendor, do nothing (R4039)
- close(): in one closure, set final to cfg and close `closed`; then stop the
  actor. Idempotent. Every later get returns final without posting (R4043)

## Collaborators
- ChanSvc: the actor loop
- DB: owns the vendor (Open creates it, Close closes it); installConfig
  publishes, Config() vends

## Sequences
- seq-file-change.md
