package ark

// CRC: crc-ConfigVendor.md | R4039, R4040, R4043
//
// The config vendor is the published Config's only home. It is a LEAF actor:
// its closures only read or replace one pointer, and nothing in this file may
// call another actor synchronously (no Sync, SyncVoid, svcSync, svcSyncVoid,
// svc, Do). That is what makes the DB actor's synchronous publish into it
// safe: a synchronous call into another actor deadlocks only if that actor can
// call back, and a leaf cannot. TestConfigVendorIsALeaf reads this file and
// enforces the rule. The waits below are written out (post, then select on the
// reply or on closed) rather than through svcSync, both so the rule stays a
// plain "none of those names here" and so a closed vendor never blocks.

// configVendorSlots is the vendor's channel buffer. After close, only a caller
// racing the close itself can post; a later one sees `closed` first. R4043
const configVendorSlots = 64

type configVendor struct {
	svc      *ChanSvc
	cfg      *Config       // the current Config; touched only by the vendor's closures
	isClosed bool          // set by the closing closure; touched only by closures
	vends    uint64        // gets answered by closure; touched only by closures (tests read it)
	final    *Config       // the last Config held; written before closed is closed
	closed   chan struct{} // closed once the vendor has stopped answering by closure
}

// newConfigVendor starts a vendor holding cfg.
func newConfigVendor(cfg *Config) *configVendor {
	v := &configVendor{svc: newChanSvc(configVendorSlots), cfg: cfg, closed: make(chan struct{})}
	v.svc.start()
	return v
}

// get vends the current Config. On a closed vendor it returns the last one at
// once, without posting. R4043
func (v *configVendor) get() *Config {
	select {
	case <-v.closed:
		return v.final
	default:
	}
	reply := make(chan *Config, 1)
	v.svc.post(func() {
		v.vends++
		reply <- v.cfg
	})
	select {
	case c := <-reply:
		return c
	case <-v.closed:
		return v.final
	}
}

// publish replaces the current Config and returns once it has. A closed vendor
// takes nothing. R4039
func (v *configVendor) publish(cfg *Config) {
	select {
	case <-v.closed:
		return
	default:
	}
	done := make(chan struct{})
	v.svc.post(func() {
		if !v.isClosed {
			v.cfg = cfg
		}
		close(done)
	})
	select {
	case <-done:
	case <-v.closed:
	}
}

// close fixes the final Config and stops the actor. Idempotent. R4043
func (v *configVendor) close() {
	select {
	case <-v.closed:
		return
	default:
	}
	done := make(chan struct{})
	v.svc.post(func() {
		if !v.isClosed {
			v.isClosed = true
			v.final = v.cfg
			close(v.closed)
		}
		close(done)
	})
	select {
	case <-done:
	case <-v.closed:
	}
	v.svc.stop()
}

// configRef is how a holder reaches the Config without keeping one: either the
// vendor (a live holder: the DB, its scanner, searcher, indexer, the server's
// scheduler) or a fixed snapshot (a withFTS view, which took one at bind; a
// CLI scheduler; a test). The zero value answers nil. A holder keeps a
// configRef, never a *Config past its operation.
// CRC: crc-ConfigVendor.md | R4039, R4041, R4042
type configRef struct {
	vendor *configVendor
	snap   *Config
}

// fixedConfig is a configRef that always answers cfg.
func fixedConfig(cfg *Config) configRef { return configRef{snap: cfg} }

// get returns the snapshot, or vends when the ref is live. R4041
func (r configRef) get() *Config {
	if r.vendor != nil {
		return r.vendor.get()
	}
	return r.snap
}

// snapshot is the ref an operation binds: a live ref vends once, a fixed ref is
// returned as it is. R4041
func (r configRef) snapshot() configRef {
	if r.vendor != nil {
		return fixedConfig(r.vendor.get())
	}
	return r
}
