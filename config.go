package ark

// CRC: crc-Config.md | Seq: seq-config-mutate.md

import (
	"bufio"
	"bytes"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"os/user"
	"path/filepath"
	"reflect"
	"sort"
	"strings"
	"time"

	"github.com/BurntSushi/toml"
	"github.com/bmatcuk/doublestar/v4"
)

// arkSourceIncludePatterns is the include list for the hardcoded ~/.ark
// source. Whitespace-separated so new patterns can be added one per line.
// Standard top-level files (ark.toml, chimes.md, tags.md) are listed
// explicitly so ark-managed content is indexed regardless of the user's
// [[source]] configuration in ark.toml.
// CRC: crc-Config.md | R961, R962, R2393, R2811, R2856, R3278, R3714
const arkSourceIncludePatterns = `
	ark.toml
	chimes.md
	tags.md
	schedule/**/*.md
	apps/**/*.lua
	apps/**/*.js
	apps/**/*.html
	apps/**/*.css
	apps/**/*.md
	storage/**/*.md
	storage/**/*.pdf
	external/**/*.md
	skills/**/*.md
	personal-patterns/**/*.md
	errors/**/*.md
`

// Config represents the parsed ark.toml configuration.
// CRC: crc-Config.md | R624, R625
// CRC: crc-Config.md | R8
type Config struct {
	Dotfiles        bool              `toml:"dotfiles"` // R25
	CaseInsensitive bool              `toml:"case_insensitive,omitempty"`
	EmbedCmd        string            `toml:"embed_cmd,omitempty"`
	QueryCmd        string            `toml:"query_cmd,omitempty"`
	DefaultInclude  []string          `toml:"default_include"`
	DefaultExclude  []string          `toml:"default_exclude"`
	Strategies      map[string]string `toml:"strategies,omitempty"`
	Sources         []Source          `toml:"source"`
	// DisabledSources holds the `disabled = true` entries, moved out of
	// Sources at load so every reader of Sources sees only active ones; both
	// writers put them back (allSources). R3807
	DisabledSources []Source        `toml:"-"`
	Chunkers        []ChunkerConfig `toml:"chunker"`
	SessionTTL      string          `toml:"session_ttl,omitempty"` // R646: duration string, default "30s"
	// R938, R3581-R3583: nil = key absent (built-in default), pointer to an
	// empty slice = explicit []. Read through SearchExcludes / SystemExcludes.
	SearchExclude *[]string       `toml:"search_exclude,omitempty"` // the noise filter
	SystemExclude *[]string       `toml:"system_exclude,omitempty"` // the fence
	Embedding     EmbeddingConfig `toml:"embedding"`                // R2964-R2968: model, tiers, lib provisioning
	// CRC: crc-Config.md | R1919, R1920, R1938
	AboutCentroidFilter    bool    `toml:"about_centroid_filter,omitempty"`
	AboutCentroidThreshold float64 `toml:"about_centroid_threshold,omitempty"`
	AboutFilterTopK        int     `toml:"about_filter_top_k,omitempty"`
	PdfPreviewZoom         float64 `toml:"pdf_preview_zoom,omitempty"`
	// R3268: personal pattern collection directory. Empty means the
	// default, resolved by PatternsDir() — configurable so an existing
	// collection is adopted where it already lives rather than moved.
	PatternsDir string `toml:"patterns_dir,omitempty"`
	// CRC: crc-Config.md | R2125
	AutoCompact bool           `toml:"auto_compact,omitempty"`
	Schedule    ScheduleConfig `toml:"schedule"` // R853, R854
	Recall      RecallConfig   `toml:"recall"`   // R2659
	Luhmann     LuhmannConfig  `toml:"luhmann"`  // R3743
	UI          UIConfig       `toml:"ui"`       // R3947, R3948
	Errors      []string       `toml:"-"`
	dbPath      string         `toml:"-"`
	// derivedStrategies holds strategy entries a chunker registered through
	// the per-source hook at config-resolve (R3217, R3218). They live beside
	// Strategies rather than inside it because they are re-derived on every
	// startup and must not be persisted: Strategies is TOML-encoded by
	// SaveConfig (a derived entry would be written into the user's ark.toml)
	// and compared field-by-field by DiffConfig against the stored I record
	// (a derived entry would report a phantom strategies change, and an
	// index_stale error, on every boot). Matching treats the two as one map.
	// CRC: crc-Config.md | R3218
	derivedStrategies map[string]string
}

// Defaults for the [ui] table (R3947, R3948). 4214 is "4Я|<" and sits below
// both OS ephemeral ranges, so no outgoing connection is handed it.
const (
	defaultUIPort         = 4214
	defaultUIPortFallback = true
)

// UIConfig collects the [ui] table of ark.toml: the UI's HTTP port and what
// happens when it is taken. Both are pointers because `port = 0` (a random
// port) and `port_fallback = false` are real settings, distinct from absent.
// CRC: crc-Config.md | R3947, R3948
type UIConfig struct {
	Port         *int  `toml:"port,omitempty"`
	PortFallback *bool `toml:"port_fallback,omitempty"`
}

// EffectivePort returns [ui] port with its default applied.
// CRC: crc-Config.md | R3947
func (uc UIConfig) EffectivePort() int {
	if uc.Port == nil {
		return defaultUIPort
	}
	return *uc.Port
}

// EffectivePortFallback returns [ui] port_fallback with its default applied.
// CRC: crc-Config.md | R3948
func (uc UIConfig) EffectivePortFallback() bool {
	if uc.PortFallback == nil {
		return defaultUIPortFallback
	}
	return *uc.PortFallback
}

// Defaults for the managed-pty child command (R3329). The model is named
// rather than written inline at the fork because it is a spend decision: the
// orchestrator is a long-lived paid session, so which model it runs is a choice
// ark makes deliberately, and a reader asking "what does this cost" should find
// the answer in one place instead of inside an exec call.
const (
	luhmannModelFlag    = "--model"
	luhmannDefaultModel = "opus"
)

// LuhmannConfig collects the [luhmann] section of ark.toml — restart-
// policy knobs read by the Luhmann orchestrator session (a Claude Code
// session, not Go code) when it acts on managed-subagent completions,
// plus the managed-pty child command ark itself forks.
// CRC: crc-Config.md | R3743, R2798, R2799, R2800, R2801, R2862
type LuhmannConfig struct {
	// Model is the model the hosted orchestrator runs. The standing
	// fallback for an explicit launch parameter, which overrides it for
	// one launch without writing config. Ignored when Command is set.
	// A plain string, not a pointer like the counters below: "" is not a
	// valid model, so it already means "unset" and needs no sentinel.
	// R3329
	Model string `toml:"model,omitempty"`

	// Command replaces the pty child's whole argv when set, bypassing
	// Model. The escape hatch for putting a throwaway stand-in in the
	// pty to exercise the fan-out without spending on a real session.
	// R3330
	Command []string `toml:"command,omitempty"`

	// ContextLimit is the token ceiling the orchestrator passes to
	// each spawned subagent. Used by the subagent's self-recycle
	// check via `ark connections recall context --limit`. R3743
	ContextLimit *int `toml:"context_limit,omitempty"`

	// CrashPauseAfter is the consecutive-crash count at which the
	// supervisor stops respawning and writes a `pause` record to
	// luhmann.jsonl. R2798
	CrashPauseAfter *int `toml:"crash_pause_after,omitempty"`

	// QuitEarlyPauseAfter is the consecutive-quit-early count at
	// which the supervisor stops respawning and writes a storm
	// `pause` record (reason quit-early-storm). Parallel to
	// CrashPauseAfter but on the independent quit_early counter. R2862
	QuitEarlyPauseAfter *int `toml:"quit_early_pause_after,omitempty"`

	// BackoffSeconds is the schedule of seconds to wait between
	// successive crash respawns. Final value reused for further
	// attempts up to CrashPauseAfter. R2799
	BackoffSeconds []int `toml:"backoff_seconds,omitempty"`

	// Classes is the per-class enable map; key is the class name
	// (e.g. "recall"), value carries the enable flag and any
	// future per-class knobs. R2800
	Classes map[string]LuhmannClass `toml:"class,omitempty"`
}

// LuhmannClass is per-managed-subagent-class configuration.
// CRC: crc-Config.md | R2800, R3017, R3018
type LuhmannClass struct {
	// Enabled declares whether the orchestrator should host this
	// class. Setting to false disables it without removing
	// supervisor state from luhmann.jsonl. Default true.
	Enabled *bool `toml:"enabled,omitempty"`

	// PoolMax is the maximum concurrent pool secretaries the
	// orchestrator stands up for a pooled class (the CLI-bloodhound
	// pool) on stand-up directives. Default 3. R3017
	PoolMax *int `toml:"pool_max,omitempty"`

	// CooldownSeconds is how long a pooled-class secretary that has
	// returned to idle stays warm before it is eligible for a stop-one
	// directive (damps spawn/stop churn). Default 600. R3018
	CooldownSeconds *int `toml:"cooldown_seconds,omitempty"`

	// RequestTTLSeconds is the reap TTL for a stranded CLI-bloodhound
	// request: the watcher drops a request older than this (a client that
	// hit --timeout and exited). Read by the watcher, not Luhmann. Default
	// 900 — generously longer than a typical --timeout so a live client is
	// never reaped. R3041
	RequestTTLSeconds *int `toml:"request_ttl_seconds,omitempty"`
}

// EffectiveChildArgv resolves the managed-pty child's argv. This is the one
// place the resolution rule lives, so the pty host asks for an argv rather than
// composing one and never grows a dependency on ark.toml.
//
// Three levels (R3329): the explicit launch parameter wins, then [luhmann]
// model, then the compiled-in default. They exist because the callers differ —
// a UI chooser picks per launch, a standing preference belongs in ark.toml, and
// a fresh install has neither.
//
// A non-empty Command short-circuits all of it and is returned verbatim
// (R3330), since an override supplies its own flags and the model chain has
// nowhere to apply. Asking for both is an error rather than a silent preference
// (R3331): honoring one and discarding the other reports nothing at all, which
// is the failure mode that costs the most to find.
//
// Without an override the executable comes from locate, called here and only
// here, so an override never pays for a search and the search is never written
// back to config: it runs at every launch because the CLI updates itself and an
// update can move it (R3845). A locate error fails the resolution, and so the
// launch, before anything is forked (R3848).
// CRC: crc-Config.md | R3329, R3330, R3331, R3845, R3848
func (lc LuhmannConfig) EffectiveChildArgv(model string, locate func() (string, error)) ([]string, error) {
	if len(lc.Command) > 0 {
		if model != "" {
			return nil, fmt.Errorf("model %q conflicts with the [luhmann] command override %v: the override supplies its own arguments, so only one of the two can be honored", model, lc.Command)
		}
		// Copy: the caller must not be able to mutate the loaded config.
		return append([]string(nil), lc.Command...), nil
	}
	if model == "" {
		model = lc.Model
	}
	if model == "" {
		model = luhmannDefaultModel
	}
	exe, err := locate()
	if err != nil {
		return nil, err
	}
	return []string{exe, luhmannModelFlag, model}, nil
}

