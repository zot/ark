package ark

// CRC: crc-Store.md

import (
	"bytes"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/zot/microfts2"
	"go.etcd.io/bbolt"
)

// Store manages ark's own `ark` bucket inside microfts2's bbolt database for
// missing files, unresolved files, settings, and tag tracking.
// CRC: crc-Store.md | R2975
type Store struct {
	// bolt is microfts2's shared *bbolt.DB; ark does not own it. The `ark`
	// bucket is obtained per txn via arkBucket(tx) — there is no
	// persistent handle (DBIs do not exist in bbolt).
	// CRC: crc-DB.md | R2975, R2976
	bolt *bbolt.DB
	// filesForChunk resolves a chunkID to the fileids that reference it,
	// using the provided bbolt txn (must read microfts2's C records).
	// Set by the DB during Open via SetChunkResolver. May be nil during
	// Init (e.g. in tests that exercise Store directly without microfts2).
	// CRC: crc-Store.md | R1887, R1888
	filesForChunk func(txn *bbolt.Tx, chunkID uint64) []uint64
	// chunksForFile resolves a fileID to the chunkids it references.
	// Opens its own View (microfts2 FileInfoByID isn't txn-aware). Called
	// before the V-record scan so the resolver runs outside the scan's
	// txn. CRC: crc-Store.md | R1889
	chunksForFile func(fileID uint64) []uint64
	// tmp is the in-memory tag overlay for tmp:// content. Reads union
	// LMDB results with overlay results; chunkid- and fileid-keyed
	// writes dispatch by high bit of the id (overlay ids count down
	// from MaxUint64).
	// CRC: crc-Store.md | R1946, R1947
	tmp *TmpTagStore
	// tvids is the shared tvid → (tag, value) resolver. Loaded once
	// from V records during DB.Open via LoadTvidMap; maintained by
	// TvidTxn during indexing writes.
	// CRC: crc-Store.md | R1953, R1958
	tvids *TvidMap
	// extmap supplies per-tag virtual contribution counts for the
	// T-total query path. Set by DB.Open after ExtMap.Rebuild; nil
	// in test paths that don't go through DB.
	// CRC: crc-Store.md | R2010
	extmap *ExtMap
}

// SetTmpTagStore wires the in-memory tag overlay. Called by DB after
// the overlay is constructed.
// CRC: crc-Store.md | R1941, R1946
func (s *Store) SetTmpTagStore(tmp *TmpTagStore) {
	s.tmp = tmp
}

// SetExtMap wires the in-memory @ext routing state. Called by DB.Open
// after ExtMap.Rebuild so TagCounts can augment T-totals with
// virtual ext-routed contributions.
// CRC: crc-Store.md | R2010
func (s *Store) SetExtMap(m *ExtMap) {
	s.extmap = m
}

// TvidMap returns the resolver. Always non-nil after OpenStore.
// CRC: crc-Store.md | R1953
func (s *Store) TvidMap() *TvidMap {
	return s.tvids
}

// LoadTvidMap performs the one-time V-prefix scan that populates the
// resolver with OriginPersistent entries. Called by DB.Open after the
// tag-store schema check passes. CRC: crc-Store.md | R1958
func (s *Store) LoadTvidMap() error {
	return s.tvids.LoadFromStore(s)
}

// SetChunkResolver wires both directions of the chunkID↔fileID resolver.
// Called by DB.Open after microfts2 is ready.
//   - toFiles runs INSIDE the caller's txn (used by TagFiles).
//   - toChunks opens its OWN view (microfts2 FileInfoByID is not txn-aware);
//     called by FileTagValues before its main scan.
//
// CRC: crc-Store.md | R1887, R1889
func (s *Store) SetChunkResolver(toFiles func(txn *bbolt.Tx, chunkID uint64) []uint64, toChunks func(fileID uint64) []uint64) {
	s.filesForChunk = toFiles
	s.chunksForFile = toChunks
}

// UnresolvedRecord is a file that doesn't match any include or exclude pattern.
type UnresolvedRecord struct {
	Path      string `json:"path"`
	FirstSeen int64  `json:"firstSeen"`
	Dir       string `json:"dir"`
	// Reason says why the file was not indexed. R3356
	Reason string `json:"reason,omitempty"`
	// Symlink is the proposing link, present only for
	// UnresolvedReasonSymlink. The record is keyed on the target, so
	// without this the candidate cannot explain why a directory the user
	// may not recognise is being offered. R3357
	Symlink string `json:"symlink,omitempty"`
}

// Unresolved-file reasons — why ark noticed a file and did not index it.
// The three call for different responses (edit a pattern, add a chunker,
// add a source), so a bare list of unresolved paths cannot tell a reader
// what to do about any of them.
// CRC: crc-Store.md | R3356, R3358
const (
	// UnresolvedReasonUncovered: seen during a scan, matched no
	// include/exclude pattern. Resolved by editing patterns.
	UnresolvedReasonUncovered = "uncovered"
	// UnresolvedReasonUnindexable: no chunker handles this kind of file.
	// A statement about ark's current chunkers and not about the file, so
	// the record persists and adding a chunker revives every such
	// candidate with no user action. A reader may hide these by default
	// since they are normally the great majority — **hidden is never
	// excluded**, and excluding them would look identical on the day it
	// was done while silently losing the revival. R3358
	UnresolvedReasonUnindexable = "unindexable"
	// UnresolvedReasonSymlink: reached only through a symlink whose
	// target lies outside every source. Resolved by adding a source. Such
	// a candidate was never "seen during a scan" at all — the walker does
	// not reach outside a source, and the target is proposed by a
	// recorded link. R3355
	UnresolvedReasonSymlink = "symlink"
)

// I record field names — pseudo-enum for known config and operational fields.
// CRC: crc-Store.md | R1532, R1533
const (
	IFieldDotfiles        = "dotfiles"
	IFieldCaseInsensitive = "case_insensitive"
	IFieldEmbedCmd        = "embed_cmd"
	IFieldQueryCmd        = "query_cmd"
	IFieldTagModel        = "tag_model"
	IFieldDefaultInclude  = "default_include"
	IFieldDefaultExclude  = "default_exclude"
	IFieldStrategies      = "strategies"
	IFieldSources         = "sources"
	IFieldChunkers        = "chunkers"
	IFieldSessionTTL      = "session_ttl"
	IFieldSearchExclude   = "search_exclude"
	IFieldSystemExclude   = "system_exclude"
	IFieldEmbedTiers      = "embed_tiers"
	IFieldSchedule        = "schedule"
	// Operational fields
	IFieldNextTvid       = "next_tvid"
	IFieldScheduleConfig = "schedule_config"
)

// E record condition names.
// CRC: crc-Store.md | R1546
const (
	ECondModelMismatch     = "model_mismatch"
	ECondIndexStale        = "index_stale"
	ECondConfigCatastrophe = "config_catastrophe"
	// ECondSourceActivation reports a source whose per-source chunker hook
	// failed at config-resolve (R3219). Re-derived on every config load —
	// written when any source fails, deleted when none do — so fixing the
	// source and reloading clears it with no dismissal step.
	ECondSourceActivation = "source_activation"
	// ECondConfigParse reports a running server's reread of ark.toml that
	// failed while it kept its last good config (R3651). The file is the
	// witness: every successful load deletes it (R3652).
	ECondConfigParse = "config_parse"
)

// TagFileRecord is a per-(chunk, file) tag count returned by TagFiles.
// FileID is resolved from ChunkID via microfts2 FilesForChunk; a chunk
// shared across N files yields N records. File-level callers dedupe
// by FileID.
// CRC: crc-Store.md | R1888
type TagFileRecord struct {
	ChunkID uint64
	FileID  uint64
	Tag     string
	Count   uint32
}

// ChunkTagValues groups a chunkid with the tag-values extracted from
// that chunk. Used by UpdateTagValues / AppendTagValues to write
// V/F records keyed by chunkid. FileID is optional and populated by
// tmp:// callers so the overlay dispatcher can route the entry to
// TmpTagStore by fileid; persistent callers leave it zero.
// CRC: crc-Store.md | R1883, R1884, R1947
type ChunkTagValues struct {
	ChunkID uint64
	FileID  uint64
	Values  []TagValue
}

// TagCount is a tag name with its total count.
type TagCount struct {
	Tag   string `json:"tag"`
	Count uint32 `json:"count"`
}

// Key prefixes for the ark subdatabase.
const (
	prefixUnresolved     = 'U'
	prefixInfo           = 'I'
	prefixTagTotal       = 'T'
	prefixTagFile        = 'F'
	prefixTagDef         = 'D'
	prefixTagValue       = 'V'
	prefixEmbedValue     = "EV" // R1290, R1291: tag-value compound embeddings (EV = the only two-byte prefix; tag-name embeddings stay inline in T)
	prefixEmbedTerm      = "EW" // R3885: tag-value term embeddings, int8 (EC codec)
	prefixEmbedChunk     = "EC" // R1598: chunk-level embeddings
	prefixEmbedFileCent  = "EF" // R1599: file centroid (running sum + count)
	prefixEmbedDef       = "ED" // R2151: tag-definition embeddings
	prefixError          = 'E'  // R1543: persistent error conditions (E + name → JSON)
	prefixBookIndex      = 'B'  // R3214: bible book index (B + source + \0 + book + \0 + chapter → file path)
	prefixPageContent    = "PC" // R1720: per-page zlib-compressed chunk text blob
	prefixExtRouting     = 'X'  // R1989: @ext provenance (X[tvid_ext][target_chunkid] → routed_tvid varints)
	prefixSerial         = 'S'  // R2174: vector freshness side-index (S + original-key → varint serial)
	prefixEncoding       = 'N'  // R3660: a non-UTF-8 file's encoding (N + fileid:8 → JSON FileEncodingRecord); absent for UTF-8
	prefixLink           = 'L'  // R3383: this path is a directory symlink (L + path → empty). The FACT only — everything derived from the target is rebuilt from the filesystem
	prefixHotCorrelation = "HC" // R2226: tag → top-K chunks cosine cache (HC + tag + chunkid:8 → score:float64)
	// prefixDiscussed is the first occupant of the `R` recall-feature
	// namespace; future R* records (proposals, processed-stamps, etc.)
	// follow the same two-letter convention. R2648, R2649
	prefixDiscussed = "RD"
	// Derived-tag records (statistical attach-proposal pass). The
	// derivation pass writes RC + RF as a side effect of
	// `ark connections recall --propose`; the Tag Forge writes RJ via
	// Store.RejectDerived. R2664–R2666
	prefixDerivedCandidate = "RC" // R3058 — RC + source_tvid varint + target_chunkid varint → varint tally
	prefixDerivedRejection = "RJ" // R3059, R2874: Recall Judgment — RJ + source_tvid varint + target_chunkid varint → signed-varint(score) + 8-byte BE unix nanos
	prefixDerivedFreshness = "RF" // R2666 — RF + chunkid varint → varint serial
	// prefixSurfaceCooldown is the per-(session, chunk) surface-cooldown
	// sibling of RD — keyed by chunk instead of tag-value. R2882
	prefixSurfaceCooldown = "RM" // R2882 — RM + session + \x00 + chunkid varint → 8-byte BE unix nanos (last surfaced)
)

// Reserved tag names used by the routing/identity machinery.
const (
	tagExt = "ext" // R1991: @ext compound tag (source-side)
	tagID  = "id"  // R1986: @id identity tag (UUID branch of ext target resolution)
)

// arkBucketName is ark's bucket inside microfts2's shared bbolt database.
// A bbolt.Tx spans this bucket and microfts2's "fts" bucket, so cross-repo
// reads/writes stay atomic.
// CRC: crc-DB.md | R2975, R2976
var arkBucketName = []byte("ark")

// errNotFound mirrors lmdb.IsNotFound's sentinel so the ported read paths
// keep their original (value, err) control flow. bbolt's Bucket.Get returns
// a nil slice for an absent key; bGet maps that to errNotFound.
// CRC: crc-Store.md | R2979
var errNotFound = errors.New("ark: key not found")

func isNotFound(err error) bool { return errors.Is(err, errNotFound) }

// arkFill is the FillPercent every write sets on the ark bucket: id keys
// are ordered, so new records mostly append at the right edge, and a page
// split there keeps this fill (bbolt's default 0.5 would leave it half empty).
const arkFill = 0.9

// arkBucket returns the ark bucket in txn, setting its FillPercent to arkFill
// when txn is writable. bbolt caches the handle per writable txn and reads
// FillPercent when it splits pages at commit, so one set covers the txn.
// CRC: crc-Store.md | R3844
func arkBucket(txn *bbolt.Tx) *bbolt.Bucket {
	b := txn.Bucket(arkBucketName)
	if b != nil && txn.Writable() {
		b.FillPercent = arkFill
	}
	return b
}

// bGet reads key from the ark bucket. Returns errNotFound when the key is
// absent (bbolt Get → nil), preserving the lmdb.Txn.Get contract callers
// were written against. The returned slice is valid only within txn.
// CRC: crc-Store.md | R2979
func bGet(txn *bbolt.Tx, key []byte) ([]byte, error) {
	if v := arkBucket(txn).Get(key); v != nil {
		return v, nil
	}
	return nil, errNotFound
}

// bPut writes key→val into the ark bucket.
// CRC: crc-Store.md | R2979
func bPut(txn *bbolt.Tx, key, val []byte) error {
	return arkBucket(txn).Put(key, val)
}

// bDel removes key from the ark bucket. bbolt returns no error for a missing
// key, so the lmdb IsNotFound delete-guards become no-ops.
// CRC: crc-Store.md | R2979
func bDel(txn *bbolt.Tx, key []byte) error {
	return arkBucket(txn).Delete(key)
}

// OpenStore opens or creates ark's bucket inside microfts2's bbolt database.
// ark does not own the database — db is microfts2's handle (fts.DB()).
// CRC: crc-Store.md | R6, R2975
func OpenStore(db *bbolt.DB) (*Store, error) {
	err := db.Update(func(txn *bbolt.Tx) error {
		_, err := txn.CreateBucketIfNotExists(arkBucketName)
		return err
	})
	if err != nil {
		return nil, fmt.Errorf("open ark bucket: %w", err)
	}
	return &Store{bolt: db, tvids: NewTvidMap()}, nil
}

// AddUnresolved records an unresolved file.
func (s *Store) AddUnresolved(path, dir string) error {
	return s.AddUnresolvedRecord(UnresolvedRecord{Path: path, Dir: dir})
}

// AddUnresolvedRecord stores a candidate with everything it carries — the
// reason it was not indexed (R3356) and, for a symlink-reason record, the link
// that proposed it (R3357).
//
// This exists because the two-argument form silently dropped both. A record
// keyed on the *target* with no proposing link cannot explain itself: it
// offers the user a directory they may not recognise with no indication of
// what asked for it, and nothing can later tell whether the proposal is still
// live. FirstSeen is stamped here so callers never have to.
// CRC: crc-Store.md | R3356, R3357
func (s *Store) AddUnresolvedRecord(rec UnresolvedRecord) error {
	if rec.FirstSeen == 0 {
		rec.FirstSeen = time.Now().UnixNano()
	}
	val, err := json.Marshal(rec)
	if err != nil {
		return err
	}
	key := unresolvedKey(rec.Path)
	return s.bolt.Update(func(txn *bbolt.Tx) error {
		return bPut(txn, key, val)
	})
}