// defaultContextLimit keeps a Haiku 5.5 secretary's prompt, cache reads
// included, under the 100,000-token price step with room for one job to grow
// past it, since the self-recycle check runs only between jobs. R3743
const defaultContextLimit = 80000

// EffectiveContextLimit returns ContextLimit with the default applied.
// CRC: crc-Config.md | R3743
func (lc LuhmannConfig) EffectiveContextLimit() int {
	if lc.ContextLimit == nil {
		return defaultContextLimit
	}
	return *lc.ContextLimit
}

// EffectiveCrashPauseAfter returns CrashPauseAfter with default.
// CRC: crc-Config.md | R2798
func (lc LuhmannConfig) EffectiveCrashPauseAfter() int {
	if lc.CrashPauseAfter == nil {
		return 3
	}
	return *lc.CrashPauseAfter
}

// EffectiveQuitEarlyPauseAfter returns QuitEarlyPauseAfter with default.
// CRC: crc-Config.md | R2862
func (lc LuhmannConfig) EffectiveQuitEarlyPauseAfter() int {
	if lc.QuitEarlyPauseAfter == nil {
		return 3
	}
	return *lc.QuitEarlyPauseAfter
}

// EffectiveBackoffSeconds returns BackoffSeconds with default applied.
// CRC: crc-Config.md | R2799
func (lc LuhmannConfig) EffectiveBackoffSeconds() []int {
	if len(lc.BackoffSeconds) == 0 {
		return []int{1, 5, 30}
	}
	return lc.BackoffSeconds
}

// ClassEnabled returns true when the named class is enabled (default
// true when no entry exists).
// CRC: crc-Config.md | R2800
func (lc LuhmannConfig) ClassEnabled(name string) bool {
	c, ok := lc.Classes[name]
	if !ok || c.Enabled == nil {
		return true
	}
	return *c.Enabled
}

// EffectivePoolMax returns the named class's pool_max with default 3. R3017
// CRC: crc-Config.md | R3017
func (lc LuhmannConfig) EffectivePoolMax(name string) int {
	if c, ok := lc.Classes[name]; ok && c.PoolMax != nil {
		return *c.PoolMax
	}
	return 3
}

// EffectiveCooldownSeconds returns the named class's cooldown_seconds with
// default 600 (warm enough for interactive-burst reuse). R3018
// CRC: crc-Config.md | R3018
func (lc LuhmannConfig) EffectiveCooldownSeconds(name string) int {
	if c, ok := lc.Classes[name]; ok && c.CooldownSeconds != nil {
		return *c.CooldownSeconds
	}
	return 600
}

// EffectiveRequestTTLSeconds returns the named class's request_ttl_seconds with
// default 900 — the watcher's reap TTL for a stranded CLI-bloodhound request.
// CRC: crc-Config.md | R3041
func (lc LuhmannConfig) EffectiveRequestTTLSeconds(name string) int {
	if c, ok := lc.Classes[name]; ok && c.RequestTTLSeconds != nil {
		return *c.RequestTTLSeconds
	}
	return 900
}

// RecallConfig collects the [recall] section of ark.toml.
// CRC: crc-Config.md | R2659, R2687, R2688, R2689, R2690, R2692, R2693, R2767, R2768
type RecallConfig struct {
	// DiscussedTTL is the lifetime of an RD record before lazy
	// expiry takes effect. Empty/missing falls back to 24h;
	// `"0"` disables expiry (records never expire on read).
	// An unparseable value falls back to 24h with a warning at
	// server startup. R2659, R2663
	DiscussedTTL string `toml:"discussed_ttl,omitempty"`

	// Enabled is the master switch for the simple-recall watcher.
	// Default false (opt-in for v1). R2688
	Enabled bool `toml:"enabled,omitempty"`

	// Propose passes `propose = true` through to the recall
	// substrate on each watcher fire. Default true. R2689
	Propose *bool `toml:"propose,omitempty"`

	// MinSimilarity is the per-section similarity gate: sections
	// whose top recalled chunk scores below this are dropped from
	// the DM. Default 0.65. R2690, R2739
	MinSimilarity *float64 `toml:"min_similarity,omitempty"`

	// MinProposeSimilarity is the chunk-EC ↔ tag-ED cosine floor
	// for derived-tag proposals. Candidates scoring below this are
	// dropped before the top-K cut in selectCandidates and never
	// written as RC records. Default 0.70. R2742
	MinProposeSimilarity *float64 `toml:"min_propose_similarity,omitempty"`

	// ActivationDelay is the seconds the watcher waits after a
	// `turn_duration` record before firing the recall pass. A
	// user record arriving inside this window cancels the firing
	// entirely. Default 15. R2728
	ActivationDelay *int `toml:"activation_delay,omitempty"`

	// ChunksPerDM caps the recalled chunks per section in the DM
	// body. Default 5. R2692
	ChunksPerDM *int `toml:"chunks_per_dm,omitempty"`

	// Sources is an optional whitelist of source root directories
	// (matching Source.Dir in ark.toml). When non-empty, only
	// sources whose root is in this list (and whose strategy is
	// chat-jsonl) qualify. Empty = all chat-jsonl sources qualify.
	// R2693
	Sources []string `toml:"sources,omitempty"`

	// RejectProposeCeiling is the RJ-counter threshold above which
	// the propose pass suppresses a (chunk, tag) pair. `0` (unset)
	// means infinite — any RJ existence suppresses, preserving v1
	// behavior. R2767
	RejectProposeCeiling *int `toml:"reject_propose_ceiling,omitempty"`

	// RejectMentionCeiling is the RJ-counter threshold above which
	// the assistant suppresses the (chunk, tag) pair from any
	// user-facing mention. `0` (unset) means infinite. R2768
	RejectMentionCeiling *int `toml:"reject_mention_ceiling,omitempty"`

	// SurfaceCooldown is the window within which a previously-surfaced
	// (session, chunk) is suppressed by the secretary's deterministic
	// floor; it doubles as the RM record's lazy-expiry TTL. Go duration
	// string; default "24h". R2886
	SurfaceCooldown string `toml:"surface_cooldown,omitempty"`

	// ContextTurns is how many trailing conversation turns
	// `recall next --session` injects into the curation doc so the
	// secretary judges with the live conversation. Default 3. R2892
	ContextTurns *int `toml:"context_turns,omitempty"`

	// PerCellCount is the number of chunks allocated per cell in the
	// recall 2×2 (source × axis) grid; the per-call target is 4×this.
	// Default 3. R2907, R2912
	PerCellCount *int `toml:"per_cell_count,omitempty"`

	// ChatFunnelGate caps how many conversation sub-chunks survive the
	// trigram pre-filter and get embedded per recall fire — the chat
	// funnel's cost bound (SIGNAL Q2.3). Default 8. R2910, R2912
	ChatFunnelGate *int `toml:"chat_funnel_gate,omitempty"`
}

// EffectivePropose returns Propose with the default applied.
// CRC: crc-Config.md | R2689
func (rc RecallConfig) EffectivePropose() bool {
	if rc.Propose == nil {
		return true
	}
	return *rc.Propose
}

// EffectiveMinSimilarity returns MinSimilarity with the default applied.
// CRC: crc-Config.md | R2690
func (rc RecallConfig) EffectiveMinSimilarity() float64 {
	if rc.MinSimilarity == nil {
		return 0.65
	}
	return *rc.MinSimilarity
}

// EffectiveMinProposeSimilarity returns MinProposeSimilarity with the
// default applied.
// CRC: crc-Config.md | R2742
func (rc RecallConfig) EffectiveMinProposeSimilarity() float64 {
	if rc.MinProposeSimilarity == nil {
		return 0.70
	}
	return *rc.MinProposeSimilarity
}

// EffectivePerCellCount returns PerCellCount with the default applied.
// CRC: crc-Config.md | R2907, R2912
func (rc RecallConfig) EffectivePerCellCount() int {
	if rc.PerCellCount == nil {
		return 3
	}
	return *rc.PerCellCount
}

// EffectiveChatFunnelGate returns ChatFunnelGate with the default applied.
// CRC: crc-Config.md | R2910, R2912
func (rc RecallConfig) EffectiveChatFunnelGate() int {
	if rc.ChatFunnelGate == nil {
		return 8
	}
	return *rc.ChatFunnelGate
}

// EffectiveActivationDelay returns ActivationDelay with the default applied.
// CRC: crc-Config.md | R2728
func (rc RecallConfig) EffectiveActivationDelay() int {
	if rc.ActivationDelay == nil {
		return 15
	}
	return *rc.ActivationDelay
}

// EffectiveChunksPerDM returns ChunksPerDM with the default applied.
// CRC: crc-Config.md | R2692
func (rc RecallConfig) EffectiveChunksPerDM() int {
	if rc.ChunksPerDM == nil {
		return 5
	}
	return *rc.ChunksPerDM
}

// EffectiveRejectProposeCeiling returns RejectProposeCeiling with
// the default applied. `0` (unset) means infinite — suppression is
// existence-driven, preserving v1 behavior.
// CRC: crc-Config.md | R2767
func (rc RecallConfig) EffectiveRejectProposeCeiling() int {
	if rc.RejectProposeCeiling == nil {
		return 0
	}
	return *rc.RejectProposeCeiling
}

// EffectiveRejectMentionCeiling returns RejectMentionCeiling with
// the default applied. `0` (unset) means infinite.
// CRC: crc-Config.md | R2768
func (rc RecallConfig) EffectiveRejectMentionCeiling() int {
	if rc.RejectMentionCeiling == nil {
		return 0
	}
	return *rc.RejectMentionCeiling
}

// SurfaceCooldownDuration parses [recall].surface_cooldown and returns
// the effective window. Empty/unparseable -> 24h. wasParseError is true
// when the value was set but couldn't be parsed.
// CRC: crc-Config.md | R2886
func (rc RecallConfig) SurfaceCooldownDuration() (window time.Duration, wasParseError bool) {
	const fallback = 24 * time.Hour
	if rc.SurfaceCooldown == "" {
		return fallback, false
	}
	d, err := time.ParseDuration(rc.SurfaceCooldown)
	if err != nil {
		return fallback, true
	}
	return d, false
}

// EffectiveContextTurns returns ContextTurns with the default (3)
// applied.
// CRC: crc-Config.md | R2892
func (rc RecallConfig) EffectiveContextTurns() int {
	if rc.ContextTurns == nil {
		return 3
	}
	if *rc.ContextTurns < 0 {
		return 0
	}
	return *rc.ContextTurns
}

// DiscussedTTLDuration parses the [recall].discussed_ttl field and
// returns the effective TTL. Empty/unparseable → 24h. `"0"` returns
// 0, signaling "never expire" to Store.ListDiscussed / PruneDiscussed.
// `wasParseError` is true when the value was set but couldn't be
// parsed — callers can log a warning at startup.
// CRC: crc-Config.md | R2659, R2663
func (rc RecallConfig) DiscussedTTLDuration() (ttl time.Duration, wasParseError bool) {
	const fallback = 24 * time.Hour
	if rc.DiscussedTTL == "" {
		return fallback, false
	}
	d, err := time.ParseDuration(rc.DiscussedTTL)
	if err != nil {
		return fallback, true
	}
	return d, false
}

// ScheduleConfig is the top-level [schedule] section of ark.toml. Tag
// declarations live in per-tag [schedule.tag.X] blocks; the mere
// presence of a block declares X as a schedule tag (R2830, R2833).
// Legacy `tags = [...]` / `[schedule.defaults]` / `lifecycle_include` /
// `lifecycle_exclude` are not parsed (R2832 — T108-T125 retired).
// CRC: crc-Config.md | R2830, R2832
type ScheduleConfig struct {
	FilterFiles  []string                     `toml:"filter_files,omitempty"`  // R953
	ExcludeFiles []string                     `toml:"exclude_files,omitempty"` // R954
	Tag          map[string]ScheduleTagConfig `toml:"tag,omitempty"`           // per-tag blocks (R2830)
}

// ScheduleTagConfig is one [schedule.tag.X] block. The block's
// presence declares X as a schedule tag; all fields are optional and
// take per-tag defaults when unset.
// CRC: crc-Config.md | R2830, R2831
type ScheduleTagConfig struct {
	Lifecycle       string   `toml:"lifecycle,omitempty"`        // R2822: "disk" (default), "tmp", or "none"
	LogCap          *int     `toml:"log_cap,omitempty"`          // R2827: fired-entry cap; default 1000
	DefaultDuration string   `toml:"default_duration,omitempty"` // R2831: replaces [schedule.defaults]
	FilterFiles     []string `toml:"filter_files,omitempty"`     // R2831: per-tag filter override
	ExcludeFiles    []string `toml:"exclude_files,omitempty"`    // R2831: per-tag exclude override
	Suppress        bool     `toml:"suppress,omitempty"`         // R2835: stop arming without dropping declaration
}

// Lifecycle constants.
// CRC: crc-Config.md | R2822
const (
	LifecycleDisk = "disk"
	LifecycleTmp  = "tmp"
	LifecycleNone = "none"
)

// defaultLogCap is the per-tag fired-entry cap applied when a
// [schedule.tag.X] block omits log_cap.
// CRC: crc-Config.md | R2827
const defaultLogCap = 1000

// defaultChimeTags is the canonical list of standard chime cadences
// (R2778, R2779). Mirrors the cadences declared in chimes.md.
// CRC: crc-Config.md | R2834
var defaultChimeTags = []string{
	"chime-1m", "chime-5m", "chime-15m", "chime-30m", "chime-45m", "chime-60m",
}

// EmbeddingConfig collects the [embedding] section of ark.toml — the GGUF
// model, the adaptive tiers, and the runtime-provisioned llama.cpp shared
// libraries the yzma engine dlopens.
// CRC: crc-Config.md, crc-LlamaLibs.md | R2964, R2965, R2966, R3487, R2968
type EmbeddingConfig struct {
	// Model is the GGUF embedding model filename under the ark dir, used
	// for chunk, tag, and query embeddings. Empty disables vector-EC.
	// Renamed from the top-level tag_model. R2964
	Model string `toml:"model,omitempty"`

	// Tiers configures the adaptive embedding tiers; each entry's ctx
	// maps to the context NCtx and parallel to NSeqMax. Renamed from the
	// top-level embed_tiers. R2965
	Tiers []EmbedTier `toml:"tiers,omitempty"`

	// LibDir holds the llama.cpp shared libs the engine dlopens at
	// startup. Empty resolves to <ark-dir>/lib, beside the LMDB env. R2966
	LibDir string `toml:"lib_dir,omitempty"`

	// Backend selects the llama.cpp build: auto|cpu|vulkan|cuda|metal|
	// rocm. auto detects the platform GPU. R3487
	Backend string `toml:"backend,omitempty"`

	// LlamaVersion pins the llama.cpp release build to provision, within
	// yzma's tested range, keeping release builds reproducible. R2968
	LlamaVersion string `toml:"llama_version,omitempty"`

	// ModelURL is the download URL for Model, so setup/update can fetch
	// the GGUF when it is absent. Model-neutral: whatever model the config
	// names is fetched from here. R3480
	ModelURL string `toml:"model_url,omitempty"`

	// ModelSHA256 is the pinned SHA-256 of Model, verified after download.
	// R3480
	ModelSHA256 string `toml:"model_sha256,omitempty"`
}

// ResolveLibDir returns the configured lib_dir or the default <dbPath>/lib,
// with leading ~ expanded. R2966
func (e EmbeddingConfig) ResolveLibDir(dbPath string) string {
	if e.LibDir != "" {
		return ExpandTilde(e.LibDir)
	}
	return filepath.Join(dbPath, "lib")
}

// EmbedTier defines a context/parallel pair for chunk embedding.
// CRC: crc-Config.md | R1588, R1589
type EmbedTier struct {
	Ctx      int `toml:"ctx"`
	Parallel int `toml:"parallel"`
}

// ByteLimit returns the max chunk byte size this tier can handle.
// ~3 bytes/token for BERT WordPiece. R1589
func (t EmbedTier) ByteLimit() int {
	return (t.Ctx / t.Parallel) * 3
}

// DefaultEmbedTiers returns the default tiers tuned for Steam Deck Vulkan GPU. R1591
func DefaultEmbedTiers() []EmbedTier {
	return []EmbedTier{
		{Ctx: 1024, Parallel: 32},
		{Ctx: 2048, Parallel: 16},
		{Ctx: 2048, Parallel: 8},
		{Ctx: 16384, Parallel: 12},
		{Ctx: 16384, Parallel: 8},
	}
}

// ChunkerConfig defines a language chunker from [[chunker]] in ark.toml.
// Easy form (bracket/indent): flat string pairs for strings/brackets.
// Full form (bracket-full/indent-full): inline table structs.
// CRC: crc-Config.md | R624, R625
type ChunkerConfig struct {
	Name          string     `toml:"name"`
	Type          string     `toml:"type"` // bracket, bracket-full, indent, indent-full
	TabWidth      int        `toml:"tab_width,omitempty"`
	LineComments  []string   `toml:"line_comments"`
	BlockComments [][]string `toml:"block_comments"`

	// Easy form fields (bracket/indent)
	Strings  [][]string `toml:"strings"`
	Brackets [][]string `toml:"brackets"`

	// Full form fields (bracket-full/indent-full)
	StringDefs  []StringDefConfig  `toml:"string_defs"`
	BracketDefs []BracketDefConfig `toml:"bracket_defs"`
}

// StringDefConfig is the full-form string delimiter config.
type StringDefConfig struct {
	Open   string `toml:"open"`
	Close  string `toml:"close"`
	Escape string `toml:"escape"`
}

// BracketDefConfig is the full-form bracket group config.
// CRC: crc-Config.md | R2148, R2149, R2150
type BracketDefConfig struct {
	Open       []string `toml:"open"`
	Separators []string `toml:"separators"`
	Close      []string `toml:"close"`
	Escape     string   `toml:"escape,omitempty"`
	// AllowedInner: nil = code mode (default); non-nil (even empty)
	// = scan-restricted, mirroring microfts2.BracketGroup semantics.
	AllowedInner  *[]string `toml:"allowed_inner,omitempty"`
	AllowedParent []string  `toml:"allowed_parent,omitempty"`
}

// Clone returns a deep copy of c: no slice, map or pointer is shared with c
// at any depth. A published Config is never written; every change is made to
// a Clone and installed whole (DB.MutateConfig), so a goroutine holding the
// old one, such as the off-actor reconcile walk, keeps a consistent view.
// The struct is copied by value, then every reference reachable through an
// exported field by reflection, so a field added later is covered without
// touching this; the one unexported reference is cloned by hand.
// TestConfigCloneSharesNothing is the guard.
// CRC: crc-Config.md | R3673, R3674
func (c *Config) Clone() *Config {
	cp := *c
	deepCopyFields(reflect.ValueOf(&cp).Elem())
	cp.derivedStrategies = maps.Clone(c.derivedStrategies)
	return &cp
}

// deepCopyFields replaces every settable field of the addressable struct v
// with a deep copy of itself. Unexported fields are not settable and keep the
// value-copy their struct already made.
func deepCopyFields(v reflect.Value) {
	for i := 0; i < v.NumField(); i++ {
		if f := v.Field(i); f.CanSet() {
			f.Set(deepCopy(f))
		}
	}
}

// deepCopy returns a copy of v that shares no slice, map or pointer with it.
// Scalars are returned as they are; nil stays nil.
func deepCopy(v reflect.Value) reflect.Value {
	switch v.Kind() {
	case reflect.Pointer:
		if v.IsNil() {
			return v
		}
		p := reflect.New(v.Type().Elem())
		p.Elem().Set(deepCopy(v.Elem()))
		return p
	case reflect.Slice:
		if v.IsNil() {
			return v
		}
		s := reflect.MakeSlice(v.Type(), v.Len(), v.Len())
		for i := 0; i < v.Len(); i++ {
			s.Index(i).Set(deepCopy(v.Index(i)))
		}
		return s
	case reflect.Map:
		if v.IsNil() {
			return v
		}
		m := reflect.MakeMapWithSize(v.Type(), v.Len())
		for it := v.MapRange(); it.Next(); {
			m.SetMapIndex(deepCopy(it.Key()), deepCopy(it.Value()))
		}
		return m
	case reflect.Struct:
		s := reflect.New(v.Type()).Elem()
		s.Set(v)
		deepCopyFields(s)
		return s
	}
	return v
}

// Source is a directory entry in the configuration.
// CRC: crc-Config.md | R27
type Source struct {
	Dir        string            `toml:"dir"`
	Strategies map[string]string `toml:"strategies,omitempty"` // R14
	Include    PatternSpec       `toml:"include,omitempty"`
	Exclude    PatternSpec       `toml:"exclude,omitempty"`
	FromGlob   string            `toml:"from_glob,omitempty"`
	Disabled   bool              `toml:"disabled,omitempty"` // R3807: entry kept, source off
	// ExtMirror, when set, redirects this source's @ext mirror tree from
	// ~/.ark/external/<slug>/ into <Dir>/<ExtMirror>/ so routings travel
	// with the source. Relative to Dir. R3171
	ExtMirror string `toml:"ext_mirror,omitempty"`
	// LogsFor names the source whose work this one records, pairing a chat
	// source with the project it logs. Declared, never derived: the lookup
	// path resolves it by name only, so no vendor's directory-naming scheme
	// enters the query. R3288, R3289
	LogsFor string `toml:"logs_for,omitempty"`

	// builtin marks an entry EnsureArkSource or EnsureLuhmannSource added in
	// memory, which a save leaves out (R3831). Unexported, so TOML never sees it.
	builtin bool
}

// PatternSpec is a per-source include or exclude pattern list.
// Two TOML forms are accepted (mutually exclusive within one source):
//
//	include = ["*.md"]              -- replace form (Replace)
//	include.add = ["*.lua"]         -- extend form (Add)
//
// Replace substitutes the default entirely; extend appends to the
// default. Both empty means inherit the default.
//
// CRC: crc-Config.md | R2143, R2144, R2146
type PatternSpec struct {
	Replace []string
	Add     []string
}