// SyncUnresolved stores a batch of unresolved candidates in one write
// transaction. A reconcile walk reports every unresolved file it meets, about
// 12,000 on the live index, so it reads each stored record first and writes
// only those absent or whose reason, dir or symlink differs, keeping an
// existing record's FirstSeen. When nothing differs it opens no write
// transaction at all. It returns how many records it wrote.
// CRC: crc-Store.md | R3762
func (s *Store) SyncUnresolved(recs []UnresolvedRecord) (int, error) {
	now := time.Now().UnixNano()
	var keys, vals [][]byte
	err := s.bolt.View(func(txn *bbolt.Tx) error {
		b := arkBucket(txn)
		for _, rec := range recs {
			key := unresolvedKey(rec.Path)
			if old := b.Get(key); old != nil {
				var prev UnresolvedRecord
				if json.Unmarshal(old, &prev) == nil {
					if prev.Reason == rec.Reason && prev.Dir == rec.Dir && prev.Symlink == rec.Symlink {
						continue
					}
					rec.FirstSeen = prev.FirstSeen
				}
			}
			if rec.FirstSeen == 0 {
				rec.FirstSeen = now
			}
			val, err := json.Marshal(rec)
			if err != nil {
				return err
			}
			keys = append(keys, key)
			vals = append(vals, val)
		}
		return nil
	})
	if err != nil || len(keys) == 0 {
		return 0, err
	}
	err = s.bolt.Update(func(txn *bbolt.Tx) error {
		for i, k := range keys {
			if err := bPut(txn, k, vals[i]); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		return 0, err
	}
	return len(keys), nil
}

// linkKey builds the L-record key: the prefix byte plus the link's own path.
// CRC: crc-Store.md | R3383
func linkKey(path string) []byte {
	return append([]byte{byte(prefixLink)}, []byte(path)...)
}

// AddLink records that a path is a directory symlink.
//
// The value is empty on purpose. R3383 persists the *fact* and nothing
// derived from it: storing the target would be storing a resolution, and a
// stored resolution for `a → b → c` goes wrong when the middle link is
// repointed while both ends stay untouched — the staleness the deleted
// back-pointer machinery existed to chase. Everything else is rebuilt from
// the filesystem by one readlink chain per record.
//
// Both tracked and proposed links are recorded, because both *are* directory
// symlinks; which one a link is today is re-derived by Rebuild against the
// current config, and that is what lets a user add links and sources in
// either order.
// CRC: crc-Store.md | R3383, R3381
func (s *Store) AddLink(path string) error {
	key := linkKey(filepath.Clean(ExpandTilde(path)))
	return s.bolt.Update(func(txn *bbolt.Tx) error { return bPut(txn, key, nil) })
}

// RemoveLink forgets a path that is no longer a directory symlink.
// CRC: crc-Store.md | R3383
func (s *Store) RemoveLink(path string) error {
	key := linkKey(filepath.Clean(ExpandTilde(path)))
	return s.bolt.Update(func(txn *bbolt.Tx) error { return bDel(txn, key) })
}

// ListLinks returns every recorded directory-symlink path. This is Rebuild's
// input at startup (R3383): without it the table is empty in any process that
// has not itself scanned, and every door then resolves against nothing.
// CRC: crc-Store.md | R3383
func (s *Store) ListLinks() ([]string, error) {
	var out []string
	err := s.bolt.View(func(txn *bbolt.Tx) error {
		return scanPrefix(txn, []byte{byte(prefixLink)}, func(k, _ []byte) error {
			out = append(out, string(k[1:]))
			return nil
		})
	})
	return out, err
}

// RemoveUnresolved removes an unresolved file record.
func (s *Store) RemoveUnresolved(path string) error {
	key := unresolvedKey(path)
	return s.bolt.Update(func(txn *bbolt.Tx) error {
		return bDel(txn, key)
	})
}

// RemoveUnresolvedPaths removes the unresolved records of every path that has
// one, in one write transaction, and opens none when no path has a record.
// CRC: crc-Store.md | R4026
func (s *Store) RemoveUnresolvedPaths(paths []string) error {
	var dead [][]byte
	err := s.bolt.View(func(txn *bbolt.Tx) error {
		b := arkBucket(txn)
		for _, p := range paths {
			if key := unresolvedKey(p); b.Get(key) != nil {
				dead = append(dead, key)
			}
		}
		return nil
	})
	if err != nil || len(dead) == 0 {
		return err
	}
	return s.bolt.Update(func(txn *bbolt.Tx) error {
		for _, k := range dead {
			if err := bDel(txn, k); err != nil {
				return err
			}
		}
		return nil
	})
}

// ListUnresolved returns all unresolved file records.
func (s *Store) ListUnresolved() ([]UnresolvedRecord, error) {
	var records []UnresolvedRecord
	err := s.bolt.View(func(txn *bbolt.Tx) error {
		return scanPrefix(txn, []byte{byte(prefixUnresolved)}, func(k, v []byte) error {
			var rec UnresolvedRecord
			if e := json.Unmarshal(v, &rec); e == nil {
				records = append(records, rec)
			}
			return nil
		})
	})
	return records, err
}

// CleanUnresolved removes unresolved entries for files no longer on disk.
// Called from the scan/refresh paths (db.go) so vanished unresolved files
// drop out silently.
// CRC: crc-Store.md | R106, R3763
func (s *Store) CleanUnresolved() error {
	records, err := s.ListUnresolved()
	if err != nil {
		return err
	}
	var dead [][]byte
	for _, rec := range records {
		if !unresolvedIsLive(rec) {
			dead = append(dead, unresolvedKey(rec.Path))
		}
	}
	if len(dead) == 0 {
		return nil
	}
	// R3763: one write transaction for every dead record, not one each.
	return s.bolt.Update(func(txn *bbolt.Tx) error {
		for _, k := range dead {
			if err := bDel(txn, k); err != nil {
				return err
			}
		}
		return nil
	})
}

// unresolvedIsLive reports whether a candidate is still worth offering.
//
// For most records the test is the obvious one: the path is gone, so the
// candidate is gone. A **symlink**-reason record needs the opposite question
// asked, and asking the obvious one is a bug rather than an approximation
// (O197). Such a record is keyed on the *target*, which is a real directory
// living outside every source — the one thing that has emphatically not
// disappeared. What can disappear is the **proposal**: delete the link, or
// repoint it elsewhere, and nothing is asking for that target any more. Tested
// on the target instead, a withdrawn proposal survives every scan,
// indistinguishable from a live one.
//
// So the liveness of a proposal is the liveness of its proposer: the link must
// still exist and must still resolve to the target it proposed.
// CRC: crc-Store.md | R3357, R3355
func unresolvedIsLive(rec UnresolvedRecord) bool {
	if rec.Reason == UnresolvedReasonSymlink {
		if rec.Symlink == "" {
			// Written before the field was persisted; fall back to the
			// path test rather than dropping a record we cannot judge.
			_, err := os.Stat(rec.Path)
			return !os.IsNotExist(err) && !respelled(rec.Path) // R3629
		}
		resolved, err := filepath.EvalSymlinks(rec.Symlink)
		if err != nil {
			return false // the proposing link is gone or dangling
		}
		return filepath.Clean(resolved) == filepath.Clean(rec.Path)
	}
	// R3629: on a case-insensitive filesystem a renamed file's old spelling
	// still stats, so existence alone would keep its record forever.
	_, err := os.Stat(rec.Path)
	return !os.IsNotExist(err) && !respelled(rec.Path)
}

// ResolveByPattern removes unresolved records where the path matches any pattern.
func (s *Store) ResolveByPattern(patterns []string, matcher *Matcher) error {
	return s.bolt.Update(func(txn *bbolt.Tx) error {
		return scanPrefix(txn, []byte{byte(prefixUnresolved)}, func(k, v []byte) error {
			var rec UnresolvedRecord
			if e := json.Unmarshal(v, &rec); e == nil {
				for _, pat := range patterns {
					if matcher.Match(pat, rec.Path, "", false) {
						return bDel(txn, k)
					}
				}
			}
			return nil
		})
	})
}

// --- I record helpers (per-field config storage) ---
// CRC: crc-Store.md | R1537, R1538

func makeIKey(name string) []byte {
	key := make([]byte, 1+len(name))
	key[0] = byte(prefixInfo)
	copy(key[1:], name)
	return key
}

// IGet reads a single I record string value. Returns "" if not found.
// CRC: crc-Store.md | R1571 — per-field I records replace the monolithic
// GetSettings/PutSettings JSON-blob settings (supersedes R107).
func (s *Store) IGet(name string) (string, error) {
	var val string
	err := s.bolt.View(func(txn *bbolt.Tx) error {
		v, err := bGet(txn, makeIKey(name))
		if err != nil {
			return err
		}
		val = string(v)
		return nil
	})
	if isNotFound(err) {
		return "", nil
	}
	return val, err
}

// IPut writes a single I record string value.
func (s *Store) IPut(name, value string) error {
	return s.bolt.Update(func(txn *bbolt.Tx) error {
		return bPut(txn, makeIKey(name), []byte(value))
	})
}

// IDel deletes a single I record.
func (s *Store) IDel(name string) error {
	return s.bolt.Update(func(txn *bbolt.Tx) error {
		err := bDel(txn, makeIKey(name))
		if isNotFound(err) {
			return nil
		}
		return err
	})
}

// ISetCounter writes an arbitrary uint64 to a counter I record. Used by
// callers that need to set bookmarks to specific values (e.g. the
// hot-correlations sweep advancing I:hcsweep to its high-water serial).
// CRC: crc-Store.md | R2230, R2236
func (s *Store) ISetCounter(name string, val uint64) error {
	return s.bolt.Update(func(txn *bbolt.Tx) error {
		return bPut(txn, makeIKey(name), []byte(strconv.FormatUint(val, 10)))
	})
}

// IGetCounter reads a uint64 counter I record. Returns 0 if not found.
func (s *Store) IGetCounter(name string) (uint64, error) {
	var val uint64
	err := s.bolt.View(func(txn *bbolt.Tx) error {
		v, err := bGet(txn, makeIKey(name))
		if err != nil {
			return err
		}
		val, _ = strconv.ParseUint(string(v), 10, 64)
		return nil
	})
	if isNotFound(err) {
		return 0, nil
	}
	return val, err
}

// WriteConfig writes all Config fields to per-name I records.
// CRC: crc-Store.md | R1532, R1534, R1535, R1539
func (s *Store) WriteConfig(cfg *Config) error {
	return s.bolt.Update(func(txn *bbolt.Tx) error {
		put := func(name, value string) error {
			return bPut(txn, makeIKey(name), []byte(value))
		}
		putJSON := func(name string, v any) error {
			data, err := json.Marshal(v)
			if err != nil {
				return err
			}
			return put(name, string(data))
		}

		if err := put(IFieldDotfiles, strconv.FormatBool(cfg.Dotfiles)); err != nil {
			return err
		}
		if err := put(IFieldCaseInsensitive, strconv.FormatBool(cfg.CaseInsensitive)); err != nil {
			return err
		}
		if err := put(IFieldEmbedCmd, cfg.EmbedCmd); err != nil {
			return err
		}
		if err := put(IFieldQueryCmd, cfg.QueryCmd); err != nil {
			return err
		}
		if err := put(IFieldTagModel, cfg.Embedding.Model); err != nil {
			return err
		}
		if err := put(IFieldSessionTTL, cfg.SessionTTL); err != nil {
			return err
		}
		if err := putJSON(IFieldDefaultInclude, cfg.DefaultInclude); err != nil {
			return err
		}
		if err := putJSON(IFieldDefaultExclude, cfg.DefaultExclude); err != nil {
			return err
		}
		if err := putJSON(IFieldStrategies, cfg.Strategies); err != nil {
			return err
		}
		if err := putJSON(IFieldSources, cfg.allSources()); err != nil { // R3807
			return err
		}
		if err := putJSON(IFieldChunkers, cfg.Chunkers); err != nil {
			return err
		}
		// R3589: the effective lists, so a change of default reads as a change.
		if err := putJSON(IFieldSearchExclude, cfg.SearchExcludes()); err != nil {
			return err
		}
		if err := putJSON(IFieldSystemExclude, cfg.SystemExcludes()); err != nil {
			return err
		}
		if err := putJSON(IFieldEmbedTiers, cfg.Embedding.Tiers); err != nil {
			return err
		}
		return putJSON(IFieldSchedule, cfg.Schedule)
	})
}

// ReadConfig reads all known I record names and reconstructs a Config.
// Returns nil if no I records exist (fresh DB before Init).
// CRC: crc-Store.md | R1532, R1540
func (s *Store) ReadConfig() (*Config, error) {
	var cfg Config
	found := false
	err := s.bolt.View(func(txn *bbolt.Tx) error {
		get := func(name string) string {
			v, err := bGet(txn, makeIKey(name))
			if err != nil {
				return ""
			}
			found = true
			return string(v)
		}
		getJSON := func(name string, dest any) {
			v := get(name)
			if v != "" {
				json.Unmarshal([]byte(v), dest)
			}
		}

		cfg.Dotfiles, _ = strconv.ParseBool(get(IFieldDotfiles))
		cfg.CaseInsensitive, _ = strconv.ParseBool(get(IFieldCaseInsensitive))
		cfg.EmbedCmd = get(IFieldEmbedCmd)
		cfg.QueryCmd = get(IFieldQueryCmd)
		cfg.Embedding.Model = get(IFieldTagModel)
		cfg.SessionTTL = get(IFieldSessionTTL)
		getJSON(IFieldDefaultInclude, &cfg.DefaultInclude)
		getJSON(IFieldDefaultExclude, &cfg.DefaultExclude)
		getJSON(IFieldStrategies, &cfg.Strategies)
		getJSON(IFieldSources, &cfg.Sources)
		getJSON(IFieldChunkers, &cfg.Chunkers)
		getJSON(IFieldSearchExclude, &cfg.SearchExclude)
		getJSON(IFieldSystemExclude, &cfg.SystemExclude)
		getJSON(IFieldEmbedTiers, &cfg.Embedding.Tiers)
		getJSON(IFieldSchedule, &cfg.Schedule)
		return nil
	})
	if err != nil {
		return nil, err
	}
	if !found {
		return nil, nil
	}
	cfg.splitDisabledSources() // R3807: a recovered config keeps them off
	return &cfg, nil
}

// --- E record helpers (persistent error conditions) ---
// CRC: crc-Store.md | R1543, R1544, R1545

func makeEKey(name string) []byte {
	// E prefix is shared with EV, so use "E:" + name to avoid collision
	key := make([]byte, 2+len(name))
	key[0] = byte(prefixError)
	key[1] = ':'
	copy(key[2:], name)
	return key
}

// WriteERecord writes a persistent error condition.
func (s *Store) WriteERecord(name string, payload any) error {
	data, err := json.Marshal(payload)
	if err != nil {
		return err
	}
	return s.bolt.Update(func(txn *bbolt.Tx) error {
		return bPut(txn, makeEKey(name), data)
	})
}

// ReadERecords scans all E: prefix records.
// Warnings returns the outstanding E-record conditions in the form that
// travels in StatusInfo — condition name → its stored text. Separate from
// ReadERecords because the wire form is a plain map a JSON round-trip
// preserves, and because keeping the conversion here lets it be tested
// against a bare Store rather than a whole DB.
// CRC: crc-Store.md | R3395
func (s *Store) Warnings() (map[string]string, error) {
	records, err := s.ReadERecords()
	if err != nil {
		return nil, err
	}
	warnings := make(map[string]string, len(records))
	for name, cond := range records {
		warnings[name] = string(cond)
	}
	return warnings, nil
}

func (s *Store) ReadERecords() (map[string]json.RawMessage, error) {
	result := make(map[string]json.RawMessage)
	err := s.bolt.View(func(txn *bbolt.Tx) error {
		return scanPrefix(txn, []byte{byte(prefixError), ':'}, func(k, v []byte) error {
			// scanPrefix hands fn its own copy of v, safe to retain.
			result[string(k[2:])] = json.RawMessage(v)
			return nil
		})
	})
	return result, err
}

// DeleteERecord removes one E record.
func (s *Store) DeleteERecord(name string) error {
	return s.bolt.Update(func(txn *bbolt.Tx) error {
		err := bDel(txn, makeEKey(name))
		if isNotFound(err) {
			return nil
		}
		return err
	})
}

// ClearERecords deletes all E: prefix records.
func (s *Store) ClearERecords() error {
	return s.bolt.Update(func(txn *bbolt.Tx) error {
		return scanPrefix(txn, []byte{byte(prefixError), ':'}, func(k, _ []byte) error {
			return bDel(txn, k)
		})
	})
}

// (UpdateTags / AppendTags / RemoveTags removed; their function is now
// expressed via UpdateTagValues / AppendTagValues / RemoveTagValues which
// take ChunkTagValues.)
// CRC: crc-Store.md | R1885

// ListTags returns all tags with their total counts. Unions inline
// T records with ExtMap virtual tag names and TmpTagStore overlay
// tag names; counts are summed across sources. Honors tag source
// parity.
// CRC: crc-Store.md | R2344, R2345, R119
func (s *Store) ListTags() ([]TagCount, error) {
	counts := make(map[string]uint32)
	err := s.bolt.View(func(txn *bbolt.Tx) error {
		return scanPrefix(txn, []byte{byte(prefixTagTotal)}, func(k, v []byte) error {
			if len(k) >= 2 && len(v) >= 4 {
				count := binary.BigEndian.Uint32(v[:4])
				if count > 0 {
					counts[string(k[1:])] = count
				}
			}
			return nil
		})
	})
	if err != nil {
		return nil, err
	}
	if s.extmap != nil {
		for _, name := range s.extmap.VirtualTagNames() {
			counts[name] += uint32(s.extmap.VirtualTagCount(name))
		}
	}
	if s.tmp != nil {
		for _, name := range s.tmp.TagNames() {
			counts[name] += uint32(s.tmp.TagCounts([]string{name})[name])
		}
	}
	tags := make([]TagCount, 0, len(counts))
	for name, count := range counts {
		if count > 0 {
			tags = append(tags, TagCount{Tag: name, Count: count})
		}
	}
	return tags, nil
}

// TagCounts returns counts for specific tags. Augments the LMDB
// F-driven T count with ExtMap.VirtualTagCount (ext-routed
// contributions — multi-set V semantics, routed tag tvids do not
// write F records at the target chunkid) and TmpTagStore.TagCounts
// (tmp:// overlay contributions). Honors tag source parity.
// CRC: crc-Store.md | R2010, R2344, R2346
func (s *Store) TagCounts(tags []string) ([]TagCount, error) {
	var virtual map[string]int
	if s.extmap != nil {
		virtual = s.extmap.VirtualTagCounts(tags)
	}
	var overlay map[string]int
	if s.tmp != nil {
		overlay = s.tmp.TagCounts(tags)
	}
	var results []TagCount
	err := s.bolt.View(func(txn *bbolt.Tx) error {
		for _, tag := range tags {
			tk := tagTotalKey(tag)
			v, err := bGet(txn, tk)
			extra := uint32(virtual[tag]) + uint32(overlay[tag])
			if isNotFound(err) {
				results = append(results, TagCount{Tag: tag, Count: extra})
				continue
			}
			if err != nil {
				return err
			}
			if len(v) >= 4 {
				results = append(results, TagCount{
					Tag:   tag,
					Count: binary.BigEndian.Uint32(v[:4]) + extra,
				})
			}
		}
		return nil
	})
	return results, err
}

// TagFiles returns per-(chunk, file) records for the given tags. F records
// are keyed by chunkid; each is fanned out to one record per file
// referencing the chunk (via filesForChunk). File-level callers dedupe
// by FileID.
// CRC: crc-Store.md | R1888
func (s *Store) TagFiles(tags []string) ([]TagFileRecord, error) {
	tagSet := make(map[string]bool, len(tags))
	for _, t := range tags {
		tagSet[t] = true
	}

	var records []TagFileRecord
	err := s.bolt.View(func(txn *bbolt.Tx) error {
		if err := scanPrefix(txn, []byte{byte(prefixTagFile)}, func(k, v []byte) error {
			if len(v) < 4 {
				return nil
			}
			chunkID, tag, ok := parseFKey(k)
			if !ok || !tagSet[tag] {
				return nil
			}
			count := binary.BigEndian.Uint32(v[:4])
			if s.filesForChunk == nil {
				records = append(records, TagFileRecord{
					ChunkID: chunkID,
					Tag:     tag,
					Count:   count,
				})
				return nil
			}
			for _, fid := range s.filesForChunk(txn, chunkID) {
				records = append(records, TagFileRecord{
					ChunkID: chunkID,
					FileID:  fid,
					Tag:     tag,
					Count:   count,
				})
			}
			return nil
		}); err != nil {
			return err
		}
		// CRC: crc-Store.md | R2120 — ext-routed targets need fileid
		// resolution against the same txn; ExtTagFiles is chunkid-only.
		if s.extmap != nil && s.filesForChunk != nil {
			for _, ext := range s.extmap.ExtTagFiles(tags) {
				for _, fid := range s.filesForChunk(txn, ext.ChunkID) {
					records = append(records, TagFileRecord{
						ChunkID: ext.ChunkID,
						FileID:  fid,
						Tag:     ext.Tag,
						Count:   ext.Count,
					})
				}
			}
		}
		return nil
	})
	if err != nil {
		return records, err
	}
	if s.tmp != nil {
		records = append(records, s.tmp.TagFiles(tags)...)
	}
	return records, nil
}

// adjustTagTotal increments or decrements a T record within an existing transaction.
func (s *Store) adjustTagTotal(txn *bbolt.Tx, tag string, delta int64) error {
	tk := tagTotalKey(tag)
	var current uint32
	var trailing []byte // preserves embedding vector if present
	v, err := bGet(txn, tk)
	if err == nil && len(v) >= 4 {
		current = binary.BigEndian.Uint32(v[:4])
		if len(v) > 4 {
			trailing = v[4:]
		}
	} else if !isNotFound(err) && err != nil {
		return err
	}

	newVal := int64(current) + delta
	if newVal <= 0 {
		// Remove the T record entirely (including any embedding)
		bDel(txn, tk)
		return nil
	}

	val := make([]byte, 4, 4+len(trailing))
	binary.BigEndian.PutUint32(val, uint32(newVal))
	val = append(val, trailing...)
	return bPut(txn, tk, val)
}

func tagTotalKey(tag string) []byte {
	key := make([]byte, 1+len(tag))
	key[0] = byte(prefixTagTotal)
	copy(key[1:], tag)
	return key
}

// tagFileKey builds an F record key: F + chunkID (ordered varint) + tag.
// CRC: crc-Store.md | R1874, R3840
func tagFileKey(chunkID uint64, tag string) []byte {
	key := microfts2.AppendKeyID([]byte{byte(prefixTagFile)}, chunkID)
	return append(key, tag...)
}

// parseFKey extracts chunkID and tag from an F record key.
// Returns (chunkID, tag, ok). CRC: crc-Store.md | R1874
func parseFKey(k []byte) (uint64, string, bool) {
	if len(k) < 2 || k[0] != byte(prefixTagFile) {
		return 0, "", false
	}
	chunkID, n := microfts2.KeyID(k[1:]) // R3840
	if n <= 0 {
		return 0, "", false
	}
	return chunkID, string(k[1+n:]), true
}

// scanPrefix iterates all keys with the given prefix, calling fn for each.
// fn receives the cursor (for mutations like Del), key, and value.
// scanPrefix walks every key under prefix in ark's bucket. bbolt forbids
// mutating a bucket while a cursor over it is live, so it first collects all
// matching (key, value) pairs — copying the bytes so they outlive the walk —
// then invokes fn for each. This lets a delete-during-scan caller safely call
// bDel(txn, k) (or any write) from fn against the now-cursorless bucket,
// replacing the lmdb cur.Del(0) idiom. The snapshot also means deletes made
// during the callback phase never perturb the iteration.
// CRC: crc-Store.md | R2980
func scanPrefix(txn *bbolt.Tx, prefix []byte, fn func(k, v []byte) error) error {
	type kv struct{ k, v []byte }
	var items []kv
	c := arkBucket(txn).Cursor()
	for k, v := c.Seek(prefix); k != nil && bytes.HasPrefix(k, prefix); k, v = c.Next() {
		items = append(items, kv{append([]byte(nil), k...), append([]byte(nil), v...)})
	}
	for _, it := range items {
		if err := fn(it.k, it.v); err != nil {
			return err
		}
	}
	return nil
}

// FileEncodingRecord is the N record's value: the encoding of an indexed file
// that is not UTF-8, and whether ark may write it back (R3661).
type FileEncodingRecord struct {
	Encoding FileEncoding `json:"encoding"`
	Writable bool         `json:"writable"`
}

// CRC: crc-Store.md | R3660, R3842 — N record key: 'N' + fileid (ordered varint)
func encodingKey(fileid uint64) []byte {
	return microfts2.AppendKeyID([]byte{byte(prefixEncoding)}, fileid)
}

// WriteFileEncoding records a non-UTF-8 file's encoding.
// CRC: crc-Store.md | R3660
func (s *Store) WriteFileEncoding(fileid uint64, rec FileEncodingRecord) error {
	data, err := json.Marshal(rec)
	if err != nil {
		return err
	}
	return s.bolt.Update(func(txn *bbolt.Tx) error {
		return bPut(txn, encodingKey(fileid), data)
	})
}

// ReadFileEncoding returns a file's N record; ok is false for a UTF-8 file,
// which has none.
// CRC: crc-Store.md | R3660
func (s *Store) ReadFileEncoding(fileid uint64) (rec FileEncodingRecord, ok bool, err error) {
	err = s.bolt.View(func(txn *bbolt.Tx) error {
		v, getErr := bGet(txn, encodingKey(fileid))
		if isNotFound(getErr) {
			return nil
		}
		if getErr != nil {
			return getErr
		}
		ok = true
		return json.Unmarshal(v, &rec)
	})
	return rec, ok, err
}

// DeleteFileEncoding removes a file's N record, if any. It looks first, so a
// UTF-8 file, which never has one, costs a read rather than a write.
// CRC: crc-Store.md | R3660
func (s *Store) DeleteFileEncoding(fileid uint64) error {
	if _, ok, err := s.ReadFileEncoding(fileid); err != nil || !ok {
		return err
	}
	return s.bolt.Update(func(txn *bbolt.Tx) error {
		return s.DeleteFileEncodingInTxn(txn, fileid)
	})
}

// DeleteFileEncodingInTxn removes a file's N record inside an existing
// transaction, as the remove callback does with the EF centroid.
// CRC: crc-Store.md | R3660
func (s *Store) DeleteFileEncodingInTxn(txn *bbolt.Tx, fileid uint64) error {
	err := bDel(txn, encodingKey(fileid))
	if isNotFound(err) {
		return nil
	}
	return err
}

// CRC: crc-Store.md | R105 — U record key: 'U' + path bytes
func unresolvedKey(path string) []byte {
	key := make([]byte, 1+len(path))
	key[0] = byte(prefixUnresolved)
	copy(key[1:], path)
	return key
}

// tagDefKey builds a D prefix key: D + tagname + \x00 + fileid.
//
// The trailing fileid is why one tag can hold several definitions at once,
// each attributed to its source file. A pattern file's derived definition and
// a hand-written @tag: line elsewhere in the corpus therefore coexist rather
// than one clobbering the other, and neither claims precedence (R3276).
// CRC: crc-Store.md | R504, R3276, R3841
func tagDefKey(tag string, fileid uint64) []byte {
	return tagIDKey(string(prefixTagDef), tag, fileid)
}

// tagIDKey builds a key that puts a tagname before an id (D, ED, HC):
// prefix + tag + \x00 + id as an ordered varint. The ordered varint reads
// only forward and its one-byte form overlaps ASCII, so the NUL is what
// tells where the tag ends; tagnames never contain one.
// CRC: crc-Store.md | R3840, R3841
func tagIDKey(prefix, tag string, id uint64) []byte {
	key := make([]byte, 0, len(prefix)+len(tag)+1+9)
	key = append(key, prefix...)
	key = append(key, tag...)
	key = append(key, 0)
	return microfts2.AppendKeyID(key, id)
}

// tagIDPrefix is the scan prefix for one tag's records under a tagIDKey
// class: prefix + tag + \x00, which a longer tag sharing the same start
// cannot match.
// CRC: crc-Store.md | R3841
func tagIDPrefix(prefix, tag string) []byte {
	return append([]byte(prefix+tag), 0)
}

// parseTagIDKey splits a tagIDKey key after its prefixLen-byte prefix into
// its tag and id. ok is false unless the key is exactly tag + \x00 + one
// ordered varint.
// CRC: crc-Store.md | R3841
func parseTagIDKey(k []byte, prefixLen int) (tag string, id uint64, ok bool) {
	if len(k) <= prefixLen {
		return "", 0, false
	}
	rest := k[prefixLen:]
	i := bytes.IndexByte(rest, 0)
	if i < 0 {
		return "", 0, false
	}
	id, n := microfts2.KeyID(rest[i+1:])
	if n <= 0 || i+1+n != len(rest) {
		return "", 0, false
	}
	return string(rest[:i]), id, true
}

// TagDefRecord is a tag definition from LMDB.
type TagDefRecord struct {
	Tag         string
	Description string
	FileID      uint64
}

// UpdateTagDefs replaces all D records for a fileid with new definitions.
// ED records for the same fileid are dropped in the same transaction so
// stale embeddings never outlive their definitions; the next batch-embed
// pass picks up the new (tag, fileid) pairs as missing. SED side-index
// entries for the dropped EDs are also removed.
// CRC: crc-Store.md | R2154, R2186, R505
func (s *Store) UpdateTagDefs(fileid uint64, defs map[string]string) error {
	return s.bolt.Update(func(txn *bbolt.Tx) error {
		deleteTagDefsInTxn(txn, map[uint64]bool{fileid: true})
		for tag, desc := range defs {
			if err := bPut(txn, tagDefKey(tag, fileid), []byte(desc)); err != nil {
				return err
			}
		}
		return nil
	})
}

// deleteTagDefsInTxn deletes the D and ED records of every fileid in the set,
// in one walk of each prefix. Both key forms end with a NUL and the fileid
// (tagIDKey), and the walk is bounded by tag-def count (~270 today), not file
// count, so a batch removal pays it once rather than once per file.
// CRC: crc-Store.md | R3801, R3802, R3841
func deleteTagDefsInTxn(txn *bbolt.Tx, fileIDs map[uint64]bool) {
	delByFileid := func(prefix []byte, prefixLen int) {
		_ = scanPrefix(txn, prefix, func(k, _ []byte) error {
			if _, fid, ok := parseTagIDKey(k, prefixLen); ok && fileIDs[fid] {
				return bDel(txn, k)
			}
			return nil
		})
	}
	delByFileid([]byte{byte(prefixTagDef)}, 1)
	delByFileid([]byte(prefixEmbedDef), len(prefixEmbedDef))                   // R2154
	delByFileid(serialKey([]byte(prefixEmbedDef), nil), 1+len(prefixEmbedDef)) // R2186
}

// RemoveTagDefs deletes all D records for a fileid. ED records for the
// same fileid are dropped in the same txn via UpdateTagDefs.
// CRC: crc-Store.md | R2155
func (s *Store) RemoveTagDefs(fileid uint64) error {
	return s.UpdateTagDefs(fileid, nil)
}

// AppendTagDefs adds D records without removing existing ones. Existing
// ED records for unchanged (tag, fileid) pairs are left intact; newly
// added pairs become "missing" and are picked up by the next BatchEmbed.
// CRC: crc-Store.md | R2156, R511
func (s *Store) AppendTagDefs(fileid uint64, defs map[string]string) error {
	if len(defs) == 0 {
		return nil
	}
	return s.bolt.Update(func(txn *bbolt.Tx) error {
		for tag, desc := range defs {
			dk := tagDefKey(tag, fileid)
			if err := bPut(txn, dk, []byte(desc)); err != nil {
				return err
			}
		}
		return nil
	})
}

// ListTagDefs returns tag definitions from D records.
// If tags is empty, returns all. Otherwise filters to requested tags.
func (s *Store) ListTagDefs(tags []string) ([]TagDefRecord, error) {
	var results []TagDefRecord
	tagSet := make(map[string]bool, len(tags))
	for _, t := range tags {
		tagSet[t] = true
	}

	err := s.bolt.View(func(txn *bbolt.Tx) error {
		prefix := []byte{byte(prefixTagDef)}
		return scanPrefix(txn, prefix, func(k, v []byte) error {
			tag, fid, ok := parseTagIDKey(k, 1) // R3841
			if !ok || len(tagSet) > 0 && !tagSet[tag] {
				return nil
			}
			results = append(results, TagDefRecord{
				Tag:         tag,
				Description: string(v),
				FileID:      fid,
			})
			return nil
		})
	})
	return results, err
}

// --- Tag value index (V records) ---

// TagValueCount is a tag value with its prevalence: the multi-set
// count of chunk-contributions carrying it across the corpus (the
// number of V-blob varints, not distinct files).
// CRC: crc-Store.md | Seq: seq-tag-value-index.md | R1102
type TagValueCount struct {
	Value string `json:"value"`
	Count int    `json:"count"`
}

// tagValueFullKey builds a V record key with tvid: V[tagname]\x00[value]\x00[tvid varint]
// CRC: crc-Store.md | R1281
func tagValueFullKey(tag, value string, tvid uint64) []byte {
	base := make([]byte, 1+len(tag)+1+len(value)+1)
	base[0] = byte(prefixTagValue)
	copy(base[1:], tag)
	base[1+len(tag)] = 0
	copy(base[2+len(tag):], value)
	base[2+len(tag)+len(value)] = 0
	return encodeVarint(base, tvid)
}

// parseVKey extracts tag, value, and tvid from a V record key.
// Key format: V[tag]\x00[value]\x00[tvid varint]
// CRC: crc-Store.md | R1281, R1310
func parseVKey(k []byte) (tag, value string, tvid uint64, ok bool) {
	if len(k) < 3 || k[0] != byte(prefixTagValue) {
		return "", "", 0, false
	}
	// Find first null (tag/value separator)
	firstNull := bytes.IndexByte(k[1:], 0)
	if firstNull < 0 {
		return "", "", 0, false
	}
	firstNull++ // adjust for k[1:] offset
	// Find last null (value/tvid separator)
	lastNull := bytes.LastIndexByte(k, 0)
	if lastNull <= firstNull {
		// Old format without tvid — treat as tvid=0
		tag = string(k[1:firstNull])
		value = string(k[firstNull+1:])
		return tag, value, 0, true
	}
	tag = string(k[1:firstNull])
	value = string(k[firstNull+1 : lastNull])
	tvid, _ = binary.Uvarint(k[lastNull+1:])
	return tag, value, tvid, true
}

// tagValuePrefix builds the scan prefix: V[tagname]\x00[prefix]
func tagValuePrefix(tag, prefix string) []byte {
	p := make([]byte, 1+len(tag)+1+len(prefix))
	p[0] = byte(prefixTagValue)
	copy(p[1:], tag)
	p[1+len(tag)] = 0
	copy(p[2+len(tag):], prefix)
	return p
}

// encodeVarint appends a uint64 as unsigned LEB128.
func encodeVarint(buf []byte, v uint64) []byte {
	for v >= 0x80 {
		buf = append(buf, byte(v)|0x80)
		v >>= 7
	}
	return append(buf, byte(v))
}

// decodeVarints decodes all unsigned LEB128 values from a byte slice.
func decodeVarints(data []byte) []uint64 {
	var result []uint64
	i := 0
	for i < len(data) {
		var v uint64
		var shift uint
		for i < len(data) {
			b := data[i]
			i++
			v |= uint64(b&0x7F) << shift
			if b < 0x80 {
				break
			}
			shift += 7
		}
		result = append(result, v)
	}
	return result
}

// removeVarint removes a specific value from a varint-encoded blob.
// Returns the new blob and whether the value was found.
func removeVarint(data []byte, target uint64) ([]byte, bool) {
	var result []byte
	found := false
	i := 0
	for i < len(data) {
		start := i
		var v uint64
		var shift uint
		for i < len(data) {
			b := data[i]
			i++
			v |= uint64(b&0x7F) << shift
			if b < 0x80 {
				break
			}
			shift += 7
		}
		if v == target {
			found = true
		} else {
			result = append(result, data[start:i]...)
		}
	}
	return result, found
}

// UpdateTagValues writes V/F records keyed by chunkid for the given
// per-chunk tag-value bundles. Each chunkid is treated independently:
// V records gain the chunkid in their value; F[chunkid][tag] is written
// with count + tvid trailer; T totals are incremented for new
// (chunkid, tag) pairs.
//
// Idempotent: writing the same chunkid twice is safe — V records dedupe
// chunkids; F records are overwritten with the same content.
//
// CRC: crc-Store.md | Seq: seq-tag-value-index.md | R1873, R1874, R1875, R1876, R1883
func (s *Store) UpdateTagValues(chunkTags []ChunkTagValues) error {
	persistent, overlay := s.partitionChunkTags(chunkTags)
	for fileID, ct := range overlay {
		s.tmp.UpdateTagValues(fileID, ct)
	}
	if len(persistent) == 0 {
		return nil
	}
	tt := s.tvids.Begin()
	err := s.bolt.Update(func(txn *bbolt.Tx) error {
		for _, ct := range persistent {
			if err := s.writeChunkTagValuesInTxn(txn, tt, ct.ChunkID, ct.Values); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		tt.Abort()
		return err
	}
	tt.Commit()
	return nil
}

// partitionChunkTags splits chunk-tag groups by origin: LMDB-bound
// entries (chunkid high bit clear) go to a flat slice; overlay-bound
// entries (chunkid high bit set) bucket by FileID for the overlay
// dispatcher. Returns empty maps when the overlay isn't configured —
// overlay entries are dropped silently in that case (test paths).
// CRC: crc-Store.md | R1947
func (s *Store) partitionChunkTags(chunkTags []ChunkTagValues) ([]ChunkTagValues, map[uint64][]ChunkTagValues) {
	var persistent []ChunkTagValues
	overlay := map[uint64][]ChunkTagValues{}
	for _, ct := range chunkTags {
		if !IsOverlayID(ct.ChunkID) {
			persistent = append(persistent, ct)
			continue
		}
		if s.tmp == nil {
			continue
		}
		overlay[ct.FileID] = append(overlay[ct.FileID], ct)
	}
	return persistent, overlay
}

// AppendTagValues mirrors UpdateTagValues for the append path. Internally
// the same idempotent write for the persistent path — chunkid-keyed
// records don't distinguish "first write" from "append." Overlay
// entries route through TmpTagStore.AppendTagValues so existing
// chunks for the fileid are preserved.
// CRC: crc-Store.md | Seq: seq-tag-value-index.md | R1884, R1947
func (s *Store) AppendTagValues(chunkTags []ChunkTagValues) error {
	persistent, overlay := s.partitionChunkTags(chunkTags)
	for fileID, ct := range overlay {
		s.tmp.AppendTagValues(fileID, ct)
	}
	if len(persistent) == 0 {
		return nil
	}
	tt := s.tvids.Begin()
	err := s.bolt.Update(func(txn *bbolt.Tx) error {
		for _, ct := range persistent {
			if err := s.writeChunkTagValuesInTxn(txn, tt, ct.ChunkID, ct.Values); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		tt.Abort()
		return err
	}
	tt.Commit()
	return nil
}

// RemoveTagValues drops all F/V/T contributions of a chunkid. Used for
// orphan-chunkid cleanup driven by microfts2 callbacks (R1899, R1900).
// Dispatches by chunkid high bit: overlay chunkids route to
// TmpTagStore; persistent chunkids touch LMDB.
// CRC: crc-Store.md | Seq: seq-tag-value-index.md | R1899, R1900, R1947
func (s *Store) RemoveTagValues(chunkID uint64) error {
	if IsOverlayID(chunkID) {
		if s.tmp != nil {
			s.tmp.RemoveChunk(chunkID)
		}
		return nil
	}
	tt := s.tvids.Begin()
	err := s.bolt.Update(func(txn *bbolt.Tx) error {
		return s.removeChunkIDInTxn(txn, tt, chunkID)
	})
	if err != nil {
		tt.Abort()
		return err
	}
	tt.Commit()
	return nil
}

// RemoveFileTagValues clears every tag entry for a fileid. Overlay
// fileids dispatch to TmpTagStore.RemoveFile. Persistent fileids
// are a no-op at this entry point — their per-chunk cleanup runs
// through microfts2's RemovedChunkCallback during the LMDB removal.
// CRC: crc-Store.md | R1944, R1947
func (s *Store) RemoveFileTagValues(fileID uint64) {
	if IsOverlayID(fileID) && s.tmp != nil {
		s.tmp.RemoveFile(fileID)
	}
}

// RemoveTagValuesInTxn drops a chunk's V/F/T contributions using a
// caller-supplied TvidTxn. The caller is responsible for committing
// the TvidTxn after microfts2's surrounding env.Update returns success,
// or aborting it on error — this keeps the in-memory tvid map
// consistent with LMDB even if microfts2's commit fails.
// CRC: crc-Store.md | R1899, R1962, R1963
func (s *Store) RemoveTagValuesInTxn(txn *bbolt.Tx, tt *TvidTxn, chunkID uint64) error {
	return s.removeChunkIDInTxn(txn, tt, chunkID)
}

// WithTvidTxn runs fn under a fresh write-txn-scoped tvid overlay,
// committing on nil error and aborting otherwise. Used to wrap
// microfts2 callback-bearing operations whose own commit/abort governs
// whether the in-memory tvid map should track their work.
// CRC: crc-Store.md | R1959, R1962
func (s *Store) WithTvidTxn(fn func(*TvidTxn) error) error {
	tt := s.tvids.Begin()
	if err := fn(tt); err != nil {
		tt.Abort()
		return err
	}
	tt.Commit()
	return nil
}

// writeChunkTagValuesInTxn writes F+V records for one chunk's values.
// Groups values by tag, allocates/reuses tvids, updates V records,
// writes F[chunkID][tag] = count + tvids, increments T for new pairs.
// Tvid registrations are recorded in the supplied TvidTxn; the caller
// commits or aborts to publish them to the live TvidMap.
// CRC: crc-Store.md | R1874, R1875, R1876, R1959, R1963, R1991
func (s *Store) writeChunkTagValuesInTxn(txn *bbolt.Tx, tt *TvidTxn, chunkID uint64, values []TagValue) error {
	// Group values by tag
	perTag := make(map[string][]TagValue)
	for _, tv := range values {
		if tv.Tag == "" {
			continue
		}
		perTag[tv.Tag] = append(perTag[tv.Tag], tv)
	}

	for tag, vals := range perTag {
		fk := tagFileKey(chunkID, tag)
		_, err := bGet(txn, fk)
		isNew := isNotFound(err)
		if err != nil && !isNew {
			return err
		}

		// Add chunkID to V records, collect tvids
		var tvids []uint64
		count := uint32(0)
		for _, tv := range vals {
			if tv.Value == "" {
				count++
				continue
			}
			// Cap key length: V key = prefix(1) + tag + sep(1) + value + sep(1) + varint(tvid)
			if 1+len(tv.Tag)+1+len(tv.Value)+1+10 > maxVKeyLen {
				count++
				continue
			}
			tvid, err := s.addChunkIDToVRecord(txn, tt, tv.Tag, tv.Value, chunkID)
			if err != nil {
				return err
			}
			tvids = append(tvids, tvid)
			count++
		}

		// Write F[chunkID][tag] = count + tvids
		val := make([]byte, 4, 4+len(tvids)*10)
		binary.BigEndian.PutUint32(val, count)
		for _, tv := range tvids {
			val = encodeVarint(val, tv)
		}
		if err := bPut(txn, fk, val); err != nil {
			return err
		}

		// T adjustment: +1 per new (chunkID, tag) pair
		if isNew {
			if err := s.adjustTagTotal(txn, tag, 1); err != nil {
				return err
			}
		}
	}
	return nil
}

// addChunkIDToVRecord adds chunkID to V[tag][value] (allocating tvid for
// new (tag, value) pairs). Uses TvidTxn.Lookup to find an existing tvid
// without scanning the V prefix; falls back to allocation when none
// exists. Multi-set append — no dedup check. Each contribution (inline
// or ext-routed) writes its own varint entry; cleanup uses
// removeOneVarint via removeOneChunkIDFromVRecord (ext) or removeVarint
// via removeChunkIDInTxn (inline orphan path). Returns the tvid.
// CRC: crc-Store.md | R1873, R1281, R1955, R1963, R1988
// R1283: the tag-value-id is stable — Lookup reuses the tvid already assigned
// to a (tag, value) pair; only a first-seen pair allocs a new one below.
// CRC: crc-Store.md | R1283
func (s *Store) addChunkIDToVRecord(txn *bbolt.Tx, tt *TvidTxn, tag, value string, chunkID uint64) (uint64, error) {
	if tvid, ok := tt.Lookup(tag, value); ok {
		fullKey := tagValueFullKey(tag, value, tvid)
		existing, err := bGet(txn, fullKey)
		if err != nil && !isNotFound(err) {
			return 0, err
		}
		blob := encodeVarint(bytes.Clone(existing), chunkID)
		if err := bPut(txn, fullKey, blob); err != nil {
			return 0, err
		}
		return tvid, nil
	}
	tvid, err := s.allocIDInTxn(txn, IFieldNextTvid)
	if err != nil {
		return 0, fmt.Errorf("alloc tvid: %w", err)
	}
	fullKey := tagValueFullKey(tag, value, tvid)
	blob := encodeVarint(nil, chunkID)
	if err := bPut(txn, fullKey, blob); err != nil {
		return 0, err
	}
	tt.Add(tvid, tag, value, OriginPersistent)
	return tvid, nil
}

// removeOneVarint removes the first occurrence of target from a
// varint-encoded blob. Returns the new blob and whether the value
// was found. Used for multi-set V cleanup of ext routings —
// each routing's contribution is one entry and cleanup strikes
// one occurrence so other contributors survive.
func removeOneVarint(data []byte, target uint64) ([]byte, bool) {
	i := 0
	for i < len(data) {
		start := i
		var v uint64
		var shift uint
		for i < len(data) {
			b := data[i]
			i++
			v |= uint64(b&0x7F) << shift
			if b < 0x80 {
				break
			}
			shift += 7
		}
		if v == target {
			return append(append([]byte(nil), data[:start]...), data[i:]...), true
		}
	}
	return data, false
}

// removeOneChunkIDFromVRecord strikes one occurrence of chunkID from
// V[tag][value][tvid]. If the record empties, deletes the V key and
// records tvid removal in the TvidTxn. Returns whether anything was
// removed.
// CRC: crc-Store.md | R1988, R2005, R2008
func (s *Store) removeOneChunkIDFromVRecord(txn *bbolt.Tx, tt *TvidTxn, tag, value string, tvid, chunkID uint64) (bool, error) {
	fullKey := tagValueFullKey(tag, value, tvid)
	existing, err := bGet(txn, fullKey)
	if err != nil {
		if isNotFound(err) {
			return false, nil
		}
		return false, err
	}
	newV, found := removeOneVarint(existing, chunkID)
	if !found {
		return false, nil
	}
	if len(newV) == 0 {
		if err := bDel(txn, fullKey); err != nil {
			return false, err
		}
		tt.Remove(tvid)
		return true, nil
	}
	return true, bPut(txn, fullKey, newV)
}

// extRoutingKey builds an X record key: X + varint(tvid_ext) + target_chunkid
// (ordered varint).
// CRC: crc-Store.md | R1989, R3840
func extRoutingKey(tvidExt, targetChunk uint64) []byte {
	key := []byte{byte(prefixExtRouting)}
	key = encodeVarint(key, tvidExt)
	return microfts2.AppendKeyID(key, targetChunk)
}

// extRoutingPrefix returns the scan prefix for one tvid_ext.
// CRC: crc-Store.md | R1989
func extRoutingPrefix(tvidExt uint64) []byte {
	key := []byte{byte(prefixExtRouting)}
	return encodeVarint(key, tvidExt)
}

// parseExtRoutingKey extracts tvid_ext and target_chunkid from a key.
// Returns ok=false if the key shape doesn't match.
// CRC: crc-Store.md | R1989
func parseExtRoutingKey(k []byte) (tvidExt, targetChunk uint64, ok bool) {
	if len(k) < 3 || k[0] != byte(prefixExtRouting) {
		return 0, 0, false
	}
	rest := k[1:]
	tvidExt, n := binary.Uvarint(rest)
	if n <= 0 {
		return 0, 0, false
	}
	rest = rest[n:]
	targetChunk, n = microfts2.KeyID(rest) // R3840
	if n <= 0 || n != len(rest) {
		return 0, 0, false
	}
	return tvidExt, targetChunk, true
}

// ExtRouting is one X record's payload: a target chunkid and the
// routed tag tvids that this @ext routing contributed.
// CRC: crc-Store.md | R1989
type ExtRouting struct {
	TargetChunkID uint64
	RoutedTvids   []uint64
}

// WriteExtRecord writes X[tvid_ext][target_chunkid] = packed routed_tvid varints.
// CRC: crc-Store.md | R1989
func (s *Store) WriteExtRecord(txn *bbolt.Tx, tvidExt, targetChunk uint64, routedTvids []uint64) error {
	key := extRoutingKey(tvidExt, targetChunk)
	var blob []byte
	for _, t := range routedTvids {
		blob = encodeVarint(blob, t)
	}
	return bPut(txn, key, blob)
}

// ReadExtRecord returns the routed tvids for one (tvid_ext, target_chunkid).
// Returns (nil, nil) when the record is absent.
// CRC: crc-Store.md | R1989
func (s *Store) ReadExtRecord(txn *bbolt.Tx, tvidExt, targetChunk uint64) ([]uint64, error) {
	key := extRoutingKey(tvidExt, targetChunk)
	blob, err := bGet(txn, key)
	if err != nil {
		if isNotFound(err) {
			return nil, nil
		}
		return nil, err
	}
	return decodeVarints(blob), nil
}

// ScanExtRecords prefix-scans X[tvid_ext], decoding each routing.
// CRC: crc-Store.md | R1989
func (s *Store) ScanExtRecords(txn *bbolt.Tx, tvidExt uint64) ([]ExtRouting, error) {
	prefix := extRoutingPrefix(tvidExt)
	var out []ExtRouting
	err := scanPrefix(txn, prefix, func(k, v []byte) error {
		te, tc, ok := parseExtRoutingKey(k)
		if !ok || te != tvidExt {
			return nil
		}
		out = append(out, ExtRouting{TargetChunkID: tc, RoutedTvids: decodeVarints(v)})
		return nil
	})
	return out, err
}

// DeleteExtRecord removes one X record.
// CRC: crc-Store.md | R1989
func (s *Store) DeleteExtRecord(txn *bbolt.Tx, tvidExt, targetChunk uint64) error {
	key := extRoutingKey(tvidExt, targetChunk)
	if err := bDel(txn, key); err != nil {
		if isNotFound(err) {
			return nil
		}
		return err
	}
	return nil
}

// ScanAllExtRecords iterates every X record in the store. Used by
// ExtMap.Rebuild on startup to repopulate the in-memory maps.
// CRC: crc-Store.md | R1990, R1993
func (s *Store) ScanAllExtRecords(txn *bbolt.Tx, fn func(tvidExt, targetChunk uint64, routedTvids []uint64) error) error {
	prefix := []byte{byte(prefixExtRouting)}
	return scanPrefix(txn, prefix, func(k, v []byte) error {
		te, tc, ok := parseExtRoutingKey(k)
		if !ok {
			return nil
		}
		return fn(te, tc, decodeVarints(v))
	})
}

// ReadExtTvidsForChunk returns the @ext tag tvids registered against
// chunkID's F record. Used by orphan callbacks to capture source-side
// ext routings before the F records are dropped.
// CRC: crc-Store.md | R2008
func (s *Store) ReadExtTvidsForChunk(txn *bbolt.Tx, chunkID uint64) ([]uint64, error) {
	key := tagFileKey(chunkID, tagExt)
	v, err := bGet(txn, key)
	if err != nil {
		if isNotFound(err) {
			return nil, nil
		}
		return nil, err
	}
	if len(v) <= 4 {
		return nil, nil
	}
	return decodeVarints(v[4:]), nil
}

// ReadExtFamilyTvidsForChunk returns the source tvids of every @ext-family
// tag (@ext / @ext-candidate / @ext-judgment) registered against chunkID's F
// records. Used by orphan cleanup so candidate/judgment sources strike their
// RC/RJ records through CleanupSource just as @ext sources strike X records.
// CRC: crc-Store.md | R3064
func (s *Store) ReadExtFamilyTvidsForChunk(txn *bbolt.Tx, chunkID uint64) ([]uint64, error) {
	var out []uint64
	for _, tag := range []string{tagExt, extCandidateTag, extJudgmentTag} {
		v, err := bGet(txn, tagFileKey(chunkID, tag))
		if err != nil {
			if isNotFound(err) {
				continue
			}
			return nil, err
		}
		if len(v) <= 4 {
			continue
		}
		out = append(out, decodeVarints(v[4:])...)
	}
	return out, nil
}

// removeChunkIDInTxn drops F records for a chunkid, decrements T totals
// for each (chunkID, tag) pair, and removes the chunkid from V records
// identified by the F-record tvid trail. When a V record is fully
// emptied, its tvid is recorded in the TvidTxn for removal from the
// live map on commit. CRC: crc-Store.md | R1900, R1963
func (s *Store) removeChunkIDInTxn(txn *bbolt.Tx, tt *TvidTxn, chunkID uint64) error {
	fPrefix := microfts2.AppendKeyID([]byte{byte(prefixTagFile)}, chunkID) // R3840

	// First pass: collect all (tag, tvids) for this chunkid
	type fEntry struct {
		tag   string
		tvids []uint64
	}
	var entries []fEntry
	if err := scanPrefix(txn, fPrefix, func(k, v []byte) error {
		_, tag, ok := parseFKey(k)
		if !ok {
			return nil
		}
		var tvids []uint64
		if len(v) > 4 {
			tvids = decodeVarints(v[4:])
		}
		entries = append(entries, fEntry{tag: tag, tvids: tvids})
		return nil
	}); err != nil {
		return err
	}

	if len(entries) == 0 {
		return nil
	}

	// Collect all tvids touched by this chunkid for the V scan
	tvidSet := make(map[uint64]bool)
	for _, e := range entries {
		for _, tv := range e.tvids {
			tvidSet[tv] = true
		}
	}

	// Decrement T totals (-1 per chunk-tag pair)
	for _, e := range entries {
		if err := s.adjustTagTotal(txn, e.tag, -1); err != nil {
			return err
		}
	}

	// Drop the F records for this chunkid
	if err := scanPrefix(txn, fPrefix, func(k, _ []byte) error {
		return bDel(txn, k)
	}); err != nil {
		return err
	}

	// Walk V records, remove chunkid from values where tvid matches
	if len(tvidSet) > 0 {
		vPrefix := []byte{byte(prefixTagValue)}
		if err := scanPrefix(txn, vPrefix, func(k, v []byte) error {
			_, _, tvid, ok := parseVKey(k)
			if !ok || !tvidSet[tvid] {
				return nil
			}
			newV, found := removeVarint(v, chunkID)
			if !found {
				return nil
			}
			if len(newV) == 0 {
				if err := bDel(txn, k); err != nil {
					return err
				}
				tt.Remove(tvid)
				return nil
			}
			return bPut(txn, k, newV)
		}); err != nil {
			return err
		}
	}
	return nil
}

// QueryTagValues returns values for a tag, optionally filtered by prefix.
// CRC: crc-Store.md | Seq: seq-tag-value-index.md | R1108, R1109
// QueryTagValues returns values for the given tag whose text starts
// with prefix, with counts. Unions inline V records with ExtMap
// virtual values and TmpTagStore overlay values; counts are summed
// per (tag, value) across sources. Honors tag source parity.
// CRC: crc-Store.md | R1108, R1109, R2344, R2347
func (s *Store) QueryTagValues(tag, prefix string) ([]TagValueCount, error) {
	counts := make(map[string]int)
	scanKey := tagValuePrefix(tag, prefix)
	err := s.bolt.View(func(txn *bbolt.Tx) error {
		return scanPrefix(txn, scanKey, func(k, v []byte) error {
			// Key format: V[tag]\x00[value]\x00[tvid] — parse with two null separators
			_, value, _, ok := parseVKey(k)
			if !ok {
				return nil
			}
			c := len(decodeVarints(v))
			if c > 0 {
				counts[value] += c
			}
			return nil
		})
	})
	if err != nil {
		return nil, err
	}
	if s.extmap != nil {
		for _, value := range s.extmap.VirtualTagValues(tag) {
			if prefix != "" && !strings.HasPrefix(value, prefix) {
				continue
			}
			counts[value] += len(s.extmap.ExtTagValueChunks(tag, value))
		}
	}
	if s.tmp != nil {
		for _, value := range s.tmp.TagValuesForTag(tag) {
			if prefix != "" && !strings.HasPrefix(value, prefix) {
				continue
			}
			counts[value] += len(s.tmp.TagValueChunks(tag, value))
		}
	}
	results := make([]TagValueCount, 0, len(counts))
	for value, count := range counts {
		results = append(results, TagValueCount{Value: value, Count: count})
	}
	// R1129: sort by count descending
	sort.Slice(results, func(i, j int) bool {
		return results[i].Count > results[j].Count
	})
	return results, nil
}

// TagValueChunks returns chunkids for a specific (tag, value) pair.
// Resolves the tvid via TvidMap.Lookup and reads the V record by exact
// key — no prefix scan.
// CRC: crc-Store.md | Seq: seq-tag-value-index.md | R1110, R1309, R1955
func (s *Store) TagValueChunks(tag, value string) ([]uint64, error) {
	var ids []uint64
	if tvid, ok := s.tvids.Lookup(tag, value); ok {
		fullKey := tagValueFullKey(tag, value, tvid)
		err := s.bolt.View(func(txn *bbolt.Tx) error {
			v, err := bGet(txn, fullKey)
			if isNotFound(err) {
				return nil
			}
			if err != nil {
				return err
			}
			ids = decodeVarints(v)
			return nil
		})
		if err != nil {
			return ids, err
		}
	}
	if s.tmp != nil {
		ids = append(ids, s.tmp.TagValueChunks(tag, value)...)
	}
	if s.extmap != nil {
		ids = append(ids, s.extmap.ExtTagValueChunks(tag, value)...)
	}
	return ids, nil
}

// FileTagValues returns the first value found per tag for a given
// fileid. Resolves fileid → chunkids via chunksForFile (or
// TmpTagStore.ChunksForFile for overlay fileids), then unions:
// inline V records intersecting the file's chunks, ExtMap-routed
// virtual values targeting those chunks, and TmpTagStore overlay
// values. "First" means the first match seen across the union,
// preserving inline → ext → overlay precedence per tag.
// Honors tag source parity.
// CRC: crc-Store.md | R1142, R1143, R1889, R2344, R2348, R2354
func (s *Store) FileTagValues(fileid uint64, tags []string) (map[string]string, error) {
	result := make(map[string]string, len(tags))
	if len(tags) == 0 {
		return result, nil
	}

	var chunks []uint64
	if IsOverlayID(fileid) {
		if s.tmp == nil {
			return result, nil
		}
		chunks = s.tmp.ChunksForFile(fileid)
	} else if s.chunksForFile != nil {
		chunks = s.chunksForFile(fileid)
	}
	chunkSet := make(map[uint64]bool, len(chunks))
	for _, c := range chunks {
		chunkSet[c] = true
	}

	// Inline path: persistent V records.
	if !IsOverlayID(fileid) && len(chunkSet) > 0 {
		err := s.bolt.View(func(txn *bbolt.Tx) error {
			for _, tag := range tags {
				if _, found := result[tag]; found {
					continue
				}
				prefix := tagValuePrefix(tag, "")
				err := scanPrefix(txn, prefix, func(k, v []byte) error {
					_, value, _, ok := parseVKey(k)
					if !ok {
						return nil
					}
					for _, id := range decodeVarints(v) {
						if chunkSet[id] {
							result[tag] = value
							return errStopScan
						}
					}
					return nil
				})
				if err != nil && err != errStopScan {
					return err
				}
			}
			return nil
		})
		if err != nil {
			return result, err
		}
	}

	// Ext-routed virtual values targeting any of the file's chunks.
	if s.extmap != nil && len(chunkSet) > 0 {
		for _, tag := range tags {
			if _, found := result[tag]; found {
				continue
			}
			for _, value := range s.extmap.VirtualTagValues(tag) {
				hit := false
				for _, cid := range s.extmap.ExtTagValueChunks(tag, value) {
					if chunkSet[cid] {
						hit = true
						break
					}
				}
				if hit {
					result[tag] = value
					break
				}
			}
		}
	}

	// Overlay (tmp://) values — direct dispatch for overlay fileids.
	if s.tmp != nil && IsOverlayID(fileid) {
		var pending []string
		for _, tag := range tags {
			if _, found := result[tag]; !found {
				pending = append(pending, tag)
			}
		}
		for tag, value := range s.tmp.FileTagValues(fileid, pending) {
			result[tag] = value
		}
	}

	return result, nil
}

// TagsForChunk returns inline (tag, value) pairs present at chunkID.
// Reads F records for the chunk and resolves each tvid via TvidMap.
// Multi-set semantics — if a (tag, value) pair appears multiple times
// in the chunk's F record it appears multiple times in the result.
// Inline only — does NOT consult ExtMap routings; for ext-routed
// tags use ExtMap.ExtRoutingsForTargetChunk. Routes overlay chunkids
// to TmpTagStore.
// CRC: crc-Store.md | R2080
func (s *Store) TagsForChunk(chunkID uint64) ([]TagValue, error) {
	if IsOverlayID(chunkID) {
		if s.tmp == nil {
			return nil, nil
		}
		return s.tmp.TagsForChunk(chunkID), nil
	}
	prefix := microfts2.AppendKeyID([]byte{byte(prefixTagFile)}, chunkID) // R3840

	var result []TagValue
	err := s.bolt.View(func(txn *bbolt.Tx) error {
		return scanPrefix(txn, prefix, func(k, v []byte) error {
			_, tag, ok := parseFKey(k)
			if !ok || len(v) < 4 {
				return nil
			}
			rest := v[4:]
			for len(rest) > 0 {
				tvid, n := binary.Uvarint(rest)
				if n <= 0 {
					break
				}
				rest = rest[n:]
				_, value, ok := s.tvids.Resolve(tvid)
				if !ok {
					continue
				}
				result = append(result, TagValue{Tag: tag, Value: value})
			}
			return nil
		})
	})
	return result, err
}

// AllTagsForChunk returns the canonical union of (tag, value) pairs
// at chunkID: inline TagsForChunk plus ExtMap-routed virtual tags
// targeting the chunk. Honors tag source parity — use this for any
// "all tags here" question; reserve TagsForChunk for the strict
// inline view (e.g. write-side code that must see only source text
// tags).
// CRC: crc-Store.md | R2344, R2351, R2354
func (s *Store) AllTagsForChunk(chunkID uint64) ([]TagValue, error) {
	result, err := s.TagsForChunk(chunkID)
	if err != nil {
		return result, err
	}
	if s.extmap != nil {
		result = append(result, s.extmap.RoutedTagsForChunk(chunkID)...)
	}
	return result, nil
}

// AllTagsForFile returns the deduplicated union of every (tag, value) pair
// across all of fileID's chunks — each chunk's inline TagsForChunk plus its
// ext-routed and overlay tags (AllTagsForChunk) — collapsed from the
// per-chunk multiset to one file-wide set. Chunk ids come from the
// chunksForFile resolver wired by SetChunkResolver; returns nil when that
// resolver is unset (Store-only test paths) or the file has no chunks.
// CRC: crc-Store.md | R3083
func (s *Store) AllTagsForFile(fileID uint64) ([]TagValue, error) {
	if s.chunksForFile == nil {
		return nil, nil
	}
	var result []TagValue
	seen := make(map[TagValue]struct{})
	for _, chunkID := range s.chunksForFile(fileID) {
		tags, err := s.AllTagsForChunk(chunkID)
		if err != nil {
			return result, err
		}
		for _, tv := range tags {
			if _, ok := seen[tv]; ok {
				continue
			}
			seen[tv] = struct{}{}
			result = append(result, tv)
		}
	}
	return result, nil
}

// TagValueMatch is a tag value with its chunkID list, returned by
// MatchTagValues. The chunkIDs come straight from the V record value blob
// (post chunkid migration); callers that need fileIDs resolve via filesForChunk.
// CRC: crc-Store.md | R1468
type TagValueMatch struct {
	Value    string   `json:"value"`
	ChunkIDs []uint64 `json:"chunk_ids"`
}

// MatchTagNames returns tag names where every token appears as a
// case-insensitive substring of the name. Linear scan across all
// three sources: inline T records, ExtMap virtual names, and
// TmpTagStore overlay names. Deduplicated. Honors tag source parity.
// CRC: crc-Store.md | R1467, R2344, R2349
func (s *Store) MatchTagNames(tokens []string) ([]string, error) {
	if len(tokens) == 0 {
		return nil, nil
	}
	lower := make([]string, len(tokens))
	for i, t := range tokens {
		lower[i] = strings.ToLower(t)
	}
	seen := make(map[string]struct{})
	consider := func(name string) {
		ln := strings.ToLower(name)
		for _, tok := range lower {
			if !strings.Contains(ln, tok) {
				return
			}
		}
		seen[name] = struct{}{}
	}
	err := s.bolt.View(func(txn *bbolt.Tx) error {
		return scanPrefix(txn, []byte{byte(prefixTagTotal)}, func(k, v []byte) error {
			if len(k) < 2 || len(v) < 4 {
				return nil
			}
			consider(string(k[1:]))
			return nil
		})
	})
	if err != nil {
		return nil, err
	}
	if s.extmap != nil {
		for _, name := range s.extmap.VirtualTagNames() {
			consider(name)
		}
	}
	if s.tmp != nil {
		for _, name := range s.tmp.TagNames() {
			consider(name)
		}
	}
	out := make([]string, 0, len(seen))
	for name := range seen {
		out = append(out, name)
	}
	return out, nil
}

// MatchTagValues returns values for the given tag where every token
// appears as a case-insensitive substring. Unions inline V records,
// ExtMap virtual values, and TmpTagStore overlay values; chunkIDs
// are merged per value across sources. Honors tag source parity.
// CRC: crc-Store.md | R1468, R2344, R2350
func (s *Store) MatchTagValues(tag string, tokens []string) ([]TagValueMatch, error) {
	lower := make([]string, len(tokens))
	for i, t := range tokens {
		lower[i] = strings.ToLower(t)
	}
	matches := make(map[string][]uint64)
	consider := func(value string, chunkIDs []uint64) {
		if len(tokens) > 0 {
			lv := strings.ToLower(value)
			for _, tok := range lower {
				if !strings.Contains(lv, tok) {
					return
				}
			}
		}
		matches[value] = append(matches[value], chunkIDs...)
	}
	prefix := tagValuePrefix(tag, "")
	err := s.bolt.View(func(txn *bbolt.Tx) error {
		return scanPrefix(txn, prefix, func(k, v []byte) error {
			_, value, _, ok := parseVKey(k)
			if !ok {
				return nil
			}
			consider(value, decodeVarints(v))
			return nil
		})
	})
	if err != nil {
		return nil, err
	}
	if s.extmap != nil {
		for _, value := range s.extmap.VirtualTagValues(tag) {
			consider(value, s.extmap.ExtTagValueChunks(tag, value))
		}
	}
	if s.tmp != nil {
		for _, value := range s.tmp.TagValuesForTag(tag) {
			consider(value, s.tmp.TagValueChunks(tag, value))
		}
	}
	results := make([]TagValueMatch, 0, len(matches))
	for value, chunkIDs := range matches {
		results = append(results, TagValueMatch{
			Value:    value,
			ChunkIDs: dedupUint64(chunkIDs),
		})
	}
	return results, nil
}

// MatchNamesRegex returns every tag name accepted by re across
// inline T records, ExtMap virtual names, and TmpTagStore overlay.
// Case sensitivity is the regex's own concern — callers that want
// case-insensitive matching compile with `(?i)`.
// CRC: crc-Store.md | R2443
func (s *Store) MatchNamesRegex(re *regexp.Regexp) []string {
	if re == nil {
		return nil
	}
	seen := make(map[string]struct{})
	consider := func(name string) {
		if re.MatchString(name) {
			seen[name] = struct{}{}
		}
	}
	_ = s.bolt.View(func(txn *bbolt.Tx) error {
		return scanPrefix(txn, []byte{byte(prefixTagTotal)}, func(k, v []byte) error {
			if len(k) < 2 {
				return nil
			}
			consider(string(k[1:]))
			return nil
		})
	})
	if s.extmap != nil {
		for _, name := range s.extmap.VirtualTagNames() {
			consider(name)
		}
	}
	if s.tmp != nil {
		for _, name := range s.tmp.TagNames() {
			consider(name)
		}
	}
	out := make([]string, 0, len(seen))
	for name := range seen {
		out = append(out, name)
	}
	return out
}

// FileMatchesPredicate reports whether fileID currently has at
// least one (tag, value) pair accepted by p. Walks the file's
// chunks (via the chunk resolver and tmp overlay) and tests each
// chunk's full tag set through AllTagsForChunk so inline + ExtMap
// virtual tags both count. Returns false on first error or when no
// chunks resolve.
// CRC: crc-Store.md | R2463, R2464
func (s *Store) FileMatchesPredicate(fileID uint64, p MatchPredicate) bool {
	var chunks []uint64
	if IsOverlayID(fileID) {
		if s.tmp == nil {
			return false
		}
		chunks = s.tmp.ChunksForFile(fileID)
	} else if s.chunksForFile != nil {
		chunks = s.chunksForFile(fileID)
	}
	for _, cid := range chunks {
		tags, err := s.AllTagsForChunk(cid)
		if err != nil {
			continue
		}
		for _, tv := range tags {
			if p.Match(tv) {
				return true
			}
		}
	}
	return false
}

// FilesForChunks returns the fileID set that owns any of the given
// chunkIDs. Uses the chunk-resolver set via SetChunkResolver so
// both inline and overlay chunkIDs are handled the same way.
// CRC: crc-Store.md | R2453
func (s *Store) FilesForChunks(chunkIDs map[uint64]bool) map[uint64]bool {
	fileIDs := make(map[uint64]bool)
	if s.filesForChunk == nil || len(chunkIDs) == 0 {
		return fileIDs
	}
	_ = s.bolt.View(func(txn *bbolt.Tx) error {
		for cid := range chunkIDs {
			for _, fid := range s.filesForChunk(txn, cid) {
				fileIDs[fid] = true
			}
		}
		return nil
	})
	return fileIDs
}

// dedupUint64 returns the input slice with duplicates removed,
// preserving first-occurrence order.
func dedupUint64(xs []uint64) []uint64 {
	if len(xs) <= 1 {
		return xs
	}
	seen := make(map[uint64]struct{}, len(xs))
	out := xs[:0]
	for _, x := range xs {
		if _, ok := seen[x]; ok {
			continue
		}
		seen[x] = struct{}{}
		out = append(out, x)
	}
	return out
}

// errStopScan is a sentinel to break out of scanPrefix early.
var errStopScan = fmt.Errorf("stop scan")

// maxVKeyLen is the maximum V record key length. LMDB default max key is 511 bytes.
// Values that would push the key past this limit are skipped — long values
// aren't useful for completion.
const maxVKeyLen = 511

// --- Day-bucket operations (scheduling) ---

// AckEntry represents a parsed @ack: tag.
// CRC: crc-Store.md | R883, R884, R885, R886
type AckEntry struct {
	Start time.Time // zero for open-start (..DATE)
	End   time.Time
	Text  string
}

// ParseAcks extracts @ack: tags from content that are in the same chunk
// as the given schedule tag. Returns parsed date entries.
// CRC: crc-Store.md | R883, R884, R885, R886, R887, R888, R933, R936
func ParseAcks(content []byte, tag string) []AckEntry {
	lines := strings.Split(string(content), "\n")
	var acks []AckEntry
	inChunk := false
	for _, line := range lines {
		trimmed := strings.TrimSpace(line)
		if trimmed == "" || trimmed == "---" {
			inChunk = false
			continue
		}
		if strings.Contains(trimmed, "@"+tag+":") {
			inChunk = true
		}
		if inChunk && strings.HasPrefix(trimmed, "@ack:") {
			value := strings.TrimSpace(trimmed[len("@ack:"):])
			entry := parseAckValue(value)
			if !entry.End.IsZero() {
				acks = append(acks, entry)
			}
		}
	}
	return acks
}

// parseAckValue parses a single @ack: value into an AckEntry.
func parseAckValue(value string) AckEntry {
	// ..DATE [text] — open start
	if strings.HasPrefix(value, "..") {
		rest := strings.TrimSpace(value[2:])
		end, text := parseDateAndText(rest)
		return AckEntry{End: end, Text: text}
	}
	// DATE..DATE [text] — closed range
	if idx := strings.Index(value, ".."); idx > 0 {
		left := strings.TrimSpace(value[:idx])
		right := strings.TrimSpace(value[idx+2:])
		start, _ := parseDateAndText(left)
		end, text := parseDateAndText(right)
		return AckEntry{Start: start, End: end, Text: text}
	}
	// DATE [text] — single date
	t, text := parseDateAndText(value)
	return AckEntry{Start: t, End: t, Text: text}
}

// parseDateAndText splits a string into a date and trailing text.
// Delegates to parseDateTrimming (scheduler.go) for consistent parsing.
func parseDateAndText(s string) (time.Time, string) {
	t, text, err := parseDateTrimming(strings.TrimSpace(s), time.Now().Location())
	if err != nil {
		return time.Time{}, s
	}
	return t, text
}

// AckCoversDate checks if any ack entry covers the given date.
// Returns the matching ack text if found.
// CRC: crc-Store.md | R934
func AckCoversDate(acks []AckEntry, date time.Time) (bool, string) {
	d := time.Date(date.Year(), date.Month(), date.Day(), 0, 0, 0, 0, date.Location())
	for _, a := range acks {
		aEnd := time.Date(a.End.Year(), a.End.Month(), a.End.Day(), 0, 0, 0, 0, a.End.Location())
		if a.Start.IsZero() {
			// Open start: covers everything up to End
			if !d.After(aEnd) {
				return true, a.Text
			}
		} else {
			aStart := time.Date(a.Start.Year(), a.Start.Month(), a.Start.Day(), 0, 0, 0, 0, a.Start.Location())
			if !d.Before(aStart) && !d.After(aEnd) {
				return true, a.Text
			}
		}
	}
	return false, ""
}

// GetScheduleConfig reads the stored [schedule] config string from I records.
// CRC: crc-Store.md | R927, R928, R1572
func (s *Store) GetScheduleConfig() (string, error) {
	return s.IGet(IFieldScheduleConfig)
}

// PutScheduleConfig writes the [schedule] config string to I records.
// CRC: crc-Store.md | R927, R932, R1572
func (s *Store) PutScheduleConfig(serialized string) error {
	return s.IPut(IFieldScheduleConfig, serialized)
}

// recordPrefixOf returns the full prefix string for an ark-subdatabase
// key. Known multi-byte prefixes (E:, EV, EC, EF, ED, PC) are matched
// first; otherwise the single-byte prefix is returned.
// CRC: crc-Store.md | R2479, R2481, R2162
func recordPrefixOf(k []byte) string {
	// Two-byte prefixes are looked up in the label map rather than listed
	// here. A hand-written switch is a second inventory that must be kept in
	// step with arkLabels, and it silently lost RC/RD/RF/RJ/HC: their keys
	// fell through to a bare "R"/"H" that has no label, so buildRecordCounts
	// dropped them and `ark status -db` reported 0 for five live record
	// classes — a diagnostic lying about the database it describes. Deriving
	// from arkLabels makes adding a label the whole job. (R3263)
	if len(k) >= 2 {
		if _, ok := arkLabels[string(k[:2])]; ok {
			return string(k[:2])
		}
	}
	if len(k) == 0 {
		return ""
	}
	return string(k[0:1])
}

// RecordCounts scans all keys in the ark subdatabase and returns
// stats grouped by full prefix string.
// CRC: crc-Store.md | R2479, R2481
func (s *Store) RecordCounts() (map[string]RecordStats, error) {
	var counts map[string]RecordStats
	err := s.bolt.View(func(txn *bbolt.Tx) error {
		counts = recordCountsInTxn(txn)
		return nil
	})
	return counts, err
}

// recordCountsInTxn is RecordCounts' scan inside a caller's transaction, so
// DB.ClearTaglessTags can count before and after its work in one write
// transaction. CRC: crc-Store.md | R2479, R2481, R3859
func recordCountsInTxn(txn *bbolt.Tx) map[string]RecordStats {
	counts := make(map[string]RecordStats)
	c := arkBucket(txn).Cursor()
	for k, v := c.First(); k != nil; k, v = c.Next() {
		if len(k) > 0 {
			p := recordPrefixOf(k)
			st := counts[p]
			st.Count++
			st.KeyBytes += int64(len(k))
			st.ValueBytes += int64(len(v))
			counts[p] = st
		}
	}
	return counts
}

// hcSweepCounter names the I counter holding the hot-correlation sweep's
// bookmark, the highest S serial it has absorbed.
const hcSweepCounter = "hcsweep"

// resetHCSweepInTxn writes the hot-correlation sweep's bookmark as zero
// inside a caller's write transaction, so the next sweep recomputes HC from
// scratch. CRC: crc-Store.md | R3857
func resetHCSweepInTxn(txn *bbolt.Tx) error {
	return bPut(txn, makeIKey(hcSweepCounter), []byte("0"))
}

// --- Tag Value ID allocation ---
// CRC: crc-Store.md | R1280, R1284

// allocIDInTxn increments and returns the next ID within an existing write txn.
// Operational counters (next_tvid, etc.) are stored as I records via makeIKey.
// R1282: the next_tvid counter is stored as an ark index setting — an I
// record (makeIKey(IFieldNextTvid)) read, incremented, and written here.
// CRC: crc-Store.md | R1282, R1536
func (s *Store) allocIDInTxn(txn *bbolt.Tx, iFieldName string) (uint64, error) {
	key := makeIKey(iFieldName)
	var id uint64
	val, err := bGet(txn, key)
	if err != nil && !isNotFound(err) {
		return 0, err
	}
	if val != nil {
		id, _ = strconv.ParseUint(string(val), 10, 64)
	}
	id++
	if err := bPut(txn, key, []byte(strconv.FormatUint(id, 10))); err != nil {
		return 0, err
	}
	return id, nil
}

// --- Vector Freshness Substrate (S records, R2174-R2193) ---

// serialKey builds an S-side-index key: S + original-prefix + original-key-tail.
// CRC: crc-Store.md | R2174
func serialKey(prefix, key []byte) []byte {
	out := make([]byte, 1+len(prefix)+len(key))
	out[0] = byte(prefixSerial)
	copy(out[1:], prefix)
	copy(out[1+len(prefix):], key)
	return out
}

// allocSerial reads the I:serial counter, advances it by 1, writes back, and
// returns the new value. The counter never resets — preserved across
// rebuild, DropEmbeddings, and mdb_env_copy(MDB_CP_COMPACT) because the
// I-record lives in the active B-tree. Records stamped within one write
// txn share one serial; serials are strictly monotonic across txns. The
// substrate does not backfill pre-existing records.
// CRC: crc-Store.md | R2176, R2177, R2184, R2192
func (s *Store) allocSerial(txn *bbolt.Tx) (uint64, error) {
	return s.allocIDInTxn(txn, "serial")
}

// stampWriteWith writes the S-side-index entry for (prefix + key) with a
// caller-supplied serial. Caller is responsible for the original record's
// txn.Put. Used by batch writers that allocate one serial and stamp many
// records with it.
// CRC: crc-Store.md | R2174, R2175
func stampWriteWith(txn *bbolt.Tx, prefix, key []byte, serial uint64) error {
	var buf [binary.MaxVarintLen64]byte
	n := binary.PutUvarint(buf[:], serial)
	return bPut(txn, serialKey(prefix, key), buf[:n])
}

// stampWrite is the convenience wrapper for single-record callers: alloc a
// serial and stamp in one call.
// CRC: crc-Store.md | R2174-R2176
func (s *Store) stampWrite(txn *bbolt.Tx, prefix, key []byte) error {
	serial, err := s.allocSerial(txn)
	if err != nil {
		return err
	}
	return stampWriteWith(txn, prefix, key, serial)
}

// deleteStamp removes the S-side-index entry for (prefix + key). No-op if
// absent. Used by embedding-record delete paths to keep the side index in
// sync. No tombstone serials are introduced.
// CRC: crc-Store.md | R2185, R2186, R2191
func deleteStamp(txn *bbolt.Tx, prefix, key []byte) error {
	return bDel(txn, serialKey(prefix, key))
}

// RecordSerial returns the stamped serial of the record at (prefix + key).
// found is false iff no S-entry exists for that (prefix, key).
// CRC: crc-Store.md | R2188
func (s *Store) RecordSerial(prefix, key []byte) (serial uint64, found bool, err error) {
	err = s.bolt.View(func(txn *bbolt.Tx) error {
		v, gerr := bGet(txn, serialKey(prefix, key))
		if isNotFound(gerr) {
			return nil
		}
		if gerr != nil {
			return gerr
		}
		serial, _ = binary.Uvarint(v)
		found = true
		return nil
	})
	return serial, found, err
}

// WalkRecordsSinceSerial walks the S<prefix> side index in key order and
// calls fn for each entry whose stamped serial is strictly greater than
// `since`. fn receives the original record's full key (with the leading
// 'S' byte stripped, so the original prefix bytes lead) and the decoded
// serial. A non-nil error from fn stops iteration and is returned.
// CRC: crc-Store.md | R2189, R2190
func (s *Store) WalkRecordsSinceSerial(prefix []byte, since uint64, fn func(originalKey []byte, serial uint64) error) error {
	sPrefix := serialKey(prefix, nil) // 'S' + prefix
	return s.bolt.View(func(txn *bbolt.Tx) error {
		return scanPrefix(txn, sPrefix, func(k, v []byte) error {
			serial, _ := binary.Uvarint(v)
			if serial <= since {
				return nil
			}
			return fn(k[1:], serial) // strip leading 'S'
		})
	})
}

// --- Embedding records (R1289-R1294) ---

func embedValueKey(tvid uint64) []byte {
	key := []byte(prefixEmbedValue)
	return encodeVarint(key, tvid)
}

// embedDefKey builds an ED key: ED + tagname + \x00 + fileid. R3841
func embedDefKey(tag string, fileid uint64) []byte {
	return tagIDKey(prefixEmbedDef, tag, fileid)
}

// TagDefRef identifies a single (tag, fileid) tag-definition pair.
// Description is populated by MissingTagDefEmbeddings so the Librarian
// can embed without a second LMDB read. R2151, R2157
type TagDefRef struct {
	Tag         string
	FileID      uint64
	Description string
}

// WriteTagNameEmbedding appends an embedding vector to a T record.
// T record value layout (count:4bytes + float32 vector) is unchanged
// by stamping. Stamps ST<tag> in the same txn.
// CRC: crc-Store.md | R1289, R2178, R2179
func (s *Store) WriteTagNameEmbedding(tag string, vec []float32) error {
	tk := tagTotalKey(tag)
	return s.bolt.Update(func(txn *bbolt.Tx) error {
		v, err := bGet(txn, tk)
		if err != nil && !isNotFound(err) {
			return err
		}
		val := make([]byte, 4)
		if v != nil {
			copy(val, v[:4]) // preserve count
		}
		val = append(val, float32ToBytes(vec)...)
		if err := bPut(txn, tk, val); err != nil {
			return err
		}
		return s.stampWrite(txn, []byte{byte(prefixTagTotal)}, []byte(tag))
	})
}

// WriteTagValueEmbedding writes an EV record. EV value layout is unchanged
// by stamping. Stamps SEV<tvid-varint> in the same txn.
// CRC: crc-Store.md | R1290, R2178, R2180
func (s *Store) WriteTagValueEmbedding(tvid uint64, vec []float32) error {
	return s.bolt.Update(func(txn *bbolt.Tx) error {
		key := embedValueKey(tvid)
		if err := bPut(txn, key, float32ToBytes(vec)); err != nil {
			return err
		}
		return s.stampWrite(txn, []byte(prefixEmbedValue), key[len(prefixEmbedValue):])
	})
}

// ReadTagNameEmbedding reads the embedding vector from a T record.
// Returns nil if no embedding is present.
func (s *Store) ReadTagNameEmbedding(tag string) ([]float32, error) {
	tk := tagTotalKey(tag)
	var vec []float32
	err := s.bolt.View(func(txn *bbolt.Tx) error {
		v, err := bGet(txn, tk)
		if isNotFound(err) {
			return nil
		}
		if err != nil {
			return err
		}
		if len(v) > 4 {
			vec = bytesToFloat32(v[4:])
		}
		return nil
	})
	return vec, err
}

// ReadTagValueEmbedding reads an EV record.
func (s *Store) ReadTagValueEmbedding(tvid uint64) ([]float32, error) {
	var vec []float32
	err := s.bolt.View(func(txn *bbolt.Tx) error {
		v, err := bGet(txn, embedValueKey(tvid))
		if isNotFound(err) {
			return nil
		}
		if err != nil {
			return err
		}
		vec = bytesToFloat32(v)
		return nil
	})
	return vec, err
}

// ScanTagNameEmbeddings returns all T records that have embeddings as tag → vector.
func (s *Store) ScanTagNameEmbeddings() (map[string][]float32, error) {
	result := make(map[string][]float32)
	err := s.bolt.View(func(txn *bbolt.Tx) error {
		return scanPrefix(txn, []byte{byte(prefixTagTotal)}, func(k, v []byte) error {
			if len(k) >= 2 && len(v) > 4 {
				result[string(k[1:])] = bytesToFloat32(v[4:])
			}
			return nil
		})
	})
	return result, err
}

// TagDefEmbedding pairs a (tag, fileid) ED key with its decoded vector.
// CRC: crc-Store.md | R2151, R2164
type TagDefEmbedding struct {
	Tag    string
	FileID uint64
	Vec    []float32
}

// ScanTagDefEmbeddings returns every ED record as a flat slice. Used
// by Librarian.SuggestTagNames to cosine-score each definition vector
// against a chunk's EC vector. Order is undefined.
// CRC: crc-Store.md | R2164
func (s *Store) ScanTagDefEmbeddings() ([]TagDefEmbedding, error) {
	var out []TagDefEmbedding
	err := s.bolt.View(func(txn *bbolt.Tx) error {
		return scanPrefix(txn, []byte(prefixEmbedDef), func(k, v []byte) error {
			tag, fid, ok := parseTagIDKey(k, len(prefixEmbedDef)) // R3841
			if !ok {
				return nil
			}
			out = append(out, TagDefEmbedding{Tag: tag, FileID: fid, Vec: bytesToFloat32(v)})
			return nil
		})
	})
	return out, err
}

// TagTerm is one (tag, term) pair: the key of an EW record.
type TagTerm struct {
	Tag  string
	Term string
}

// termEmbedKey builds an EW key: `EW` + tag + `\x00` + term.
// CRC: crc-Store.md | R3885
func termEmbedKey(tag, term string) []byte {
	key := make([]byte, 0, len(prefixEmbedTerm)+len(tag)+1+len(term))
	key = append(key, prefixEmbedTerm...)
	key = append(key, tag...)
	key = append(key, 0)
	return append(key, term...)
}

// WriteTermEmbeddings writes EW records, one per (tag, term), in one
// transaction, int8-quantized with the EC codec. No S stamp: nothing reads
// EW freshness.
// CRC: crc-Store.md | R3885
func (s *Store) WriteTermEmbeddings(terms []TagTerm, vecs [][]float32) error {
	return s.bolt.Update(func(txn *bbolt.Tx) error {
		for i, tt := range terms {
			if err := bPut(txn, termEmbedKey(tt.Tag, tt.Term), encodeChunkVec(vecs[i])); err != nil {
				return err
			}
		}
		return nil
	})
}

// ScanTermEmbeddings returns every EW record as (tag, term) → stored vector
// bytes, for cosineFromBytes. Records no live value carries any longer are
// returned too; callers skip them.
// CRC: crc-Store.md | R3885, R3887
func (s *Store) ScanTermEmbeddings() (map[TagTerm][]byte, error) {
	result := make(map[TagTerm][]byte)
	err := s.bolt.View(func(txn *bbolt.Tx) error {
		return scanPrefix(txn, []byte(prefixEmbedTerm), func(k, v []byte) error {
			tag, term, ok := strings.Cut(string(k[len(prefixEmbedTerm):]), "\x00")
			if ok {
				result[TagTerm{tag, term}] = append([]byte(nil), v...)
			}
			return nil
		})
	})
	return result, err
}

// ScanTagValueEmbeddings returns all EV records as tvid → vector.
func (s *Store) ScanTagValueEmbeddings() (map[uint64][]float32, error) {
	result := make(map[uint64][]float32)
	err := s.bolt.View(func(txn *bbolt.Tx) error {
		return scanPrefix(txn, []byte(prefixEmbedValue), func(k, v []byte) error {
			if len(k) <= len(prefixEmbedValue) {
				return nil
			}
			id, _ := binary.Uvarint(k[len(prefixEmbedValue):])
			if id > 0 {
				result[id] = bytesToFloat32(v)
			}
			return nil
		})
	})
	return result, err
}

// MissingTagNameEmbeddings returns tag names from T records that lack embeddings.
func (s *Store) MissingTagNameEmbeddings() ([]string, error) {
	var missing []string
	err := s.bolt.View(func(txn *bbolt.Tx) error {
		return scanPrefix(txn, []byte{byte(prefixTagTotal)}, func(k, v []byte) error {
			if len(k) >= 2 && len(v) >= 4 && len(v) == 4 {
				// Has count but no embedding
				missing = append(missing, string(k[1:]))
			}
			return nil
		})
	})
	return missing, err
}

// MissingTagValueEmbeddings returns tvids from V records that lack EV records.
// CRC: crc-Store.md | R1292
func (s *Store) MissingTagValueEmbeddings() ([]uint64, error) {
	var missing []uint64
	err := s.bolt.View(func(txn *bbolt.Tx) error {
		// Collect all tvids from V records
		tvids := make(map[uint64]bool)
		if err := scanPrefix(txn, []byte{byte(prefixTagValue)}, func(k, _ []byte) error {
			_, _, tvid, ok := parseVKey(k)
			if ok && tvid > 0 {
				tvids[tvid] = true
			}
			return nil
		}); err != nil {
			return err
		}
		// Remove tvids that already have EV records
		if err := scanPrefix(txn, []byte(prefixEmbedValue), func(k, _ []byte) error {
			if len(k) > len(prefixEmbedValue) {
				id, _ := binary.Uvarint(k[len(prefixEmbedValue):])
				if id > 0 {
					delete(tvids, id)
				}
			}
			return nil
		}); err != nil {
			return err
		}
		// What remains is missing
		for tvid := range tvids {
			missing = append(missing, tvid)
		}
		return nil
	})
	return missing, err
}

// WriteTagDefEmbedding writes an ED record keyed by (tag, fileid). ED
// value layout is unchanged by stamping. Stamps SED<tag><fileid:8> in
// the same txn.
// CRC: crc-Store.md | R2151, R2153, R2159, R2178, R2181
func (s *Store) WriteTagDefEmbedding(tag string, fileid uint64, vec []float32) error {
	return s.bolt.Update(func(txn *bbolt.Tx) error {
		key := embedDefKey(tag, fileid)
		if err := bPut(txn, key, float32ToBytes(vec)); err != nil {
			return err
		}
		return s.stampWrite(txn, []byte(prefixEmbedDef), key[len(prefixEmbedDef):])
	})
}

// ReadTagDefEmbedding reads an ED record. Returns (nil, nil) if absent.
// CRC: crc-Store.md | R2159
func (s *Store) ReadTagDefEmbedding(tag string, fileid uint64) ([]float32, error) {
	var vec []float32
	err := s.bolt.View(func(txn *bbolt.Tx) error {
		v, err := bGet(txn, embedDefKey(tag, fileid))
		if isNotFound(err) {
			return nil
		}
		if err != nil {
			return err
		}
		vec = bytesToFloat32(v)
		return nil
	})
	return vec, err
}

// MissingTagDefEmbeddings returns (tag, fileid, description) tuples that
// have a D record but no matching ED record. Pure DB scan: enumerates
// every D record's description, then strips pairs already covered by
// ED. Crash-safe and self-recovering — the next post-reconcile pass
// picks up anything left unwritten.
// CRC: crc-Store.md | R2157
func (s *Store) MissingTagDefEmbeddings() ([]TagDefRef, error) {
	type tdKey struct {
		tag    string
		fileid uint64
	}
	missing := make(map[tdKey]string)
	err := s.bolt.View(func(txn *bbolt.Tx) error {
		// Collect every D record as a candidate.
		if err := scanPrefix(txn, []byte{byte(prefixTagDef)}, func(k, v []byte) error {
			if tag, fid, ok := parseTagIDKey(k, 1); ok { // R3841
				missing[tdKey{tag, fid}] = string(v)
			}
			return nil
		}); err != nil {
			return err
		}
		// Strip pairs that already have an ED record.
		return scanPrefix(txn, []byte(prefixEmbedDef), func(k, _ []byte) error {
			if tag, fid, ok := parseTagIDKey(k, len(prefixEmbedDef)); ok { // R3841
				delete(missing, tdKey{tag, fid})
			}
			return nil
		})
	})
	if err != nil {
		return nil, err
	}
	out := make([]TagDefRef, 0, len(missing))
	for k, desc := range missing {
		out = append(out, TagDefRef{Tag: k.tag, FileID: k.fileid, Description: desc})
	}
	return out, nil
}

// ScanVRecordTvids returns the live tvid → (tag, value) mapping. Reads
// the in-memory TvidMap; the V-record scan only runs once during
// LoadTvidMap. CRC: crc-Store.md | R1310, R1956
func (s *Store) ScanVRecordTvids() (map[uint64]TagAlt, error) {
	return s.tvids.Snapshot(), nil
}

// scanVRecordTvidsRaw is the persistent V-prefix scan. Called once by
// TvidMap.LoadFromStore at startup; not used afterwards.
// CRC: crc-Store.md | R1958
func (s *Store) scanVRecordTvidsRaw() (map[uint64]TagAlt, error) {
	result := make(map[uint64]TagAlt)
	err := s.bolt.View(func(txn *bbolt.Tx) error {
		return scanPrefix(txn, []byte{byte(prefixTagValue)}, func(k, _ []byte) error {
			tag, value, tvid, ok := parseVKey(k)
			if ok && tvid > 0 {
				result[tvid] = TagAlt{Tag: tag, Value: value}
			}
			return nil
		})
	})
	return result, err
}

// DropEmbeddings strips embedding vectors from T records and deletes
// all EV and ED records. Triggered by tag_model mismatch — every
// vector tied to the old model goes together. ST*/SEV*/SED* side-index
// entries are dropped in the same txn; SEC* is preserved (EC is not
// part of DropEmbeddings).
// CRC: crc-Store.md | R1294, R2160, R2187
func (s *Store) DropEmbeddings() error {
	return s.bolt.Update(func(txn *bbolt.Tx) error {
		// Strip vectors from T records (keep count)
		if err := scanPrefix(txn, []byte{byte(prefixTagTotal)}, func(k, v []byte) error {
			if len(v) > 4 {
				val := make([]byte, 4)
				copy(val, v[:4])
				return bPut(txn, k, val)
			}
			return nil
		}); err != nil {
			return err
		}
		// Delete all EV records
		if err := scanPrefix(txn, []byte(prefixEmbedValue), func(k, _ []byte) error {
			return bDel(txn, k)
		}); err != nil {
			return err
		}
		// Delete all ED records. R2160
		if err := scanPrefix(txn, []byte(prefixEmbedDef), func(k, _ []byte) error {
			return bDel(txn, k)
		}); err != nil {
			return err
		}
		// R3887, R3888: delete all EW records; term vectors derive from the
		// same model, and the next batch embed regenerates them.
		if err := scanPrefix(txn, []byte(prefixEmbedTerm), func(k, _ []byte) error {
			return bDel(txn, k)
		}); err != nil {
			return err
		}
		// Delete every ST*, SEV*, SED* side-index entry. SEC* is preserved
		// (DropEmbeddings does not touch EC). R2187
		dropSerial := func(prefix []byte) error {
			return scanPrefix(txn, serialKey(prefix, nil), func(k, _ []byte) error {
				return bDel(txn, k)
			})
		}
		if err := dropSerial([]byte{byte(prefixTagTotal)}); err != nil {
			return err
		}
		if err := dropSerial([]byte(prefixEmbedValue)); err != nil {
			return err
		}
		if err := dropSerial([]byte(prefixEmbedDef)); err != nil {
			return err
		}
		// Delete all HC records and their SHC stamps. R2231
		if err := scanPrefix(txn, []byte(prefixHotCorrelation), func(k, _ []byte) error {
			return bDel(txn, k)
		}); err != nil {
			return err
		}
		return dropSerial([]byte(prefixHotCorrelation))
	})
}

// --- Hot Correlation Records (HC) ---
// CRC: crc-Store.md | R2226-R2231

// HotCorrelation pairs a chunkID with its cosine score against a tag's
// definition vectors. Stored under HC[tag][chunkID:8].
// CRC: crc-Store.md | R2226, R2227
type HotCorrelation struct {
	ChunkID uint64
	Score   float64
}

// hotCorrKey builds an HC key: HC + tagname + \x00 + chunkid.
// Same encoding as embedDefKey, with chunkid replacing fileid.
// CRC: crc-Store.md | R3841
func hotCorrKey(tag string, chunkID uint64) []byte {
	return tagIDKey(prefixHotCorrelation, tag, chunkID)
}

// hotCorrValue packs a cosine score into 8 big-endian bytes.
// CRC: crc-Store.md | R2227
func hotCorrValue(score float64) []byte {
	var buf [8]byte
	binary.BigEndian.PutUint64(buf[:], math.Float64bits(score))
	return buf[:]
}

// hotCorrParse decodes an HC value into its float64 score. Returns 0 if
// the value is shorter than 8 bytes (defensive — should never happen).
func hotCorrParse(v []byte) float64 {
	if len(v) < 8 {
		return 0
	}
	return math.Float64frombits(binary.BigEndian.Uint64(v))
}

// WriteHotCorrelation writes one HC entry and stamps SHC<tag><chunkid>
// in the same LMDB transaction. The stamp is the entry's alibi at
// freshness check time (R2229).
// CRC: crc-Store.md | R2226, R2227, R2229
func (s *Store) WriteHotCorrelation(tag string, chunkID uint64, score float64) error {
	return s.bolt.Update(func(txn *bbolt.Tx) error {
		key := hotCorrKey(tag, chunkID)
		if err := bPut(txn, key, hotCorrValue(score)); err != nil {
			return err
		}
		return s.stampWrite(txn, []byte(prefixHotCorrelation), key[len(prefixHotCorrelation):])
	})
}

// ReadHotCorrelations returns every HC entry for a tag. Order is
// undefined — caller sorts.
// The scan prefix ends in the tag's NUL, so a longer tag that starts the
// same way is never reached.
// CRC: crc-Store.md | R3841
func (s *Store) ReadHotCorrelations(tag string) ([]HotCorrelation, error) {
	prefix := tagIDPrefix(prefixHotCorrelation, tag)
	var out []HotCorrelation
	err := s.bolt.View(func(txn *bbolt.Tx) error {
		return scanPrefix(txn, prefix, func(k, v []byte) error {
			_, chunkID, ok := parseTagIDKey(k, len(prefixHotCorrelation))
			if !ok {
				return nil
			}
			out = append(out, HotCorrelation{ChunkID: chunkID, Score: hotCorrParse(v)})
			return nil
		})
	})
	return out, err
}

// DeleteHotCorrelation removes one HC entry and its matching SHC stamp
// in the same txn. No-op if the entry is absent.
// CRC: crc-Store.md | R2229
func (s *Store) DeleteHotCorrelation(tag string, chunkID uint64) error {
	return s.bolt.Update(func(txn *bbolt.Tx) error {
		key := hotCorrKey(tag, chunkID)
		if err := bDel(txn, key); err != nil && !isNotFound(err) {
			return err
		}
		return deleteStamp(txn, []byte(prefixHotCorrelation), key[len(prefixHotCorrelation):])
	})
}

// ReplaceHotCorrelations atomically replaces a tag's HC entries with
// the supplied slice. All deletes and writes happen in one LMDB txn;
// every new entry is stamped with that txn's serial. Used by the
// sweep's phase-3 tag rebuild.
// CRC: crc-Store.md | R2229, R2238, R3841
func (s *Store) ReplaceHotCorrelations(tag string, entries []HotCorrelation) error {
	return s.bolt.Update(func(txn *bbolt.Tx) error {
		// Delete every existing HC entry for this tag, plus its stamp.
		prefix := tagIDPrefix(prefixHotCorrelation, tag)
		if err := scanPrefix(txn, prefix, func(k, _ []byte) error {
			if _, _, ok := parseTagIDKey(k, len(prefixHotCorrelation)); !ok {
				return nil
			}
			origKey := append([]byte(nil), k...)
			if err := bDel(txn, k); err != nil {
				return err
			}
			return deleteStamp(txn, []byte(prefixHotCorrelation), origKey[len(prefixHotCorrelation):])
		}); err != nil {
			return err
		}
		if len(entries) == 0 {
			return nil
		}
		// One serial per replace call — all new entries in this batch share it.
		serial, err := s.allocSerial(txn)
		if err != nil {
			return err
		}
		for _, e := range entries {
			key := hotCorrKey(tag, e.ChunkID)
			if err := bPut(txn, key, hotCorrValue(e.Score)); err != nil {
				return err
			}
			if err := stampWriteWith(txn, []byte(prefixHotCorrelation), key[len(prefixHotCorrelation):], serial); err != nil {
				return err
			}
		}
		return nil
	})
}

// MaxTagDefSerial returns the maximum recorded serial across the tag's
// SED side-index entries. Zero if the tag has no defs. Used by HC's
// alibi-stamp freshness check — a tag's HC entry is stale if any of
// its def serials has advanced past the entry's own stamp.
// CRC: crc-Store.md | R2229, R2249, R3841, R3843
func (s *Store) MaxTagDefSerial(tag string) (uint64, error) {
	sed := serialKey([]byte(prefixEmbedDef), nil)
	prefix := tagIDPrefix(string(sed), tag)
	var maxSerial uint64
	err := s.bolt.View(func(txn *bbolt.Tx) error {
		return scanPrefix(txn, prefix, func(k, v []byte) error {
			if _, _, ok := parseTagIDKey(k, len(sed)); !ok {
				return nil
			}
			serial, _ := binary.Uvarint(v)
			if serial > maxSerial {
				maxSerial = serial
			}
			return nil
		})
	})
	return maxSerial, err
}

// DropHotCorrelations deletes every HC record and every SHC side-index
// entry. Called by DropEmbeddings on model swap.
// CRC: crc-Store.md | R2231
func (s *Store) DropHotCorrelations() error {
	return s.bolt.Update(func(txn *bbolt.Tx) error {
		if err := scanPrefix(txn, []byte(prefixHotCorrelation), func(k, _ []byte) error {
			return bDel(txn, k)
		}); err != nil {
			return err
		}
		return scanPrefix(txn, serialKey([]byte(prefixHotCorrelation), nil), func(k, _ []byte) error {
			return bDel(txn, k)
		})
	})
}

// --- Chunk Embedding Records (EC/EF) ---
// CRC: crc-Store.md | R1833-R1845

// R3840: EC and EF keys hold their id as an ordered varint.
func chunkEmbedKey(chunkID uint64) []byte {
	return microfts2.AppendKeyID([]byte(prefixEmbedChunk), chunkID)
}

func fileCentroidKey(fileID uint64) []byte {
	return microfts2.AppendKeyID([]byte(prefixEmbedFileCent), fileID)
}

// ChunkVec pairs a chunkID with its embedding vector. R1837
type ChunkVec struct {
	ChunkID uint64
	Vec     []float32
}

// WriteChunkEmbedding writes one EC record keyed by chunkID. EC value
// layout is unchanged by stamping. Stamps SEC<chunkID-varint> in the
// same txn.
// CRC: crc-Store.md | R1836, R2178, R2182
func (s *Store) WriteChunkEmbedding(chunkID uint64, vec []float32) error {
	return s.bolt.Update(func(txn *bbolt.Tx) error {
		key := chunkEmbedKey(chunkID)
		if err := bPut(txn, key, encodeChunkVec(vec)); err != nil { // R3755
			return err
		}
		return s.stampWrite(txn, []byte(prefixEmbedChunk), key[len(prefixEmbedChunk):])
	})
}

// WriteChunkEmbeddingBatch writes multiple EC records in a single
// transaction. One serial is allocated for the batch; every SEC entry is
// stamped with that one serial.
// CRC: crc-Store.md | R1837, R2183
func (s *Store) WriteChunkEmbeddingBatch(chunks []ChunkVec) error {
	if len(chunks) == 0 {
		return nil
	}
	return s.bolt.Update(func(txn *bbolt.Tx) error {
		serial, err := s.allocSerial(txn)
		if err != nil {
			return err
		}
		for _, c := range chunks {
			key := chunkEmbedKey(c.ChunkID)
			if err := bPut(txn, key, encodeChunkVec(c.Vec)); err != nil { // R3755
				return err
			}
			if err := stampWriteWith(txn, []byte(prefixEmbedChunk), key[len(prefixEmbedChunk):], serial); err != nil {
				return err
			}
		}
		return nil
	})
}

// ReadChunkEmbedding reads one EC record by chunkID.
// CRC: crc-Store.md | R1838
func (s *Store) ReadChunkEmbedding(chunkID uint64) ([]float32, error) {
	var vec []float32
	err := s.bolt.View(func(txn *bbolt.Tx) error {
		v, err := bGet(txn, chunkEmbedKey(chunkID))
		if err != nil {
			return err
		}
		vec = decodeChunkVec(v) // R3754: copies out of the mmap
		return nil
	})
	if isNotFound(err) {
		return nil, nil
	}
	return vec, err
}

// ReadChunkEmbeddings batch reads EC records for centroid computation.
// CRC: crc-Store.md | R1842
func (s *Store) ReadChunkEmbeddings(chunkIDs []uint64) [][]float32 {
	result := make([][]float32, len(chunkIDs))
	s.bolt.View(func(txn *bbolt.Tx) error {
		for i, id := range chunkIDs {
			v, err := bGet(txn, chunkEmbedKey(id))
			if err != nil {
				continue
			}
			result[i] = decodeChunkVec(v) // R3754: copies out of the mmap
		}
		return nil
	})
	return result
}

// DeleteChunkEmbedding deletes one EC record by chunkID and its matching
// SEC side-index entry.
// CRC: crc-Store.md | R1839, R2185
func (s *Store) DeleteChunkEmbedding(chunkID uint64) error {
	return s.bolt.Update(func(txn *bbolt.Tx) error {
		return s.DeleteChunkEmbeddingInTxn(txn, chunkID)
	})
}

// DeleteChunkEmbeddingInTxn deletes one EC record using an existing
// transaction; also drops the matching SEC side-index entry.
// CRC: crc-Store.md | R1840, R2185
func (s *Store) DeleteChunkEmbeddingInTxn(txn *bbolt.Tx, chunkID uint64) error {
	key := chunkEmbedKey(chunkID)
	err := bDel(txn, key)
	if err != nil && !isNotFound(err) {
		return err
	}
	return deleteStamp(txn, []byte(prefixEmbedChunk), key[len(prefixEmbedChunk):])
}

// WriteFileCentroid writes one EF record (running sum + count).
// CRC: crc-Store.md | R1602, R1835
func (s *Store) WriteFileCentroid(fileID uint64, sum []float32, count uint32) error {
	return s.bolt.Update(func(txn *bbolt.Tx) error {
		if count == 0 {
			err := bDel(txn, fileCentroidKey(fileID))
			if isNotFound(err) {
				return nil
			}
			return err
		}
		buf := float32ToBytes(sum)
		countBuf := make([]byte, 4)
		binary.LittleEndian.PutUint32(countBuf, count)
		buf = append(buf, countBuf...)
		return bPut(txn, fileCentroidKey(fileID), buf)
	})
}

// ReadFileCentroid reads one EF record. Returns sum, count.
// CRC: crc-Store.md | R1603
func (s *Store) ReadFileCentroid(fileID uint64) ([]float32, uint32, error) {
	var sum []float32
	var count uint32
	err := s.bolt.View(func(txn *bbolt.Tx) error {
		v, err := bGet(txn, fileCentroidKey(fileID))
		if err != nil {
			return err
		}
		data := make([]byte, len(v))
		copy(data, v)
		if len(data) < 4 {
			return fmt.Errorf("EF record too short")
		}
		count = binary.LittleEndian.Uint32(data[len(data)-4:])
		sum = bytesToFloat32(data[:len(data)-4])
		return nil
	})
	if isNotFound(err) {
		return nil, 0, nil
	}
	return sum, count, err
}

// DeleteFileCentroid deletes one EF record.
func (s *Store) DeleteFileCentroid(fileID uint64) error {
	return s.bolt.Update(func(txn *bbolt.Tx) error {
		err := bDel(txn, fileCentroidKey(fileID))
		if isNotFound(err) {
			return nil
		}
		return err
	})
}

// DeleteFileCentroidInTxn deletes one EF record using an existing transaction.
// CRC: crc-Store.md | R1841
func (s *Store) DeleteFileCentroidInTxn(txn *bbolt.Tx, fileID uint64) error {
	err := bDel(txn, fileCentroidKey(fileID))
	if isNotFound(err) {
		return nil
	}
	return err
}

// ScanFileCentroids returns all EF records as fileID → centroid (sum/count).
// R1619: centroid at query time is sum / count (computed below as s/count).
// CRC: crc-Store.md | R1605, R1619
func (s *Store) ScanFileCentroids() (map[uint64][]float32, error) {
	result := make(map[uint64][]float32)
	err := s.bolt.View(func(txn *bbolt.Tx) error {
		return scanPrefix(txn, []byte(prefixEmbedFileCent), func(k, v []byte) error {
			rest := k[len(prefixEmbedFileCent):]
			fileID, _ := microfts2.KeyID(rest) // R3840
			data := make([]byte, len(v))
			copy(data, v)
			if len(data) < 4 {
				return nil
			}
			count := binary.LittleEndian.Uint32(data[len(data)-4:])
			sum := bytesToFloat32(data[:len(data)-4])
			if count == 0 || len(sum) < 2 {
				return nil
			}
			centroid := make([]float32, len(sum))
			for i, s := range sum {
				centroid[i] = s / float32(count)
			}
			result[fileID] = centroid
			return nil
		})
	})
	return result, err
}

// ScanFileCentroidCounts scans all EF records, returning fileID → stored count.
func (s *Store) ScanFileCentroidCounts() (map[uint64]uint32, error) {
	result := make(map[uint64]uint32)
	err := s.bolt.View(func(txn *bbolt.Tx) error {
		return scanPrefix(txn, []byte(prefixEmbedFileCent), func(k, v []byte) error {
			rest := k[len(prefixEmbedFileCent):]
			fileID, _ := microfts2.KeyID(rest) // R3840
			data := make([]byte, len(v))
			copy(data, v)
			if len(data) < 4 {
				return nil
			}
			count := binary.LittleEndian.Uint32(data[len(data)-4:])
			result[fileID] = count
			return nil
		})
	})
	return result, err
}

// ViewChunkEmbeddings cursor-walks the EC prefix inside a single
// LMDB View. fn receives the open txn, the chunkID, and the raw
// vector bytes (length is len(vec)/4 float32s). Reading further
// records inside the same txn (e.g. fts.ReadCRecord) is safe.
// Returning false stops the scan; returning an error aborts.
// CRC: crc-Store.md | R1915
func (s *Store) ViewChunkEmbeddings(fn func(txn *bbolt.Tx, chunkID uint64, vec []byte) (cont bool, err error)) error {
	// Read-only streaming scan with early-exit: walk a live cursor directly
	// rather than via scanPrefix (collect-then-delete), so a large EC corpus
	// is not materialized up front and the cont=false early-exit still pays
	// off. Safe because a bbolt View txn cannot mutate the bucket.
	// CRC: crc-Store.md | R2979
	prefix := []byte(prefixEmbedChunk)
	err := s.bolt.View(func(txn *bbolt.Tx) error {
		c := arkBucket(txn).Cursor()
		for k, v := c.Seek(prefix); k != nil && bytes.HasPrefix(k, prefix); k, v = c.Next() {
			chunkID, _ := microfts2.KeyID(k[len(prefix):]) // R3840
			cont, err := fn(txn, chunkID, v)
			if err != nil {
				return err
			}
			if !cont {
				return errStopScan
			}
		}
		return nil
	})
	if err == errStopScan {
		return nil
	}
	return err
}

// ConvertChunkEmbeddingsInt8 rewrites every float32 EC value in the int8
// encoding, batch values at a time, each batch read in one View and written
// in its own Update so memory stays bounded. The SEC stamps are left alone:
// the vectors mean what they meant. Values already int8 (or the tag-only
// sentinel) are skipped, so an interrupted run resumes where it stopped.
// It reports the running count to progress after each batch, and returns
// how many values it converted and their bytes before and after.
// CRC: crc-Store.md | R3756
func (s *Store) ConvertChunkEmbeddingsInt8(batch int, progress func(converted int)) (converted int, before, after int64, err error) {
	prefix := []byte(prefixEmbedChunk)
	next := prefix
	for next != nil {
		var keys, vals [][]byte
		var resume []byte
		err = s.bolt.View(func(txn *bbolt.Tx) error {
			c := arkBucket(txn).Cursor()
			for k, v := c.Seek(next); k != nil && bytes.HasPrefix(k, prefix); k, v = c.Next() {
				if len(keys) == batch {
					resume = bytes.Clone(k)
					return nil
				}
				if len(v) == 0 || len(v)%4 != 0 {
					continue
				}
				keys = append(keys, bytes.Clone(k))
				vals = append(vals, encodeChunkVec(bytesToFloat32(v)))
				before += int64(len(v))
			}
			return nil
		})
		if err != nil {
			return converted, before, after, err
		}
		if len(keys) > 0 {
			err = s.bolt.Update(func(txn *bbolt.Tx) error {
				for i, k := range keys {
					if err := bPut(txn, k, vals[i]); err != nil {
						return err
					}
					after += int64(len(vals[i]))
				}
				return nil
			})
			if err != nil {
				return converted, before, after, err
			}
			converted += len(keys)
			if progress != nil {
				progress(converted)
			}
		}
		next = resume
	}
	return converted, before, after, nil
}

// ViewChunkEmbeddingBatches cursor-walks the EC prefix in one View txn and
// hands fn up to batch records at a time, the final partial batch included,
// all inside the txn. The value slices point into the mmap: they are valid
// only during fn, and the id and value slices are reused for the next batch.
// CRC: crc-Store.md | R3761
func (s *Store) ViewChunkEmbeddingBatches(batch int, fn func(txn *bbolt.Tx, ids []uint64, vals [][]byte) error) error {
	prefix := []byte(prefixEmbedChunk)
	return s.bolt.View(func(txn *bbolt.Tx) error {
		ids := make([]uint64, 0, batch)
		vals := make([][]byte, 0, batch)
		c := arkBucket(txn).Cursor()
		for k, v := c.Seek(prefix); k != nil && bytes.HasPrefix(k, prefix); k, v = c.Next() {
			id, _ := microfts2.KeyID(k[len(prefix):]) // R3840
			ids = append(ids, id)
			vals = append(vals, v)
			if len(ids) == batch {
				if err := fn(txn, ids, vals); err != nil {
					return err
				}
				ids = ids[:0]
				vals = vals[:0]
			}
		}
		if len(ids) == 0 {
			return nil
		}
		return fn(txn, ids, vals)
	})
}

// ScanChunkEmbeddingKeys scans all EC records, returning chunkID → vector dimension. R1845
func (s *Store) ScanChunkEmbeddingKeys() (map[uint64]int, error) {
	result := make(map[uint64]int)
	err := s.bolt.View(func(txn *bbolt.Tx) error {
		return scanPrefix(txn, []byte(prefixEmbedChunk), func(k, v []byte) error {
			rest := k[len(prefixEmbedChunk):]
			chunkID, _ := microfts2.KeyID(rest) // R3840
			result[chunkID], _ = chunkVecDim(v) // R3752
			return nil
		})
	})
	return result, err
}

// DropChunkEmbeddings deletes all EC and EF records, and drops every SEC*
// side-index entry alongside the EC sweep. EF is not stamped.
// CRC: crc-Store.md | R1606, R1844, R2193
func (s *Store) DropChunkEmbeddings() error {
	return s.bolt.Update(func(txn *bbolt.Tx) error {
		if err := scanPrefix(txn, []byte(prefixEmbedChunk), func(k, _ []byte) error {
			return bDel(txn, k)
		}); err != nil {
			return err
		}
		if err := scanPrefix(txn, []byte(prefixEmbedFileCent), func(k, _ []byte) error {
			return bDel(txn, k)
		}); err != nil {
			return err
		}
		// Drop SEC* side-index entries. R2193
		return scanPrefix(txn, serialKey([]byte(prefixEmbedChunk), nil), func(k, _ []byte) error {
			return bDel(txn, k)
		})
	})
}

// pageContentKey builds the PC[fileID][page] key: the fileID an ordered
// varint, the page LEB128. R1720, R3840
func pageContentKey(fileID uint64, page uint32) []byte {
	key := microfts2.AppendKeyID([]byte(prefixPageContent), fileID)
	return encodeVarint(key, uint64(page))
}

// WritePageContent stores a per-page compressed chunk-text blob. R1720
// CRC: crc-PDFChunker.md | R1721, R1722
func (s *Store) WritePageContent(fileID uint64, page uint32, blob []byte) error {
	return s.bolt.Update(func(txn *bbolt.Tx) error {
		return bPut(txn, pageContentKey(fileID, page), blob)
	})
}

// ReadPageContent fetches a stored page blob. Returns (nil, nil) when absent.
func (s *Store) ReadPageContent(fileID uint64, page uint32) ([]byte, error) {
	var out []byte
	err := s.bolt.View(func(txn *bbolt.Tx) error {
		v, err := bGet(txn, pageContentKey(fileID, page))
		if isNotFound(err) {
			return nil
		}
		if err != nil {
			return err
		}
		out = append(out[:0], v...)
		return nil
	})
	return out, err
}

// RemovePageContents deletes every PC record for a file. R1724
// CRC: crc-PDFChunker.md | R1725
func (s *Store) RemovePageContents(fileID uint64) error {
	return s.bolt.Update(func(txn *bbolt.Tx) error {
		return removePageContentsInTxn(txn, fileID)
	})
}

// removePageContentsInTxn deletes a file's PC records inside the caller's
// transaction, so a file removal takes them with it.
// CRC: crc-Store.md | R3801
func removePageContentsInTxn(txn *bbolt.Tx, fileID uint64) error {
	prefix := microfts2.AppendKeyID([]byte(prefixPageContent), fileID) // R3840
	return scanPrefix(txn, prefix, func(k, _ []byte) error {
		return bDel(txn, k)
	})
}

// --- Bible book index (B) records ---

// bookIndexKey builds the B[source]\0[book]\0[chapter] key. NUL bytes delimit
// the variable-length fields — a literal `0` would collide with the digits in
// a chapter number or a path — and the source leads the key so two scripture
// sources cannot collide on the same book and chapter.
// CRC: crc-Store.md | R3214
func bookIndexKey(source, book string, chapter int) []byte {
	key := make([]byte, 0, len(source)+len(book)+8)
	key = append(key, byte(prefixBookIndex))
	key = append(key, source...)
	key = append(key, 0)
	key = append(key, book...)
	key = append(key, 0)
	return strconv.AppendInt(key, int64(chapter), 10)
}

// WriteBookIndex records that a book's chapter lives in path — one record per
// (source, book, chapter), written by the bible chunker at index time.
// CRC: crc-Store.md | R3214
func (s *Store) WriteBookIndex(source, book string, chapter int, path string) error {
	return s.bolt.Update(func(txn *bbolt.Tx) error {
		return bPut(txn, bookIndexKey(source, book, chapter), []byte(path))
	})
}

// ReadBookIndex returns the file holding (source, book, chapter), or "" when
// no such entry exists. An exact-key read, since chapters do not span files.
// CRC: crc-Store.md | R3214
func (s *Store) ReadBookIndex(source, book string, chapter int) (string, error) {
	var out string
	err := s.bolt.View(func(txn *bbolt.Tx) error {
		v, err := bGet(txn, bookIndexKey(source, book, chapter))
		if isNotFound(err) {
			return nil
		}
		if err != nil {
			return err
		}
		out = string(v)
		return nil
	})
	return out, err
}

// PruneBookIndex deletes every book-index record whose source fails keep —
// the config-resolve sweep that drops entries left by a source that no longer
// declares the bible strategy, or that is gone from the config entirely
// (R3221). The source is read back off the key, which is why it leads the key.
//
// A key with no delimiter is not a record this ever wrote, so it is left
// alone: a sweep should remove what it recognizes, not everything it doesn't.
// CRC: crc-Store.md | R3221
func (s *Store) PruneBookIndex(keep func(source string) bool) error {
	return s.bolt.Update(func(txn *bbolt.Tx) error {
		return scanPrefix(txn, []byte{byte(prefixBookIndex)}, func(k, _ []byte) error {
			rest := k[1:]
			nul := bytes.IndexByte(rest, 0)
			if nul < 0 || keep(string(rest[:nul])) {
				return nil
			}
			return bDel(txn, k)
		})
	})
}

// --- Recall Discussed-tag (RD) records ---

// Discussed is one (tag, value, timestamp) triple from the RD range.
// CRC: crc-Store.md | R2650, R2651
type Discussed struct {
	Tag       string    `json:"tag"`
	Value     string    `json:"value"`
	Timestamp time.Time `json:"timestamp"`
}

// discussedKey builds an RD prefix key: "RD" + session + \x00 + tag + \x00 + value.
// A bare-tag entry (value == "") encodes with an empty trailing value
// segment — the key ends `... + \x00 + tag + \x00`. The `RD` prefix
// is the first occupant of the `R` recall-feature namespace.
// CRC: crc-Store.md | R2648, R2649
func discussedKey(session, tag, value string) []byte {
	key := make([]byte, 0, len(prefixDiscussed)+len(session)+1+len(tag)+1+len(value))
	key = append(key, prefixDiscussed...)
	key = append(key, session...)
	key = append(key, 0)
	key = append(key, tag...)
	key = append(key, 0)
	key = append(key, value...)
	return key
}

// discussedSessionPrefix returns the range-scan prefix for one session.
func discussedSessionPrefix(session string) []byte {
	prefix := make([]byte, 0, len(prefixDiscussed)+len(session)+1)
	prefix = append(prefix, prefixDiscussed...)
	prefix = append(prefix, session...)
	prefix = append(prefix, 0)
	return prefix
}

// parseDiscussedKey extracts the (session, tag, value) triple from an
// RD key. Returns false if the key isn't a well-formed RD record. R2648
func parseDiscussedKey(k []byte) (session, tag, value string, ok bool) {
	if !bytes.HasPrefix(k, []byte(prefixDiscussed)) {
		return "", "", "", false
	}
	rest := k[len(prefixDiscussed):]
	sep1 := bytes.IndexByte(rest, 0)
	if sep1 < 0 {
		return "", "", "", false
	}
	session = string(rest[:sep1])
	rest = rest[sep1+1:]
	sep2 := bytes.IndexByte(rest, 0)
	if sep2 < 0 {
		return "", "", "", false
	}
	tag = string(rest[:sep2])
	value = string(rest[sep2+1:])
	return session, tag, value, true
}

// AddDiscussed writes one RD record stamped with NOW. Re-adding an
// existing (session, tag, value) overwrites the timestamp. The value
// is exactly 8 bytes (big-endian uint64 unix-nanos), matching the RD
// record layout.
// CRC: crc-Store.md | R2648, R2650
func (s *Store) AddDiscussed(session, tag, value string) error {
	key := discussedKey(session, tag, value)
	val := make([]byte, 8)
	binary.BigEndian.PutUint64(val, uint64(time.Now().UnixNano()))
	return s.bolt.Update(func(txn *bbolt.Tx) error {
		return bPut(txn, key, val)
	})
}

// ListDiscussed range-scans `RD + session + \x00` and returns the
// unexpired entries. `ttl == 0` disables expiry. `since > 0` keeps
// only entries newer than `NOW - since`. Malformed values (not 8
// bytes) are silently skipped — see R2663.
// CRC: crc-Store.md | R2651, R2659, R2663
func (s *Store) ListDiscussed(session string, since, ttl time.Duration) ([]Discussed, error) {
	if session == "" {
		return nil, nil
	}
	prefix := discussedSessionPrefix(session)
	now := time.Now()
	var entries []Discussed
	err := s.bolt.View(func(txn *bbolt.Tx) error {
		return scanPrefix(txn, prefix, func(k, v []byte) error {
			if len(v) != 8 {
				return nil // R2663
			}
			_, tag, value, ok := parseDiscussedKey(k)
			if !ok {
				return nil
			}
			ts := time.Unix(0, int64(binary.BigEndian.Uint64(v)))
			if ttl > 0 && ts.Add(ttl).Before(now) {
				return nil
			}
			if since > 0 && ts.Before(now.Add(-since)) {
				return nil
			}
			entries = append(entries, Discussed{Tag: tag, Value: value, Timestamp: ts})
			return nil
		})
	})
	if err != nil {
		return nil, err
	}
	sort.Slice(entries, func(i, j int) bool {
		if entries[i].Tag != entries[j].Tag {
			return entries[i].Tag < entries[j].Tag
		}
		return entries[i].Value < entries[j].Value
	})
	return entries, nil
}

// ClearDiscussed deletes every RD record under one session.
// Returns the deleted count.
// CRC: crc-Store.md | R2652
func (s *Store) ClearDiscussed(session string) (int, error) {
	if session == "" {
		return 0, nil
	}
	prefix := discussedSessionPrefix(session)
	var deleted int
	err := s.bolt.Update(func(txn *bbolt.Tx) error {
		return scanPrefix(txn, prefix, func(k, _ []byte) error {
			if err := bDel(txn, k); err != nil {
				return err
			}
			deleted++
			return nil
		})
	})
	return deleted, err
}

// ClearAllDiscussed deletes every RD record across every session.
// Returns the deleted count. Intended for testing/reset; routine
// expiry uses PruneDiscussed.
// CRC: crc-Store.md | R2744
func (s *Store) ClearAllDiscussed() (int, error) {
	var deleted int
	err := s.bolt.Update(func(txn *bbolt.Tx) error {
		return scanPrefix(txn, []byte(prefixDiscussed), func(k, _ []byte) error {
			if err := bDel(txn, k); err != nil {
				return err
			}
			deleted++
			return nil
		})
	})
	return deleted, err
}

// PruneDiscussed sweeps RD records across all sessions, deleting
// entries older than `ttl` (or, when `ttl == 0`, deletes nothing —
// "0" means never expire, matching the [recall].discussed_ttl
// convention). Returns the deleted count.
// CRC: crc-Store.md | R2653, R2659
func (s *Store) PruneDiscussed(ttl time.Duration) (int, error) {
	if ttl <= 0 {
		return 0, nil
	}
	cutoff := time.Now().Add(-ttl)
	var deleted int
	err := s.bolt.Update(func(txn *bbolt.Tx) error {
		return scanPrefix(txn, []byte(prefixDiscussed), func(k, v []byte) error {
			if len(v) != 8 {
				// Treat malformed as expired too — same outcome as lazy
				// read, but here we actually clean up. R2663
				if err := bDel(txn, k); err != nil {
					return err
				}
				deleted++
				return nil
			}
			ts := time.Unix(0, int64(binary.BigEndian.Uint64(v)))
			if ts.Before(cutoff) {
				if err := bDel(txn, k); err != nil {
					return err
				}
				deleted++
			}
			return nil
		})
	})
	return deleted, err
}

// surfaceCooldownKey builds an RM key: "RM" + session + \x00 + chunkid varint.
// CRC: crc-Store.md | R2882
func surfaceCooldownKey(session string, chunkID uint64) []byte {
	key := make([]byte, 0, len(prefixSurfaceCooldown)+len(session)+1+binary.MaxVarintLen64)
	key = append(key, prefixSurfaceCooldown...)
	key = append(key, session...)
	key = append(key, 0)
	return microfts2.AppendKeyID(key, chunkID) // R3840
}

// surfaceCooldownSessionPrefix returns the range-scan prefix for one session.
// CRC: crc-Store.md | R2882
func surfaceCooldownSessionPrefix(session string) []byte {
	prefix := make([]byte, 0, len(prefixSurfaceCooldown)+len(session)+1)
	prefix = append(prefix, prefixSurfaceCooldown...)
	prefix = append(prefix, session...)
	prefix = append(prefix, 0)
	return prefix
}

// MarkSurfaced writes/overwrites the RM record for (session, chunkID)
// with NOW unix-nanos, recording that the chunk was surfaced to the
// session (the secretary's surface-cooldown signal). Mirrors AddDiscussed.
// CRC: crc-Store.md | R2882, R2883
func (s *Store) MarkSurfaced(session string, chunkID uint64) error {
	if session == "" {
		return nil
	}
	key := surfaceCooldownKey(session, chunkID)
	val := make([]byte, 8)
	binary.BigEndian.PutUint64(val, uint64(time.Now().UnixNano()))
	return s.bolt.Update(func(txn *bbolt.Tx) error {
		return bPut(txn, key, val)
	})
}

// LastSurfaced reads the RM timestamp for (session, chunkID). Absent
// returns (0, false, nil); a value not exactly 8 bytes is treated as
// absent (read robustness, mirroring RD).
// CRC: crc-Store.md | R2882, R2884
func (s *Store) LastSurfaced(session string, chunkID uint64) (int64, bool, error) {
	if session == "" {
		return 0, false, nil
	}
	key := surfaceCooldownKey(session, chunkID)
	var nanos int64
	var present bool
	err := s.bolt.View(func(txn *bbolt.Tx) error {
		v, err := bGet(txn, key)
		if err != nil {
			if isNotFound(err) {
				return nil
			}
			return err
		}
		if len(v) != 8 {
			return nil // malformed -> absent (R2884)
		}
		nanos = int64(binary.BigEndian.Uint64(v))
		present = true
		return nil
	})
	if err != nil {
		return 0, false, err
	}
	return nanos, present, nil
}

// PruneSurfaceCooldown sweeps RM records across all sessions, deleting
// entries older than ttl (ttl <= 0 deletes nothing). Malformed values
// are dropped too. Returns the deleted count. Mirrors PruneDiscussed.
// CRC: crc-Store.md | R2885
func (s *Store) PruneSurfaceCooldown(ttl time.Duration) (int, error) {
	if ttl <= 0 {
		return 0, nil
	}
	cutoff := time.Now().Add(-ttl)
	var deleted int
	err := s.bolt.Update(func(txn *bbolt.Tx) error {
		return scanPrefix(txn, []byte(prefixSurfaceCooldown), func(k, v []byte) error {
			if len(v) != 8 {
				if err := bDel(txn, k); err != nil {
					return err
				}
				deleted++
				return nil
			}
			ts := time.Unix(0, int64(binary.BigEndian.Uint64(v)))
			if ts.Before(cutoff) {
				if err := bDel(txn, k); err != nil {
					return err
				}
				deleted++
			}
			return nil
		})
	})
	return deleted, err
}

// ClearSurfaceCooldown deletes every RM record under one session.
// Returns the deleted count. Mirrors ClearDiscussed.
// CRC: crc-Store.md | R2887
func (s *Store) ClearSurfaceCooldown(session string) (int, error) {
	if session == "" {
		return 0, nil
	}
	prefix := surfaceCooldownSessionPrefix(session)
	var deleted int
	err := s.bolt.Update(func(txn *bbolt.Tx) error {
		return scanPrefix(txn, prefix, func(k, _ []byte) error {
			if err := bDel(txn, k); err != nil {
				return err
			}
			deleted++
			return nil
		})
	})
	return deleted, err
}

// ClearAllSurfaceCooldown deletes every RM record across all sessions.
// Returns the deleted count. Mirrors ClearAllDiscussed.
// CRC: crc-Store.md | R2887
func (s *Store) ClearAllSurfaceCooldown() (int, error) {
	var deleted int
	err := s.bolt.Update(func(txn *bbolt.Tx) error {
		return scanPrefix(txn, []byte(prefixSurfaceCooldown), func(k, _ []byte) error {
			if err := bDel(txn, k); err != nil {
				return err
			}
			deleted++
			return nil
		})
	})
	return deleted, err
}

// DerivedProposal is one RC record decoded for callers.
// CRC: crc-Store.md | R2678
type DerivedProposal struct {
	ChunkID uint64
	Tagname string
	Tally   uint64
}

// CandidateRow is one pending `@ext-candidate` line as the review console
// sees it — one row per candidate *line*, not per (line, target chunk),
// because accept, reject and amend all act on the line. Everything but
// Tally and Chunks is recovered from SourceTvid, so the record set stores
// nothing new.
// CRC: crc-Store.md | R3252
type CandidateRow struct {
	SourceTvid  uint64   `json:"tvid"`
	Target      string   `json:"target"`
	Chunks      []uint64 `json:"chunks,omitempty"` // empty = attached to nothing
	Tagname     string   `json:"tag"`
	Value       string   `json:"value,omitempty"`
	Insight     string   `json:"insight,omitempty"`
	Disposition string   `json:"disposition"`
	Replace     bool     `json:"replace,omitempty"`
	Tally       uint64   `json:"tally"`
	Date        string   `json:"date,omitempty"`
}

// derivedFreshnessKey returns the RF key for a chunk.
// CRC: crc-Store.md | R2666
func derivedFreshnessKey(chunkID uint64) []byte {
	buf := make([]byte, 0, len(prefixDerivedFreshness)+binary.MaxVarintLen64)
	buf = append(buf, prefixDerivedFreshness...)
	return microfts2.AppendKeyID(buf, chunkID) // R3840
}

// WriteDerivedFreshness stamps a chunk's RF record with the given
// serial inside the caller's write txn.
// CRC: crc-Store.md | Seq: seq-derived-tags.md#1.7 | R2666, R2669, R2675
func (s *Store) WriteDerivedFreshness(txn *bbolt.Tx, chunkID, serial uint64) error {
	key := derivedFreshnessKey(chunkID)
	val := make([]byte, 0, binary.MaxVarintLen64)
	val = encodeVarint(val, serial)
	return bPut(txn, key, val)
}

// ReadDerivedFreshness reads a chunk's RF stamp. Missing or
// malformed varint returns (0, false, nil) — caller treats both as
// "stale, force re-process."
// CRC: crc-Store.md | R2666, R2669, R2681, R2682
func (s *Store) ReadDerivedFreshness(txn *bbolt.Tx, chunkID uint64) (uint64, bool, error) {
	key := derivedFreshnessKey(chunkID)
	v, err := bGet(txn, key)
	if err != nil {
		if isNotFound(err) {
			return 0, false, nil
		}
		return 0, false, err
	}
	serial, n := binary.Uvarint(v)
	if n <= 0 {
		return 0, false, nil // malformed varint — treat as stale (R2681)
	}
	return serial, true, nil
}

// decodeJudgmentValue parses a v3 Recall Judgment value:
// signed-varint(score) + 8-byte BE unix nanos. Returns (score, nanos,
// ok); ok=false signals a value that is not a signed varint followed
// by exactly 8 bytes.
// CRC: crc-Store.md | R2874, R2876
func decodeJudgmentValue(v []byte) (score int64, nanos int64, ok bool) {
	val, n := binary.Varint(v)
	if n <= 0 || len(v)-n != 8 {
		return 0, 0, false
	}
	return val, int64(binary.BigEndian.Uint64(v[n:])), true
}

// encodeJudgmentValue writes the v3 Recall Judgment value:
// signed-varint(score) + 8-byte BE unix nanos.
// CRC: crc-Store.md | R2874
func encodeJudgmentValue(score int64, nanos int64) []byte {
	buf := make([]byte, binary.MaxVarintLen64+8)
	n := binary.PutVarint(buf, score)
	binary.BigEndian.PutUint64(buf[n:n+8], uint64(nanos))
	return buf[:n+8]
}

// MaxEDSerial returns max(RecordSerial(ED, *)) across the ED prefix,
// or 0 if no ED records exist. Cheap with the S substrate.
// CRC: crc-Store.md | R2669
func (s *Store) MaxEDSerial() (uint64, error) {
	var maxS uint64
	err := s.bolt.View(func(txn *bbolt.Tx) error {
		return scanPrefix(txn, serialKey([]byte(prefixEmbedDef), nil), func(_, v []byte) error {
			serial, n := binary.Uvarint(v)
			if n <= 0 {
				return nil
			}
			if serial > maxS {
				maxS = serial
			}
			return nil
		})
	})
	return maxS, err
}

// MaxEVSerial returns max(RecordSerial(EV, *)) across the EV prefix, or 0 if
// no EV records exist. Mirrors MaxEDSerial; the propose pass's EV leg folds it
// into the derivation-freshness threshold so derivation re-triggers when
// tag-value embeddings change (not only definitions).
// CRC: crc-Store.md | R2911
func (s *Store) MaxEVSerial() (uint64, error) {
	var maxS uint64
	err := s.bolt.View(func(txn *bbolt.Tx) error {
		return scanPrefix(txn, serialKey([]byte(prefixEmbedValue), nil), func(_, v []byte) error {
			serial, n := binary.Uvarint(v)
			if n <= 0 {
				return nil
			}
			if serial > maxS {
				maxS = serial
			}
			return nil
		})
	})
	return maxS, err
}

// decodeCandidateRow recovers a candidate line's shape from its source
// tvid: the TARGET, the routed (tagname, value), and the metadata riding
// the line — insight, disposition, replace, first-seen date. Tally and
// Chunks come from the RC records, so the caller fills those. This is the
// single place that knows how to read a candidate line back; both ledger
// shapes go through it. Returns ok=false for a tvid that is not a live
// `@ext-candidate` or whose value no longer parses.
// CRC: crc-Store.md | R3252
func (s *Store) decodeCandidateRow(srcTvid uint64) (CandidateRow, bool) {
	tag, valuePart, ok := s.tvids.Resolve(srcTvid)
	if !ok || tag != extCandidateTag {
		return CandidateRow{}, false
	}
	target, routed, ok := ParseExtTarget(valuePart)
	if !ok {
		return CandidateRow{}, false
	}
	if routed, _, _ = extractCountField(routed); len(routed) == 0 {
		return CandidateRow{}, false
	}
	date, _ := peelDate(strings.TrimLeft(valuePart, " \t"))
	disposition := peelExtCandidateDisposition(valuePart)
	if disposition == "" {
		disposition = extDispositionExternal // the authoring default (R3094)
	}
	return CandidateRow{
		SourceTvid:  srcTvid,
		Target:      target,
		Tagname:     routed[0].Tag,
		Value:       routed[0].Value,
		Insight:     peelExtCandidateInsight(valuePart),
		Disposition: disposition,
		Replace:     peelExtCandidateReplace(valuePart),
		Date:        date,
	}, true
}

// rankCandidateRows imposes the ledger's order and then truncates — never
// the reverse. Unattached rows lead: such a row is the one most likely to
// need a human (a typo'd TARGET, or a corpus change that moved the content
// out from under a good one), and a plain tally sort would let a limit cut
// it off. The tvid tiebreak makes the order total, so repeated calls agree.
// limit <= 0 means unlimited.
// CRC: crc-Store.md | Seq: seq-ext-author.md#7.4.5 | R3253
func rankCandidateRows(rows []CandidateRow, limit int) []CandidateRow {
	sort.Slice(rows, func(i, j int) bool {
		a, b := &rows[i], &rows[j]
		if (len(a.Chunks) == 0) != (len(b.Chunks) == 0) {
			return len(a.Chunks) == 0
		}
		if a.Tally != b.Tally {
			return a.Tally > b.Tally
		}
		if a.Date != b.Date {
			return a.Date > b.Date
		}
		if a.Tagname != b.Tagname {
			return a.Tagname < b.Tagname
		}
		return a.SourceTvid < b.SourceTvid
	})
	if limit > 0 && len(rows) > limit {
		rows = rows[:limit]
	}
	return rows
}

// PendingCandidates returns the pending `@ext-candidate` ledger, ranked.
// An empty filterChunks scans the RC prefix corpus-wide — the default,
// because agents author across sessions and a proposal on a chunk the human
// never pinned is exactly the one a per-card view would hide. A non-empty
// filterChunks narrows through ExtMap.candidateSourcesByChunk, and each
// row's Chunks then holds only the filtered targets the candidate lands on
// (an unattached candidate is on no card, so it appears in the corpus-wide
// shape only). Target chunk 0 is the unattached sentinel (R3254): it puts
// the tvid into the scan without contributing a chunk.
// CRC: crc-Store.md | Seq: seq-ext-author.md#7.4 | R3252, R3253, R3254
func (s *Store) PendingCandidates(filterChunks []uint64, limit int) ([]CandidateRow, error) {
	if s.tvids == nil {
		return nil, nil
	}
	chunksByTvid := make(map[uint64][]uint64)
	tallyByTvid := make(map[uint64]uint64)
	collect := func(srcTvid, targetChunk, tally uint64) {
		if _, seen := chunksByTvid[srcTvid]; !seen {
			chunksByTvid[srcTvid] = nil
		}
		if tally > tallyByTvid[srcTvid] {
			tallyByTvid[srcTvid] = tally
		}
		if targetChunk != 0 {
			chunksByTvid[srcTvid] = append(chunksByTvid[srcTvid], targetChunk)
		}
	}
	err := s.bolt.View(func(txn *bbolt.Tx) error {
		if len(filterChunks) == 0 {
			return s.ScanAllDerivedCandidates(txn, func(srcTvid, targetChunk, tally uint64) error {
				collect(srcTvid, targetChunk, tally)
				return nil
			})
		}
		if s.extmap == nil {
			return nil
		}
		for _, chunkID := range filterChunks {
			for _, srcTvid := range s.extmap.CandidateSourcesForChunk(chunkID) {
				tally, _, terr := s.ReadDerivedCandidate(txn, srcTvid, chunkID)
				if terr != nil {
					return terr
				}
				collect(srcTvid, chunkID, tally)
			}
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	rows := make([]CandidateRow, 0, len(chunksByTvid))
	for srcTvid, chunks := range chunksByTvid {
		row, ok := s.decodeCandidateRow(srcTvid)
		if !ok {
			continue
		}
		row.Chunks = chunks
		row.Tally = tallyByTvid[srcTvid]
		rows = append(rows, row)
	}
	return rankCandidateRows(rows, limit), nil
}

// DerivedProposals returns the derived-tag proposals for one chunk, sorted
// by tally descending — the per-chunk projection of PendingCandidates,
// reduced to the (tagname, tally) pair. Proposals whose tagname is
// net-rejected in rejectByChunk are dropped as defense-in-depth (the
// derivation already skips them). (R3058, R3065, R3067)
// CRC: crc-Store.md | Seq: seq-derived-tags.md#1.7 | R3058, R3065, R3067
func (s *Store) DerivedProposals(chunkID uint64) ([]DerivedProposal, error) {
	if s.extmap == nil || s.tvids == nil {
		return nil, nil
	}
	rows, err := s.PendingCandidates([]uint64{chunkID}, 0)
	if err != nil {
		return nil, err
	}
	var out []DerivedProposal
	for _, row := range rows {
		// A sentinel-only row is attached to nothing, so it is not a
		// proposal *on* this chunk.
		if len(row.Chunks) == 0 || s.extmap.RejectScore(chunkID, row.Tagname) < 0 {
			continue
		}
		out = append(out, DerivedProposal{ChunkID: chunkID, Tagname: row.Tagname, Tally: row.Tally})
	}
	return out, nil
}

// ClearAllDerivedProposals deletes every RC record across the
// corpus. Returns the deleted count. Intended for testing/reset;
// the propose pass would otherwise rewrite RC records as chunks
// become stale.
// CRC: crc-Store.md | R2744
func (s *Store) ClearAllDerivedProposals() (int, error) {
	return s.clearAllByPrefix([]byte(prefixDerivedCandidate))
}

// ClearAllDerivedFreshness deletes every RF record across the
// corpus. Pairs with ClearAllDerivedProposals — without clearing
// RF, the propose pass treats existing chunks as fresh and skips
// the derivation step. Returns the deleted count.
// CRC: crc-Store.md | R2744
func (s *Store) ClearAllDerivedFreshness() (int, error) {
	return s.clearAllByPrefix([]byte(prefixDerivedFreshness))
}

// ClearAllDerivedRejections deletes every RJ record across the
// corpus. Curator-authored judgments are normally durable; this
// helper exists for testing reset and as the v2->v3 migration
// mechanism (`ark connections clean -all -checkpoint` wipes RJ; the
// next reject/reinforce cycle rewrites in v3 signed shape). Returns
// the deleted count.
// CRC: crc-Store.md | R2744, R2880
func (s *Store) ClearAllDerivedRejections() (int, error) {
	return s.clearAllByPrefix([]byte(prefixDerivedRejection))
}

// clearAllByPrefix is the shared scan-and-delete used by the
// recall-substrate Clear* helpers.
func (s *Store) clearAllByPrefix(prefix []byte) (int, error) {
	var deleted int
	err := s.bolt.Update(func(txn *bbolt.Tx) error {
		return scanPrefix(txn, prefix, func(k, _ []byte) error {
			if err := bDel(txn, k); err != nil {
				return err
			}
			deleted++
			return nil
		})
	})
	return deleted, err
}

// AcceptDerived commits a derived proposal by authoring the promotion in
// the target's mirror file: DB.AcceptExtTag rewrites the matching
// @ext-candidate line(s) to @ext, and the indexer lands the X + V edge on
// the subsequent reindex, dropping the RC record by construction — no
// separate RC-delete-and-attach step. Empty value promotes every value
// for that tag. No-op safe when the chunk has no locator. (R3071)
// CRC: crc-Store.md | Seq: seq-derived-tags.md#2.2 | R3071
func (s *Store) AcceptDerived(db *DB, chunkID uint64, tagname, value string) error {
	info, err := db.ChunkInfo(chunkID)
	if err != nil {
		return nil // no locator to name the chunk — nothing to accept
	}
	_, err = db.AcceptExtTag(info.Path+":"+info.Range, tagname, value)
	return err
}

// RejectDerived records a durable rejection of the (chunkID, tagname)
// proposal by authoring an @ext-judgment file tag via DB.RejectExtTag
// (create-or-decrement the signed @count, R3075) — no longer a direct
// RC delete + bbolt judgment write. The indexer derives the RJ record
// on the subsequent reindex; the returned magnitude reflects the
// reject map's current signed score (0 until that reindex materializes
// it). No-op safe when the chunk has no locator. (R3069, R3075)
// CRC: crc-Store.md | Seq: seq-derived-tags.md#3.2 | R3069, R3075
func (s *Store) RejectDerived(db *DB, chunkID uint64, tagname string) (uint64, error) {
	info, err := db.ChunkInfo(chunkID)
	if err != nil {
		return 0, nil // no locator to name the chunk — nothing to reject
	}
	if err := db.RejectExtTag(info.Path+":"+info.Range, tagname, ""); err != nil {
		return 0, err
	}
	if s.extmap == nil {
		return 0, nil
	}
	if score := s.extmap.RejectScore(chunkID, tagname); score < 0 {
		return uint64(-score), nil
	}
	return 0, nil
}

// --- Tag-derived RC/RJ helpers (state B: source_tvid + target_chunkid) ---
//
// RC and RJ re-key from the old (chunkid + tagname) shape to the uniform
// tag-derived family key <class-letter> + source_tvid + target_chunkid,
// siblings of the X record. The routed (tagname, value) is not stored — it is
// recovered from the source tvid, exactly as X recovers its routed tag. These
// helpers are the sole RC/RJ path; the old (chunkid + tagname) key helpers and
// their direct writers were removed when the tag-derived flip landed.

// derivedRoutedKey builds an RC/RJ key: prefix + varint(src_tvid) + varint(target_chunkid).
// CRC: crc-Store.md | R3058, R3059, R3060
func derivedRoutedKey(prefix string, srcTvid, targetChunk uint64) []byte {
	key := make([]byte, 0, len(prefix)+2*binary.MaxVarintLen64)
	key = append(key, prefix...)
	key = encodeVarint(key, srcTvid)
	return microfts2.AppendKeyID(key, targetChunk) // R3840
}

// derivedRoutedPrefix returns the scan prefix for one source tvid
// (prefix + varint(src_tvid)).
// CRC: crc-Store.md | R3058, R3059
func derivedRoutedPrefix(prefix string, srcTvid uint64) []byte {
	key := make([]byte, 0, len(prefix)+binary.MaxVarintLen64)
	key = append(key, prefix...)
	return encodeVarint(key, srcTvid)
}

// parseDerivedRoutedKey extracts src_tvid and target_chunkid from an RC/RJ key.
// Returns ok=false if the key shape doesn't match the given prefix.
// CRC: crc-Store.md | R3058, R3059
func parseDerivedRoutedKey(prefix string, k []byte) (srcTvid, targetChunk uint64, ok bool) {
	if !bytes.HasPrefix(k, []byte(prefix)) {
		return 0, 0, false
	}
	rest := k[len(prefix):]
	srcTvid, n := binary.Uvarint(rest)
	if n <= 0 {
		return 0, 0, false
	}
	rest = rest[n:]
	targetChunk, n = microfts2.KeyID(rest) // R3840
	if n <= 0 || n != len(rest) {
		return 0, 0, false
	}
	return srcTvid, targetChunk, true
}

// WriteDerivedCandidate writes RC[src_tvid][target_chunkid] = varint tally.
// The tally is materialized from the @ext-candidate line's @count field, so the
// caller supplies it (rather than incrementing an internal counter, as the
// retired per-(chunk, tagname) writer did).
// CRC: crc-Store.md | R3058, R3074
func (s *Store) WriteDerivedCandidate(txn *bbolt.Tx, srcTvid, targetChunk, tally uint64) error {
	key := derivedRoutedKey(prefixDerivedCandidate, srcTvid, targetChunk)
	val := encodeVarint(make([]byte, 0, binary.MaxVarintLen64), tally)
	return bPut(txn, key, val)
}

// ReadDerivedCandidate returns the tally for one (src_tvid, target_chunkid).
// Returns (0, false, nil) when the record is absent or its value is malformed.
// CRC: crc-Store.md | R3058
func (s *Store) ReadDerivedCandidate(txn *bbolt.Tx, srcTvid, targetChunk uint64) (uint64, bool, error) {
	key := derivedRoutedKey(prefixDerivedCandidate, srcTvid, targetChunk)
	v, err := bGet(txn, key)
	if err != nil {
		if isNotFound(err) {
			return 0, false, nil
		}
		return 0, false, err
	}
	tally, n := binary.Uvarint(v)
	if n <= 0 {
		return 0, false, nil
	}
	return tally, true, nil
}

// DeleteDerivedCandidate removes one RC record. No-op safe if absent.
// CRC: crc-Store.md | R3058
func (s *Store) DeleteDerivedCandidate(txn *bbolt.Tx, srcTvid, targetChunk uint64) error {
	key := derivedRoutedKey(prefixDerivedCandidate, srcTvid, targetChunk)
	if err := bDel(txn, key); err != nil && !isNotFound(err) {
		return err
	}
	return nil
}

// ScanAllDerivedCandidates iterates every RC record in the store. Used by
// ExtMap.Rebuild to repopulate candidateSourcesByChunk on startup.
// CRC: crc-Store.md | R3064, R3065
func (s *Store) ScanAllDerivedCandidates(txn *bbolt.Tx, fn func(srcTvid, targetChunk, tally uint64) error) error {
	prefix := []byte(prefixDerivedCandidate)
	return scanPrefix(txn, prefix, func(k, v []byte) error {
		st, tc, ok := parseDerivedRoutedKey(prefixDerivedCandidate, k)
		if !ok {
			return nil
		}
		tally, n := binary.Uvarint(v)
		if n <= 0 {
			tally = 0
		}
		return fn(st, tc, tally)
	})
}

// WriteDerivedJudgment writes RJ[src_tvid][target_chunkid] = signed-varint(score)
// + 8-byte BE unix nanos (the v3 judgment codec). The score is materialized from
// the signed @count field of the @ext-judgment line; nanos records derivation time.
// CRC: crc-Store.md | R3059, R3074
func (s *Store) WriteDerivedJudgment(txn *bbolt.Tx, srcTvid, targetChunk uint64, score, nanos int64) error {
	key := derivedRoutedKey(prefixDerivedRejection, srcTvid, targetChunk)
	return bPut(txn, key, encodeJudgmentValue(score, nanos))
}

// ReadDerivedJudgment returns the signed score for one (src_tvid, target_chunkid).
// Absent gives (0, false, nil). A value that does not decode as signed-varint + 8
// bytes reads conservatively as rejected (negative score, present=true) so a
// corrupt edge never re-proposes. CRC: crc-Store.md | R3059
func (s *Store) ReadDerivedJudgment(txn *bbolt.Tx, srcTvid, targetChunk uint64) (int64, bool, error) {
	key := derivedRoutedKey(prefixDerivedRejection, srcTvid, targetChunk)
	v, err := bGet(txn, key)
	if err != nil {
		if isNotFound(err) {
			return 0, false, nil
		}
		return 0, false, err
	}
	score, _, ok := decodeJudgmentValue(v)
	if !ok {
		return -1, true, nil // corrupt edge reads as rejected (conservative)
	}
	return score, true, nil
}

// DeleteDerivedJudgment removes one RJ record. No-op safe if absent.
// CRC: crc-Store.md | R3059
func (s *Store) DeleteDerivedJudgment(txn *bbolt.Tx, srcTvid, targetChunk uint64) error {
	key := derivedRoutedKey(prefixDerivedRejection, srcTvid, targetChunk)
	if err := bDel(txn, key); err != nil && !isNotFound(err) {
		return err
	}
	return nil
}

// ScanAllDerivedJudgments iterates every RJ record in the store. Used by
// ExtMap.Rebuild to repopulate rejectByChunk on startup. Malformed values are
// skipped. CRC: crc-Store.md | R3064, R3066
func (s *Store) ScanAllDerivedJudgments(txn *bbolt.Tx, fn func(srcTvid, targetChunk uint64, score, nanos int64) error) error {
	prefix := []byte(prefixDerivedRejection)
	return scanPrefix(txn, prefix, func(k, v []byte) error {
		st, tc, ok := parseDerivedRoutedKey(prefixDerivedRejection, k)
		if !ok {
			return nil
		}
		score, nanos, ok := decodeJudgmentValue(v)
		if !ok {
			return nil
		}
		return fn(st, tc, score, nanos)
	})
}

// --- float32 ↔ bytes conversion ---

func float32ToBytes(vec []float32) []byte {
	buf := make([]byte, len(vec)*4)
	for i, f := range vec {
		binary.LittleEndian.PutUint32(buf[i*4:], math.Float32bits(f))
	}
	return buf
}

func bytesToFloat32(b []byte) []float32 {
	n := len(b) / 4
	vec := make([]float32, n)
	for i := range n {
		vec[i] = math.Float32frombits(binary.LittleEndian.Uint32(b[i*4:]))
	}
	return vec
}