// IsZero reports whether the PatternSpec carries no patterns
// (used for omitempty).
func (p PatternSpec) IsZero() bool {
	return len(p.Replace) == 0 && len(p.Add) == 0
}

// UnmarshalTOML decodes either the array form (`= [...]`) into
// Replace or the table form (`{ add = [...] }`) into Add. R2146.
func (p *PatternSpec) UnmarshalTOML(data interface{}) error {
	switch v := data.(type) {
	case []interface{}:
		p.Replace = stringSliceFromTOML(v)
		return nil
	case map[string]interface{}:
		addRaw, ok := v["add"]
		if !ok {
			return fmt.Errorf("pattern table must have key `add`")
		}
		addList, ok := addRaw.([]interface{})
		if !ok {
			return fmt.Errorf("`add` must be an array of strings")
		}
		p.Add = stringSliceFromTOML(addList)
		return nil
	case nil:
		return nil
	default:
		// R3678: say which forms are accepted, not only what arrived. A
		// string is not coerced: replace and add mean different things.
		return fmt.Errorf("a pattern list must be an array, %s, or an add table, %s; got a %T",
			`include = ["**"]`, `include.add = ["**"]`, data)
	}
}

// MarshalTOML emits the array form when Replace is set, the inline-
// table form `{ add = [...] }` when Add is set, otherwise an empty
// representation that is omitted by omitempty.
func (p PatternSpec) MarshalTOML() ([]byte, error) {
	if len(p.Replace) > 0 {
		return tomlEncodeStrings(p.Replace), nil
	}
	if len(p.Add) > 0 {
		buf := []byte("{add = ")
		buf = append(buf, tomlEncodeStrings(p.Add)...)
		buf = append(buf, '}')
		return buf, nil
	}
	return []byte("[]"), nil
}

// stringSliceFromTOML asserts each element of a TOML-decoded
// []interface{} as a string.
func stringSliceFromTOML(v []interface{}) []string {
	out := make([]string, 0, len(v))
	for _, x := range v {
		if s, ok := x.(string); ok {
			out = append(out, s)
		}
	}
	return out
}

// tomlEncodeStrings emits a TOML inline string array.
func tomlEncodeStrings(s []string) []byte {
	buf := []byte{'['}
	for i, x := range s {
		if i > 0 {
			buf = append(buf, ',', ' ')
		}
		buf = append(buf, '"')
		// Minimal TOML escape — backslash and double-quote.
		for j := 0; j < len(x); j++ {
			c := x[j]
			if c == '\\' || c == '"' {
				buf = append(buf, '\\')
			}
			buf = append(buf, c)
		}
		buf = append(buf, '"')
	}
	buf = append(buf, ']')
	return buf
}

// LoadConfig reads and validates an ark.toml file.
// CRC: crc-Config.md | R23 — config is TOML, named ark.toml
func LoadConfig(path string) (*Config, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("read config: %w", err)
	}
	return parseConfigData(data, filepath.Dir(path))
}

// parseConfigData is LoadConfig after the read: decode, defaults, path
// normalization. dir is the file's directory. A save's check reads through it
// too, so a save is compared the way the next load will see it (R3832).
// CRC: crc-Config.md | R23
func parseConfigData(data []byte, dir string) (*Config, error) {
	var cfg Config
	if err := toml.Unmarshal(data, &cfg); err != nil {
		return nil, fmt.Errorf("parse config: %w", err)
	}
	// The config lives at <db>/ark.toml by construction (DB.ConfigPath), so
	// the file's directory *is* the db path. Setting it here rather than only
	// at DB.Open is what lets a server-less command resolve db-relative
	// defaults — PatternsRoot's, in particular (R3268). DB.Open re-assigns the
	// same value. Side effect, deliberate: RemoveSource's ark-directory guard
	// (R340) now also fires on the cold-start CLI path, where a nil dbPath
	// previously disabled it.
	cfg.dbPath = dir
	cfg.validate()
	cfg.initEmbedTiers() // R1590, R1591
	if cfg.AboutCentroidThreshold == 0 {
		cfg.AboutCentroidThreshold = 0.3 // R1920
	}
	if cfg.AboutFilterTopK == 0 {
		cfg.AboutFilterTopK = 200 // R1938
	}
	// R950, R951: expand tilde in all path fields at load time
	cfg.DefaultInclude = ExpandTildeSlice(cfg.DefaultInclude)
	cfg.DefaultExclude = ExpandTildeSlice(cfg.DefaultExclude)
	cfg.SearchExclude = expandTildeList(cfg.SearchExclude) // R943: carried through LoadConfig (startup + reload)
	cfg.SystemExclude = expandTildeList(cfg.SystemExclude) // R3589
	cfg.PatternsDir = ExpandTilde(cfg.PatternsDir)         // R3268: adopt-in-place paths are typed as ~/...
	cfg.Schedule.FilterFiles = ExpandTildeSlice(cfg.Schedule.FilterFiles)
	cfg.Schedule.ExcludeFiles = ExpandTildeSlice(cfg.Schedule.ExcludeFiles)
	for k, tc := range cfg.Schedule.Tag {
		tc.FilterFiles = ExpandTildeSlice(tc.FilterFiles)
		tc.ExcludeFiles = ExpandTildeSlice(tc.ExcludeFiles)
		cfg.Schedule.Tag[k] = tc
	}
	for i := range cfg.Sources {
		cfg.Sources[i].Dir = DiskSpelling(ExpandTilde(cfg.Sources[i].Dir)) // R3628
		cfg.Sources[i].Include.Replace = ExpandTildeSlice(cfg.Sources[i].Include.Replace)
		cfg.Sources[i].Include.Add = ExpandTildeSlice(cfg.Sources[i].Include.Add)
		cfg.Sources[i].Exclude.Replace = ExpandTildeSlice(cfg.Sources[i].Exclude.Replace)
		cfg.Sources[i].Exclude.Add = ExpandTildeSlice(cfg.Sources[i].Exclude.Add)
	}
	cfg.splitDisabledSources() // R3807
	cfg.EnsureDefaultScheduleTags()
	return &cfg, nil
}

// splitDisabledSources moves every disabled entry from Sources to
// DisabledSources, so nothing that reads Sources (scan, watch, reconcile,
// classification) sees it.
// CRC: crc-Config.md | R3807
func (c *Config) splitDisabledSources() {
	active := c.Sources[:0:0]
	for _, src := range c.Sources {
		if src.Disabled {
			c.DisabledSources = append(c.DisabledSources, src)
		} else {
			active = append(active, src)
		}
	}
	c.Sources = active
}

// allSources is every configured entry, active then disabled: what the two
// config writers write. R3807
func (c *Config) allSources() []Source {
	if len(c.DisabledSources) == 0 {
		return c.Sources
	}
	all := make([]Source, 0, len(c.Sources)+len(c.DisabledSources))
	return append(append(all, c.Sources...), c.DisabledSources...)
}

// disabledIndex returns the position of dir in DisabledSources, or -1.
func (c *Config) disabledIndex(dir string) int {
	for i := range c.DisabledSources {
		if c.DisabledSources[i].Dir == dir {
			return i
		}
	}
	return -1
}

// DisableSource switches a source off and keeps its entry: it moves to
// DisabledSources with Disabled set, and the next reconcile sweeps its files.
// Refused for the hardcoded ark source, a glob, or a glob-managed source.
// CRC: crc-Config.md | R3808
func (c *Config) DisableSource(dir string) error {
	dir = ExpandTilde(dir)
	if c.dbPath != "" && dir == c.dbPath {
		return fmt.Errorf("cannot disable %s — hardcoded source", dir)
	}
	if IsGlob(dir) {
		return fmt.Errorf("cannot disable glob source %q — change the glob instead", dir)
	}
	if c.disabledIndex(dir) >= 0 {
		return fmt.Errorf("source %q is already disabled", dir)
	}
	for i, src := range c.Sources {
		if src.Dir != dir {
			continue
		}
		if src.FromGlob != "" {
			return fmt.Errorf("source %q is managed by glob %q — change the glob instead", dir, src.FromGlob)
		}
		src.Disabled = true
		c.Sources = append(c.Sources[:i:i], c.Sources[i+1:]...)
		c.DisabledSources = append(c.DisabledSources, src)
		c.validate()
		return nil
	}
	return fmt.Errorf("source %q not found", dir)
}

// EnableSource switches a disabled source back on; the next reconcile
// re-indexes it.
// CRC: crc-Config.md | R3808
func (c *Config) EnableSource(dir string) error {
	dir = ExpandTilde(dir)
	i := c.disabledIndex(dir)
	if i < 0 {
		return fmt.Errorf("source %q is not disabled", dir)
	}
	src := c.DisabledSources[i]
	src.Disabled = false
	c.DisabledSources = append(c.DisabledSources[:i:i], c.DisabledSources[i+1:]...)
	c.Sources = append(c.Sources, src)
	c.validate()
	return nil
}

// EnsureDefaultScheduleTags injects synthetic [schedule.tag.X] blocks
// for the six standard chime cadences (defaultChimeTags) if the user
// hasn't already declared them in ark.toml. The synthetic blocks
// default to lifecycle="none" (no audit) and no default_duration —
// chimes are heartbeats, not events; ack tracking and audit history
// would just be noise. User can override by adding an explicit block
// to ark.toml (e.g. `[schedule.tag.chime-1m] lifecycle = "disk"` to
// turn on audit). Mirrors EnsureArkSource — ark adds defaults that
// the user can override.
// CRC: crc-Config.md | R2822, R2825, R2834
func (c *Config) EnsureDefaultScheduleTags() {
	if c.Schedule.Tag == nil {
		c.Schedule.Tag = make(map[string]ScheduleTagConfig)
	}
	for _, name := range defaultChimeTags {
		if _, ok := c.Schedule.Tag[name]; ok {
			continue
		}
		c.Schedule.Tag[name] = ScheduleTagConfig{Lifecycle: LifecycleNone}
	}
}

// CRC: crc-DB.md | R383
// WriteDefaultConfig writes an initial ark.toml with default excludes.
// WriteDefaultConfig writes the initial ark.toml.
// If configSeed is non-nil, uses that (from install/ark.toml bundle).
// Otherwise falls back to a minimal built-in default.
// CRC: crc-Config.md | R631, R632, R633, R2781, R2834
// CRC: crc-Config.md | R22, R3676
func WriteDefaultConfig(path string, configSeed []byte) error {
	if len(configSeed) > 0 {
		return os.WriteFile(path, configSeed, 0644)
	}
	const defaultConfig = `# Ark configuration
dotfiles = true
case_insensitive = true

# Default patterns — apply to any source that doesn't override
default_include = []
default_exclude = [".git/", ".env", "node_modules/", "__pycache__/", ".DS_Store", "*~", "*.un~", "*.swp", "#*#", ".#*"]

# Strategy mapping — glob pattern to chunking strategy
[strategies]
"*.md" = "markdown"
"*.jsonl" = "chat-jsonl"

# Schedule tags — declared via [schedule.tag.X] blocks; presence
# of a block declares X as a schedule tag (R2830). The six standard
# chime cadences (chime-1m through chime-60m) are auto-declared by
# EnsureDefaultScheduleTags with lifecycle="none" (no audit); add an
# explicit block here to override — e.g. lifecycle="disk" to enable
# fire-history audit, or suppress=true to stop a chime from firing.
[schedule]
`
	return os.WriteFile(path, []byte(defaultConfig), 0644)
}

// EnsureArkSource adds the database directory as an in-memory source
// if not already present. This source is hardcoded — it does not appear
// in ark.toml and cannot be removed. Scoped to content directories only.
// CRC: crc-Config.md | R338, R339, R341, R961, R962
func (c *Config) EnsureArkSource() {
	if c.dbPath == "" {
		return
	}
	for _, src := range c.Sources {
		if src.Dir == c.dbPath {
			return
		}
	}
	c.Sources = append(c.Sources, Source{
		Dir:     c.dbPath,
		Include: PatternSpec{Replace: strings.Fields(arkSourceIncludePatterns)},
		builtin: true, // R3831
	})
}

// EnsureLuhmannSource adds the orchestrator's Claude Code project directory as
// an in-memory chat-jsonl source (R3135), so the ark-managed Luhmann session's
// own log is indexed for recall and the watcher tap without any user config.
// The project directory exists only because ark forked its pty with cwd
// luhmannCwd(), so ark owns it — the same principle as EnsureArkSource. The
// *.jsonl global strategy classifies it chat-jsonl and the ~/.claude/projects/**
// search exclusion keeps it out of ordinary search; the whole directory is
// indexed (not one session file) so the orchestrator's memory spans launches.
// CRC: crc-Config.md | R3135
func (c *Config) EnsureLuhmannSource() {
	dir := ClaudeProjectDir(luhmannCwd())
	if dir == "" {
		return
	}
	for _, src := range c.Sources {
		if src.Dir == dir {
			return
		}
	}
	c.Sources = append(c.Sources, Source{
		Dir:     dir,
		Include: PatternSpec{Replace: []string{"*.jsonl"}},
		builtin: true, // R3831
	})
}

// PatternsRoot resolves the personal pattern collection's directory:
// the configured patterns_dir when set, else <db>/personal-patterns.
// Returns "" only when neither is knowable (no config, no dbPath), which
// callers treat as an empty collection rather than an error — a new
// installation has no patterns yet.
// CRC: crc-Config.md | R3268
func (c *Config) PatternsRoot() string {
	if c == nil {
		return ""
	}
	if c.PatternsDir != "" {
		return c.PatternsDir
	}
	if c.dbPath == "" {
		return ""
	}
	return filepath.Join(c.dbPath, "personal-patterns")
}

// IsInSource returns true if path falls under any configured source directory.
// CRC: crc-Config.md | R1154
func (c *Config) IsInSource(path string) bool {
	for _, src := range c.Sources {
		if strings.HasPrefix(path, src.Dir+string(filepath.Separator)) || path == src.Dir {
			return true
		}
	}
	return false
}

// SourceForPath returns the concrete source whose root directory contains
// path (exact match or path under root/), or ok=false when none claims it.
// Glob-pattern sources (`src.Dir` containing `*?[`) are skipped — the
// caller works with concrete roots only. Callers needing just the root use
// SourceRootForPath; callers needing per-source fields (e.g. ext_mirror)
// use this. CRC: crc-Config.md | R3171
func (c *Config) SourceForPath(path string) (Source, bool) {
	for _, src := range c.Sources {
		if IsGlob(src.Dir) {
			continue
		}
		if path == src.Dir || strings.HasPrefix(path, src.Dir+string(filepath.Separator)) {
			return src, true
		}
	}
	return Source{}, false
}

// SourceRootForPath returns the absolute source-root directory that
// contains path, or "" with ok=false when no concrete source claims
// it. Glob-pattern sources (`src.Dir` containing `*?[`) are skipped —
// the caller works with concrete roots only.
// CRC: crc-Config.md | R2392
func (c *Config) SourceRootForPath(path string) (string, bool) {
	if src, ok := c.SourceForPath(path); ok {
		return src.Dir, true
	}
	return "", false
}

// EffectivePatterns returns the include/exclude patterns in effect
// for a source. Per-source patterns either replace or extend the
// defaults: replace form (`include = [...]`) substitutes; extend form
// (`include.add = [...]`) appends. A source that uses neither form
// inherits the default unchanged.
// CRC: crc-Config.md | R2143, R2144, R2146
func (c *Config) EffectivePatterns(src Source) (includes, excludes []string) {
	includes = resolvePatterns(src.Include, c.DefaultInclude)
	excludes = resolvePatterns(src.Exclude, c.DefaultExclude)
	return
}

// collectPatternSpec drives the ShowWhy collector against the
// effective patterns for one category, labeling matches by their
// origin (the source's `include`/`exclude` form, the source's
// extend list, or the default). R2146.
func collectPatternSpec(spec PatternSpec, defaults []string,
	sourceLabel, defaultLabel string,
	matches, sources *[]string,
	collect func(patterns []string, label string, pats *[]string, srcs *[]string)) {
	if len(spec.Replace) > 0 {
		collect(spec.Replace, sourceLabel, matches, sources)
		return
	}
	collect(defaults, defaultLabel, matches, sources)
	if len(spec.Add) > 0 {
		collect(spec.Add, sourceLabel+" (add)", matches, sources)
	}
}

// resolvePatterns applies replace/extend semantics for one
// (PatternSpec, defaults) pair.
// CRC: crc-Config.md | R2143, R2144, R2146
func resolvePatterns(spec PatternSpec, defaults []string) []string {
	if len(spec.Replace) > 0 {
		return spec.Replace
	}
	if len(spec.Add) > 0 {
		out := make([]string, 0, len(defaults)+len(spec.Add))
		out = append(out, defaults...)
		out = append(out, spec.Add...)
		return out
	}
	return defaults
}

// HasErrors returns true if the config has validation errors.
func (c *Config) HasErrors() bool {
	return len(c.Errors) > 0
}

// ParseSessionTTL returns the session TTL as a duration.
// Returns defaultSessionTTL if the field is empty or unparseable.
// R646
func (c *Config) ParseSessionTTL() time.Duration {
	if c.SessionTTL == "" {
		return defaultSessionTTL
	}
	d, err := time.ParseDuration(c.SessionTTL)
	if err != nil || d <= 0 {
		return defaultSessionTTL
	}
	return d
}

// IsScheduleTag returns true when a [schedule.tag.X] block exists for
// the given tag. Block presence is the declaration mechanism. (R2833)
// CRC: crc-Config.md | R2833
func (c *Config) IsScheduleTag(tag string) bool {
	_, ok := c.Schedule.Tag[tag]
	return ok
}

// ScheduleTags returns the full per-tag config map. (R2833)
// CRC: crc-Config.md | R2833
func (c *Config) ScheduleTags() map[string]ScheduleTagConfig {
	return c.Schedule.Tag
}

// Lifecycle returns the audit destination for the given tag: one of
// LifecycleDisk, LifecycleTmp, LifecycleNone. Empty / missing field
// defaults to LifecycleDisk. (R2822)
// CRC: crc-Config.md | R2822
func (c *Config) Lifecycle(tag string) string {
	tc, ok := c.Schedule.Tag[tag]
	if !ok {
		return LifecycleNone // tag isn't declared — no audit
	}
	switch tc.Lifecycle {
	case LifecycleTmp:
		return LifecycleTmp
	case LifecycleNone:
		return LifecycleNone
	default:
		return LifecycleDisk
	}
}

// LogCap returns the per-tag fired-entry cap. Default 1000. (R2827)
// CRC: crc-Config.md | R2827
func (c *Config) LogCap(tag string) int {
	tc, ok := c.Schedule.Tag[tag]
	if !ok || tc.LogCap == nil {
		return defaultLogCap
	}
	if *tc.LogCap <= 0 {
		return 1 // treat 0/negative as "always keep one entry"
	}
	return *tc.LogCap
}

// DefaultDuration returns the per-tag default duration (replaces R854
// [schedule.defaults]).
// CRC: crc-Config.md | R2831
func (c *Config) DefaultDuration(tag string) string {
	return c.Schedule.Tag[tag].DefaultDuration
}

// IsSuppressed returns true when [schedule.tag.X] suppress = true.
// CRC: crc-Config.md | R2835
func (c *Config) IsSuppressed(tag string) bool {
	return c.Schedule.Tag[tag].Suppress
}

// MatchesScheduleFilter returns true if a file path passes the
// top-level [schedule] filter_files/exclude_files. When both are
// absent, all files pass.
// CRC: crc-Config.md | R953, R954, R955, R956
func (c *Config) MatchesScheduleFilter(path string) bool {
	return matchesFilterExclude(path, c.Schedule.FilterFiles, c.Schedule.ExcludeFiles)
}

// MatchesScheduleFilterForTag returns true if a file path passes the
// schedule filter for a specific tag. Checks per-tag overrides first,
// falls back to global. (R2831)
// CRC: crc-Config.md | R1012 — global excludes always apply; per-tag filters narrow further.
func (c *Config) MatchesScheduleFilterForTag(path, tag string) bool {
	if tc, ok := c.Schedule.Tag[tag]; ok {
		hasOverride := len(tc.FilterFiles) > 0 || len(tc.ExcludeFiles) > 0
		if hasOverride {
			// Per-tag filter: still apply global excludes, then tag-specific filters
			if !matchesFilterExclude(path, nil, c.Schedule.ExcludeFiles) {
				return false
			}
			return matchesFilterExclude(path, tc.FilterFiles, tc.ExcludeFiles)
		}
	}
	// No per-tag override — use global
	return c.MatchesScheduleFilter(path)
}

// matchesFilterExclude checks a path against filter/exclude glob lists.
// These are rootless ark.toml keys — no current directory to anchor to —
// so a bare pattern reads **/X, which is what MatchPathFilters does with
// an empty contextual root.
// CRC: crc-Config.md | R3195, R3199
func matchesFilterExclude(path string, filterFiles, excludeFiles []string) bool {
	return MatchPathFilters(path, filterFiles, excludeFiles)
}

// ExpandTilde expands ~ and ~user at the start of a path.
// ~ → os.UserHomeDir(). ~user → os/user.Lookup first, ~/../user fallback.
// CRC: crc-Config.md | R947, R948, R949, R952
func ExpandTilde(path string) string {
	if !strings.HasPrefix(path, "~") {
		return path
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return path
	}
	// ~ alone or ~/...
	if path == "~" || strings.HasPrefix(path, "~/") {
		return filepath.Join(home, path[1:])
	}
	// ~user or ~user/...
	var username, rest string
	if idx := strings.IndexByte(path, '/'); idx >= 0 {
		username = path[1:idx]
		rest = path[idx:]
	} else {
		username = path[1:]
	}
	// Try OS user database first
	if u, err := user.Lookup(username); err == nil {
		return filepath.Join(u.HomeDir, rest)
	}
	// Fallback: ~/../user
	return filepath.Join(filepath.Dir(home), username, rest)
}

// ExpandTildeSlice expands tilde in each element of a string slice.
// CRC: crc-Config.md | R950
func ExpandTildeSlice(paths []string) []string {
	if len(paths) == 0 {
		return paths
	}
	out := make([]string, len(paths))
	for i, p := range paths {
		out[i] = ExpandTilde(p)
	}
	return out
}

// validate checks for identical include/exclude strings, and refuses any
// recursive `[[source]].dir` glob (R3201).
// CRC: crc-Config.md | R11, R3201
func (c *Config) validate() {
	c.Errors = nil
	// Check global patterns
	c.checkDuplicates(c.DefaultInclude, c.DefaultExclude, "global")
	// Check per-source patterns against their effective set
	for _, src := range c.Sources {
		inc, exc := c.EffectivePatterns(src)
		c.checkDuplicates(inc, exc, src.Dir)
		if err := ValidateSourceDir(src.Dir); err != nil {
			c.Errors = append(c.Errors, err.Error())
		}
	}
}

// ValidateSourceDir refuses a recursive glob in a source directory.
//
// `[[source]].dir` is filesystem *expansion*, not path filtering (R3200), and
// a recursive one makes every subdirectory its own source root — so a single
// file change fires one watcher event per ancestor level. The fault is
// latent: `~/work/**` is harmless while `~/work` has no nested directories
// and silently begins multiplying events the day someone creates one. Load-
// time validation of the *expansion* cannot catch that, so the *pattern* is
// what gets refused. R3201
//
// ValidateSourceDir also refuses a source root that is itself a symlink.
//
// A source root that is a link asks ark to follow one, which is the single
// thing the symlink design does not do, and both ways of granting it cost more
// than refusing: resolving to the target makes the user's own configured path
// a name ark cannot answer (a scan starts *below* the root, so it never meets
// the link that would make it resolvable), and walking the target while
// recording the configured path makes a stored name depend on config, so a
// later `dir` edit silently renames every file in the source. A real directory
// of links does the same job through machinery that already exists.
//
// Unchecked this is not an error but a convincing success: filepath.WalkDir
// lstats its root, so a symlinked one yields the link node as a single *file*
// entry and none of the contents — the scan reports one file having indexed
// nothing, which is worse than a zero to disbelieve.
//
// Glob patterns are skipped here: they name no file to lstat. Their
// expansions are checked in ResolveGlobs, which is where a link can really
// turn up.
//
// CRC: crc-Config.md | R3200, R3201, R3354
func ValidateSourceDir(dir string) error {
	if strings.Contains(dir, "**") {
		return fmt.Errorf("source dir %q: ** is not allowed — a recursive source glob makes every "+
			"subdirectory its own source root and multiplies watcher events; use * for one level", dir)
	}
	if IsGlob(dir) {
		return nil
	}
	// A missing dir is not this check's business — sources check flags it (R198).
	if fi, err := os.Lstat(dir); err == nil && fi.Mode()&os.ModeSymlink != 0 {
		return fmt.Errorf("source dir %q is a symlink — ark records links, it does not follow them, "+
			"so a symlinked source root indexes nothing; point the source at the real directory, or "+
			"at a real directory containing links", dir)
	}
	return nil
}

func (c *Config) checkDuplicates(includes, excludes []string, context string) {
	excSet := make(map[string]bool, len(excludes))
	for _, e := range excludes {
		excSet[e] = true
	}
	for _, inc := range includes {
		if excSet[inc] {
			c.Errors = append(c.Errors, fmt.Sprintf(
				"pattern %q appears in both include and exclude (%s)", inc, context))
		}
	}
}

// initEmbedTiers applies defaults and sorts tiers by byte limit.
// CRC: crc-Config.md | R1590, R1591, R1592
func (c *Config) initEmbedTiers() {
	if len(c.Embedding.Tiers) == 0 && c.Embedding.Model != "" {
		c.Embedding.Tiers = DefaultEmbedTiers()
	}
	valid := c.Embedding.Tiers[:0]
	for _, t := range c.Embedding.Tiers {
		if t.Ctx > 0 && t.Parallel > 0 && t.Parallel <= t.Ctx {
			valid = append(valid, t)
		} else {
			c.Errors = append(c.Errors, fmt.Sprintf(
				"embedding.tiers: invalid tier ctx=%d parallel=%d (need ctx>0, 0<parallel<=ctx)", t.Ctx, t.Parallel))
		}
	}
	c.Embedding.Tiers = valid
	// Sort by byte limit ascending
	sort.Slice(c.Embedding.Tiers, func(i, j int) bool {
		return c.Embedding.Tiers[i].ByteLimit() < c.Embedding.Tiers[j].ByteLimit()
	})
}

// Built-in defaults for the two exclude settings (R3581, R3582).
const (
	defaultSearchExclude = "~/.claude/projects/**"
	scheduleDirName      = "schedule"
)

// scheduleDirFor is the scheduler's log directory under a db path. The
// server builds the scheduler from it and the fence's default names it, so
// the two cannot disagree under --db (R3581).
func scheduleDirFor(dbPath string) string {
	return filepath.Join(dbPath, scheduleDirName)
}

// SearchExcludes returns the effective noise filter: the configured list,
// or the built-in default when the key is absent. An explicit [] is empty.
// CRC: crc-Config.md | R3582, R3583
func (c *Config) SearchExcludes() []string {
	if c.SearchExclude != nil {
		return *c.SearchExclude
	}
	return []string{ExpandTilde(defaultSearchExclude)}
}

// SystemExcludes returns the effective fence: the configured list, or the
// scheduler's log directory when the key is absent. A Config with no db
// path (a test's zero value) has no default fence.
// CRC: crc-Config.md | R3581, R3583
func (c *Config) SystemExcludes() []string {
	if c.SystemExclude != nil {
		return *c.SystemExclude
	}
	if c.dbPath == "" {
		return nil
	}
	return []string{scheduleDirFor(c.dbPath) + "/**"}
}

// expandTildeList is ExpandTildeSlice for an optional list, keeping nil
// (absent) and empty (explicit []) apart.
func expandTildeList(p *[]string) *[]string {
	if p == nil {
		return nil
	}
	out := ExpandTildeSlice(*p)
	if out == nil {
		out = []string{}
	}
	return &out
}

// SaveConfig writes the config to an ark.toml file. With no file there it
// writes the encoding; otherwise it merges the encoding into the file's text,
// changing only what changed, checks the result loads to the same config, and
// replaces the file atomically (specs/config-save.md).
// CRC: crc-Config.md | R3824, R3825, R3832, R3833
func (c *Config) SaveConfig(path string) error {
	var buf bytes.Buffer
	out := *c
	out.Sources = c.savedSources()
	if err := toml.NewEncoder(&buf).Encode(&out); err != nil {
		return fmt.Errorf("encode config: %w", err)
	}
	desired := buf.String()
	existing, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return writeConfigAtomic(path, desired)
	}
	if err != nil {
		return fmt.Errorf("read config: %w", err)
	}
	merged, err := mergeConfigText(string(existing), desired)
	if err == nil {
		err = verifySave(merged, desired, filepath.Dir(path))
	}
	if err != nil {
		return fmt.Errorf("%s not saved: %w", path, err)
	}
	if merged == string(existing) {
		return nil
	}
	return writeConfigAtomic(path, merged)
}

// savedSources is what a save writes: every configured entry, active then
// disabled (R3807), less the built-in ones the Ensure methods added (R3831).
// CRC: crc-Config.md | R3807, R3831
func (c *Config) savedSources() []Source {
	var out []Source
	for _, src := range c.allSources() {
		if !src.builtin {
			out = append(out, src)
		}
	}
	return out
}

// IsGlob returns true if dir contains glob characters (*, ?, [).
// CRC: crc-Config.md | R194
func IsGlob(dir string) bool {
	return strings.ContainsAny(dir, "*?[")
}

// AddSource adds a new source directory. Glob patterns (containing *, ?, [)
// are stored as-is without validation. Concrete paths are validated to exist.
// CRC: crc-Config.md | R148, R195, R201
func (c *Config) AddSource(dir string) error {
	dir = ExpandTilde(dir)
	if c.disabledIndex(dir) >= 0 { // R3809
		return fmt.Errorf("source %q is configured but disabled — enable it with `ark config enable-source`", dir)
	}
	for _, src := range c.Sources {
		if src.Dir == dir {
			return fmt.Errorf("source %q already configured", dir)
		}
	}
	if err := ValidateSourceDir(dir); err != nil { // R3201
		return err
	}
	if !IsGlob(dir) {
		info, err := os.Stat(dir)
		if err != nil {
			return fmt.Errorf("directory %q: %w", dir, err)
		}
		if !info.IsDir() {
			return fmt.Errorf("%q is not a directory", dir)
		}
	}
	c.Sources = append(c.Sources, Source{Dir: dir})
	c.validate()
	return nil
}

// RemoveSource removes a source directory by path. Returns an error
// if the source is a concrete dir managed by a glob pattern or if
// the directory is the ark database directory (hardcoded source).
// CRC: crc-Config.md | R200, R340
func (c *Config) RemoveSource(dir string) error {
	dir = ExpandTilde(dir)
	if c.dbPath != "" && dir == c.dbPath {
		return fmt.Errorf("cannot remove %s — hardcoded source", dir)
	}
	if i := c.disabledIndex(dir); i >= 0 { // R3809: a disabled source can go too
		c.DisabledSources = append(c.DisabledSources[:i:i], c.DisabledSources[i+1:]...)
		return nil
	}
	// Check if this concrete source is managed by a glob (via from_glob field)
	if !IsGlob(dir) {
		for _, src := range c.Sources {
			if src.Dir == dir && src.FromGlob != "" {
				return fmt.Errorf("source %q is managed by glob %q — change the glob instead", dir, src.FromGlob)
			}
		}
	}
	for i, src := range c.Sources {
		if src.Dir == dir {
			c.Sources = append(c.Sources[:i], c.Sources[i+1:]...)
			c.validate()
			return nil
		}
	}
	return fmt.Errorf("source %q not found", dir)
}

// SourceName is a source's short name: the last segment of its directory,
// so /home/deck/work/ark is named "ark". This is a label for a source ark
// already holds — distinct from claudeProjectSlug, which reconstructs the
// directory name a *different* program would have chosen (R3289).
// CRC: crc-Config.md | R3292
func SourceName(dir string) string {
	return filepath.Base(strings.TrimRight(dir, string(filepath.Separator)))
}

// ErrAmbiguousSource reports a short name matching more than one source.
// The full dir disambiguates; guessing would silently pair the wrong project.
// CRC: crc-Config.md | R3292
type ErrAmbiguousSource struct {
	Name       string
	Candidates []string
}

func (e *ErrAmbiguousSource) Error() string {
	return fmt.Sprintf("ambiguous source %q: %s (use the full directory)",
		e.Name, strings.Join(e.Candidates, ", "))
}

// ResolveSourceName returns the source a name denotes. The full dir is tried
// first so `dir` remains the source's identity (specs/config.md); the last
// segment is a convenience second. More than one last-segment match is an
// error naming every candidate rather than a silent pick.
// CRC: crc-Config.md | R3292
func (c *Config) ResolveSourceName(name string) (Source, error) {
	if name == "" {
		return Source{}, fmt.Errorf("empty source name")
	}
	expanded := ExpandTilde(name)
	for _, src := range c.Sources {
		if src.Dir == expanded {
			return src, nil
		}
	}
	var matches []Source
	for _, src := range c.Sources {
		if SourceName(src.Dir) == name {
			matches = append(matches, src)
		}
	}
	switch len(matches) {
	case 0:
		return Source{}, fmt.Errorf("no source named %q", name)
	case 1:
		return matches[0], nil
	}
	dirs := make([]string, len(matches))
	for i, m := range matches {
		dirs[i] = m.Dir
	}
	return Source{}, &ErrAmbiguousSource{Name: name, Candidates: dirs}
}

// SourcesLoggingFor returns the sources whose logs_for names the same source
// that `name` does — a comparison over declared values, never path mangling
// (R3289). Backs `ark chats list --for`.
// CRC: crc-Config.md | R3288, R3289, R3292
func (c *Config) SourcesLoggingFor(name string) ([]Source, error) {
	target, err := c.ResolveSourceName(name)
	if err != nil {
		return nil, err
	}
	var out []Source
	for _, src := range c.Sources {
		if src.LogsFor == "" {
			continue
		}
		// Resolve the declared value too, so `logs_for = "ark"` and
		// `logs_for = "/home/deck/work/ark"` are the same declaration.
		declared, err := c.ResolveSourceName(src.LogsFor)
		if err != nil {
			continue // dangling logs_for — reported by `ark sources pair`, not here
		}
		if declared.Dir == target.Dir {
			out = append(out, src)
		}
	}
	return out, nil
}

// LogsForProposal is one proposed pairing from ProposeLogsFor.
// CRC: crc-Config.md | R3290
type LogsForProposal struct {
	SourceDir string `json:"source_dir"` // the log source being paired
	LogsFor   string `json:"logs_for"`   // proposed value (a source name)
}

// PairingReport is what `ark sources pair` has to say: what it would write, and
// what is already broken.
// CRC: crc-Config.md | R3290
type PairingReport struct {
	Proposals []LogsForProposal `json:"proposals"`
	// Dangling lists sources whose declared logs_for names no source — the
	// state R3290 calls worse than an absent pairing. It is reported rather
	// than repaired, because only the operator knows which source was meant.
	Dangling []LogsForProposal `json:"dangling,omitempty"`
}

// ProposeLogsFor proposes a logs_for for each unpaired **chat** source, by
// mangling every source's dir and matching the result against this source's own
// last path segment. Returns proposals for review and writes nothing (R3290) —
// the write is the caller's, through the config path.
//
// A source the heuristic does not match is not a failed proposal; it is simply
// not a log source (an ordinary code source never gets a logs_for), so it is
// omitted rather than reported. Reporting it would put a permanent complaint
// about every project directory in the output of a verb run repeatedly.
//
// A source already carrying logs_for is left untouched, so re-running is safe
// and a hand-corrected pairing is never overwritten.
// CRC: crc-Config.md | R3290
func (c *Config) ProposeLogsFor() PairingReport {
	// slug of each candidate source → its name
	bySlug := make(map[string]string, len(c.Sources))
	for _, src := range c.Sources {
		if !IsGlob(src.Dir) {
			bySlug[claudeProjectSlug(src.Dir)] = SourceName(src.Dir)
		}
	}

	var report PairingReport
	for _, src := range c.Sources {
		if IsGlob(src.Dir) {
			continue
		}
		if src.LogsFor != "" {
			// R3290: a logs_for pointing at nothing is worse than an absent
			// one, so an already-broken pairing is surfaced rather than left
			// to fail silently at query time.
			if _, err := c.ResolveSourceName(src.LogsFor); err != nil {
				report.Dangling = append(report.Dangling,
					LogsForProposal{SourceDir: src.Dir, LogsFor: src.LogsFor})
			}
			continue
		}
		name := SourceName(src.Dir)
		target, ok := bySlug[name]
		// A source never logs itself. Guard against the degenerate case where
		// a source's own dir mangles to its own name.
		if !ok || target == name {
			continue
		}
		report.Proposals = append(report.Proposals,
			LogsForProposal{SourceDir: src.Dir, LogsFor: target})
	}
	return report
}

// SetLogsFor sets (or clears, with an empty name) a source's logs_for. The
// value must name an existing source — a dangling pairing is refused rather
// than written (R3290).
// CRC: crc-Config.md | R3288, R3290
func (c *Config) SetLogsFor(dir, name string) error {
	dir = ExpandTilde(dir)
	if name != "" {
		if _, err := c.ResolveSourceName(name); err != nil {
			return err
		}
	}
	for i := range c.Sources {
		if c.Sources[i].Dir == dir {
			c.Sources[i].LogsFor = name
			c.validate()
			return nil
		}
	}
	return fmt.Errorf("source %q not found", dir)
}

// SourcesCheckResult holds the result of glob source reconciliation.
type SourcesCheckResult struct {
	Added    []string `json:"added,omitempty"`
	MIA      []string `json:"mia,omitempty"`
	Orphaned []string `json:"orphaned,omitempty"`
}

// ResolveGlobs expands all glob source patterns, diffs against concrete sources,
// and returns what needs to be added, what's missing, and what's orphaned.
// CRC: crc-Config.md | R196, R197, R198, R199, R203
func (c *Config) ResolveGlobs() (*SourcesCheckResult, error) {
	result := &SourcesCheckResult{}

	// Collect existing concrete sources and which glob owns them
	concreteSet := make(map[string]bool)
	globOwned := make(map[string]string) // concrete dir → glob pattern

	for _, src := range c.Sources {
		if !IsGlob(src.Dir) {
			concreteSet[src.Dir] = true
		}
	}

	// Expand each glob and reconcile
	for _, src := range c.Sources {
		if !IsGlob(src.Dir) {
			continue
		}
		// R3201: never expand a recursive source glob. validate() reports it;
		// skipping here is what keeps the watcher-event multiplication from
		// happening at all while the user still has the bad entry on disk.
		if err := ValidateSourceDir(src.Dir); err != nil {
			continue
		}
		matches, err := filepath.Glob(src.Dir)
		if err != nil {
			return nil, fmt.Errorf("glob %q: %w", src.Dir, err)
		}
		for _, m := range matches {
			// Lstat, not Stat: a symlinked match must not become a source
			// (R3354). os.Stat follows the link, so a link to a directory
			// passes IsDir() and gets auto-added as a concrete source — the
			// same refusal as ValidateSourceDir, arriving by the other door.
			// CRC: crc-Config.md | R3354
			info, err := os.Lstat(m)
			if err != nil || !info.IsDir() {
				continue
			}
			globOwned[m] = src.Dir
			if !concreteSet[m] {
				// New directory — add as concrete source
				// R3171: ExtMirror travels with the other per-source
				// fields — each expanded dir keeps its own in-tree mirror.
				c.Sources = append(c.Sources, Source{
					Dir:        m,
					Strategies: src.Strategies,
					Include:    src.Include,
					Exclude:    src.Exclude,
					FromGlob:   src.Dir,
					ExtMirror:  src.ExtMirror,
				})
				concreteSet[m] = true
				result.Added = append(result.Added, m)
			}
		}
	}

	// Check for MIA and orphans
	globDirs := make(map[string]bool)
	for _, src := range c.Sources {
		if IsGlob(src.Dir) {
			globDirs[src.Dir] = true
		}
	}
	for _, src := range c.Sources {
		if IsGlob(src.Dir) {
			continue
		}
		if _, err := os.Stat(src.Dir); os.IsNotExist(err) {
			result.MIA = append(result.MIA, src.Dir)
		}
		// Orphan: has a from_glob but that glob is no longer in config
		if src.FromGlob != "" && !globDirs[src.FromGlob] {
			result.Orphaned = append(result.Orphaned, src.Dir)
		}
	}

	c.validate()
	return result, nil
}

// StrategyForFile merges per-source strategies over global strategies,
// then finds the longest matching pattern. Returns the matched strategy
// name, or "lines" if no pattern matches.
// CRC: crc-Config.md | R205, R206, R207, R208
func (c *Config) StrategyForFile(relPath string, sourceStrategies map[string]string) string {
	// R3202: match through the one shared Matcher, in the source-scoped
	// context (R3198). relPath is *already* the source-relative form, so the
	// contextual root and the given path coincide and an empty sourceDir is
	// the right argument — bare `X` reads `**/X` against relPath, `./X`
	// anchors at the source root.
	//
	// This replaces a filepath.Match on relPath with a basename fallback,
	// under which `*.md` worked at any depth (via the fallback) but `**/*.md`
	// matched one level only — `**` had no effect at all. For a no-slash
	// pattern the old fallback and the bare→`**/` rule agree, so existing
	// configs keep resolving as they did; what changes is that `**` works.
	if s := c.matchStrategy(relPath, sourceStrategies); s != "" {
		return s
	}
	return "lines"
}

// StrategyForPath resolves the strategy for an **absolute** path against the
// global map — the configured entries plus the hook-derived ones (R3218) — in
// the rootless reading, where a `/X` pattern matches the path as given.
//
// Unlike StrategyForFile this returns "" when nothing matches rather than
// defaulting to "lines": its caller is asking *whether* a path classifies as
// some strategy (R3220's dispatch), not which chunker should read a file, and
// a default would answer a question that was never asked.
// CRC: crc-Config.md | R3218, R3220
func (c *Config) StrategyForPath(absPath string) string {
	return c.matchStrategy(absPath, nil)
}

// matchStrategy finds the longest pattern matching path across the global
// map, the hook-derived entries, and any per-source overlay (per-source wins
// on an identical key). Returns "" when nothing matches.
//
// R3202: matching goes through the one shared Matcher. The pattern's own shape
// carries the context (R3196) — a bare `X` reads `**/X` against the given
// path, `./X` anchors at its root, `/X` matches it absolutely — so the same
// loop serves a source-relative path and an absolute one.
// CRC: crc-Config.md | R205, R206, R207, R208, R3202
func (c *Config) matchStrategy(path string, sourceStrategies map[string]string) string {
	merged := make(map[string]string, len(c.Strategies)+len(c.derivedStrategies)+len(sourceStrategies))
	for k, v := range c.Strategies {
		merged[k] = v
	}
	for k, v := range c.derivedStrategies {
		merged[k] = v
	}
	for k, v := range sourceStrategies {
		merged[k] = v
	}
	m := &Matcher{Dotfiles: true}
	best, bestLen := "", 0
	for pattern, strategy := range merged {
		if m.Match(pattern, path, "", false) && len(pattern) > bestLen {
			best, bestLen = strategy, len(pattern)
		}
	}
	return best
}

// AddDerivedStrategy records a strategy entry a chunker registered through the
// per-source hook (R3218). It is the `register` handle activateSourceChunkers
// hands the chunker. In-memory only — see Config.derivedStrategies for why it
// is deliberately not part of the persisted Strategies map.
// CRC: crc-Config.md | R3218
func (c *Config) AddDerivedStrategy(pattern, strategy string) error {
	if err := validatePattern(pattern); err != nil {
		return err
	}
	if strategy == "" {
		return fmt.Errorf("strategy name required")
	}
	if c.derivedStrategies == nil {
		c.derivedStrategies = make(map[string]string)
	}
	c.derivedStrategies[pattern] = strategy
	return nil
}

// AddStrategy adds a global strategy mapping (e.g. "*.md" -> "markdown").
func (c *Config) AddStrategy(pattern, strategy string) error {
	if err := validatePattern(pattern); err != nil {
		return err
	}
	if strategy == "" {
		return fmt.Errorf("strategy name required")
	}
	if c.Strategies == nil {
		c.Strategies = make(map[string]string)
	}
	c.Strategies[pattern] = strategy
	return nil
}

// AddInclude adds an include pattern. If sourceDir is empty, adds to
// global patterns; otherwise adds to the specified source's patterns.
// CRC: crc-Config.md | R149, R151
func (c *Config) AddInclude(pattern, sourceDir string) error {
	if err := validatePattern(pattern); err != nil {
		return err
	}
	if sourceDir == "" {
		c.DefaultInclude = append(c.DefaultInclude, pattern)
	} else {
		src, err := c.findSource(sourceDir)
		if err != nil {
			return err
		}
		appendToPatternSpec(&src.Include, pattern)
	}
	c.validate()
	return nil
}

// AddExclude adds an exclude pattern. If sourceDir is empty, adds to
// global patterns; otherwise adds to the specified source's patterns.
// CRC: crc-Config.md | R149
func (c *Config) AddExclude(pattern, sourceDir string) error {
	if err := validatePattern(pattern); err != nil {
		return err
	}
	if sourceDir == "" {
		c.DefaultExclude = append(c.DefaultExclude, pattern)
	} else {
		src, err := c.findSource(sourceDir)
		if err != nil {
			return err
		}
		appendToPatternSpec(&src.Exclude, pattern)
	}
	c.validate()
	return nil
}

// appendToPatternSpec appends a pattern to whichever form is already
// in use (Replace or Add), so add-include preserves the user's
// chosen form. When both are empty, Replace is the default.
func appendToPatternSpec(spec *PatternSpec, pattern string) {
	if len(spec.Add) > 0 {
		spec.Add = append(spec.Add, pattern)
		return
	}
	spec.Replace = append(spec.Replace, pattern)
}

// RemovePattern removes a pattern from include or exclude lists. If
// sourceDir is empty, removes from global; otherwise from the specified
// source. Returns an error if the pattern wasn't found.
// CRC: crc-Config.md | R150
func (c *Config) RemovePattern(pattern, sourceDir string) error {
	if sourceDir == "" {
		if removeFromSlice(&c.DefaultInclude, pattern) || removeFromSlice(&c.DefaultExclude, pattern) {
			c.validate()
			return nil
		}
		return fmt.Errorf("pattern %q not found in global patterns", pattern)
	}
	src, err := c.findSource(sourceDir)
	if err != nil {
		return err
	}
	if removeFromSlice(&src.Include.Replace, pattern) || removeFromSlice(&src.Include.Add, pattern) ||
		removeFromSlice(&src.Exclude.Replace, pattern) || removeFromSlice(&src.Exclude.Add, pattern) {
		c.validate()
		return nil
	}
	return fmt.Errorf("pattern %q not found in source %q", pattern, sourceDir)
}

// WhyResult explains why a file has its current classification.
type WhyResult struct {
	Path     string   `json:"path"`
	Status   string   `json:"status"` // "included", "excluded", "unresolved"
	Patterns []string `json:"patterns,omitempty"`
	Sources  []string `json:"sources,omitempty"`
	Conflict bool     `json:"conflict,omitempty"` // include-wins-conflicts applied
}

// ShowWhy explains why a file is included, excluded, or unresolved.
// It checks config patterns and ignore files (.gitignore, .arkignore).
// CRC: crc-Config.md | R157, R158
func (c *Config) ShowWhy(filePath string) (*WhyResult, error) {
	filePath = ExpandTilde(filePath)
	m := &Matcher{Dotfiles: c.Dotfiles}

	info, statErr := os.Stat(filePath)
	isDir := statErr == nil && info.IsDir()

	result := &WhyResult{Path: filePath}

	// Find which source this file belongs to and get relative path
	var matchedSource *Source
	var relPath string
	for i := range c.Sources {
		rel, err := filepath.Rel(c.Sources[i].Dir, filePath)
		if err != nil || strings.HasPrefix(rel, "..") {
			continue
		}
		matchedSource = &c.Sources[i]
		relPath = rel
		break
	}

	if matchedSource == nil {
		result.Status = "unresolved"
		result.Sources = append(result.Sources, "file is not under any configured source directory")
		return result, nil
	}

	// Check ignore files (uses source-relative form)
	ignoreExcludes, ignoreSources := c.loadIgnoreFiles(matchedSource.Dir, relPath)

	// Find all matching patterns with their sources. R2133: pass abs
	// path + source dir so the matcher can dispatch on `/`, `./`, or
	// bare patterns correctly.
	var matchingIncludes, matchingExcludes []string
	var includeSources, excludeSources []string

	collect := func(patterns []string, label string, pats *[]string, srcs *[]string) {
		for _, p := range patterns {
			if m.Match(p, filePath, matchedSource.Dir, isDir) {
				*pats = append(*pats, p)
				*srcs = append(*srcs, label)
			}
		}
	}
	// R2143, R2144, R2146: replace/extend resolution per category.
	collectPatternSpec(matchedSource.Include, c.DefaultInclude,
		fmt.Sprintf("source %s include", matchedSource.Dir),
		"default_include",
		&matchingIncludes, &includeSources, collect)
	collectPatternSpec(matchedSource.Exclude, c.DefaultExclude,
		fmt.Sprintf("source %s exclude", matchedSource.Dir),
		"default_exclude",
		&matchingExcludes, &excludeSources, collect)
	// Ignore file patterns have per-pattern source labels
	for i, p := range ignoreExcludes {
		if m.Match(p, filePath, matchedSource.Dir, isDir) {
			matchingExcludes = append(matchingExcludes, p)
			excludeSources = append(excludeSources, ignoreSources[i])
		}
	}

	// Determine result
	if len(matchingIncludes) > 0 {
		result.Status = "included"
		result.Patterns = matchingIncludes
		result.Sources = includeSources
		if len(matchingExcludes) > 0 {
			result.Conflict = true
			// Also report the excluded patterns that were overridden
			result.Patterns = append(result.Patterns, matchingExcludes...)
			result.Sources = append(result.Sources, excludeSources...)
		}
	} else if len(matchingExcludes) > 0 {
		result.Status = "excluded"
		result.Patterns = matchingExcludes
		result.Sources = excludeSources
	} else {
		result.Status = "unresolved"
		result.Sources = append(result.Sources, "no matching pattern")
	}

	return result, nil
}

// loadIgnoreFiles reads .gitignore and .arkignore from the source
// directory and returns patterns and their source labels.
func (c *Config) loadIgnoreFiles(sourceDir, _ string) (patterns, sources []string) {
	for _, name := range []string{".gitignore", ".arkignore"} {
		// Check in source dir and in parent dirs of the file
		ignorePath := filepath.Join(sourceDir, name)
		pats, err := parseIgnoreFile(ignorePath)
		if err != nil {
			continue
		}
		for _, p := range pats {
			patterns = append(patterns, p)
			sources = append(sources, name)
		}
	}
	return
}

// parseIgnoreFile reads a .gitignore-style file and returns patterns.
func parseIgnoreFile(path string) ([]string, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()

	var patterns []string
	scanner := bufio.NewScanner(f)
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		// Negation patterns (!) are not supported — skip them
		if strings.HasPrefix(line, "!") {
			continue
		}
		patterns = append(patterns, line)
	}
	return patterns, scanner.Err()
}

func (c *Config) findSource(dir string) (*Source, error) {
	dir = ExpandTilde(dir)
	for i := range c.Sources {
		if c.Sources[i].Dir == dir {
			return &c.Sources[i], nil
		}
	}
	if c.disabledIndex(dir) >= 0 { // R3809
		return nil, fmt.Errorf("source %q is disabled — enable it first", dir)
	}
	return nil, fmt.Errorf("source %q not found", dir)
}

func removeFromSlice(s *[]string, val string) bool {
	for i, v := range *s {
		if v == val {
			*s = append((*s)[:i], (*s)[i+1:]...)
			return true
		}
	}
	return false
}

// validatePattern checks that a pattern is syntactically valid.
// Validated with doublestar, the same engine Matcher matches with, so the
// validator and the matcher agree on what is legal — filepath.Match could
// pass a `**` pattern it had no way to express. R3203
// CRC: crc-Config.md | R3203
func validatePattern(pattern string) error {
	if pattern == "" {
		return fmt.Errorf("empty pattern")
	}
	if !doublestar.ValidatePattern(pattern) {
		return fmt.Errorf("invalid pattern %q", pattern)
	}
	return nil
}

// IsIndexable returns true if path would be indexed by any configured source.
// A function of the Config alone, so a holder off the actor (the watch loop,
// with its own copy) can ask it (R3867).
// CRC: crc-Config.md | Seq: seq-file-change.md#1.3.2 | R388, R392, R2133, R3867
func (c *Config) IsIndexable(path string) bool {
	m := &Matcher{Dotfiles: c.Dotfiles}
	for _, src := range c.Sources {
		if IsGlob(src.Dir) {
			continue
		}
		relPath, err := filepath.Rel(src.Dir, path)
		if err != nil || strings.HasPrefix(relPath, "..") {
			continue // path not under this source
		}
		includes, excludes := c.EffectivePatterns(src)
		if m.Classify(includes, excludes, path, src.Dir, false) == Included {
			return true
		}
	}
	return false
}

// IsWatchableDir reports whether the live watcher should descend into and
// watch dir. It is the directory analog of IsIndexable: it applies the same
// directory-classification rule the Scanner uses to descend (Classify with
// isDir=true is not Excluded), so watch coverage equals scan coverage. Unlike
// IsIndexable it passes isDir=true (directory patterns) and accepts Unresolved
// as well as Included — the Scanner descends into Unresolved directories. With
// dotfiles=true a non-excluded dot-directory (e.g. .scratch/) is watchable
// while a directory excluded as a directory (e.g. .git/) is not.
// CRC: crc-Config.md | Seq: seq-file-change.md#1.1.1 | R2952, R3867
func (c *Config) IsWatchableDir(path string) bool {
	m := &Matcher{Dotfiles: c.Dotfiles}
	for _, src := range c.Sources {
		if IsGlob(src.Dir) {
			continue
		}
		relPath, err := filepath.Rel(src.Dir, path)
		if err != nil || strings.HasPrefix(relPath, "..") {
			continue // path not under this source
		}
		includes, excludes := c.EffectivePatterns(src)
		if m.Classify(includes, excludes, path, src.Dir, true) != Excluded {
			return true
		}
	}
	return false
}
