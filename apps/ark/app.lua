-- Ark Index Manager
-- Shells out to `ark` CLI for all operations

local json = require("mcp.json")

local HOME = os.getenv("HOME") or os.getenv("USERPROFILE") or ""
local DB_PATH = HOME .. "/.ark"

-- Display helper: compress long paths for UI display
-- Full path is always preserved for functional use; this is display-only
local COMPRESS_THRESHOLD = 30
local CLAUDE_PROJECTS_SUFFIX = "/.claude/projects/"

-- Windows path rules apply only when running on Windows (graphic-user
-- Item 14); elsewhere a backslash is an ordinary character in a name.
local IS_WINDOWS = false
do
    local ok, p = pcall(function() return ui.platform() end)
    IS_WINDOWS = ok and type(p) == "table" and p.os == "windows"
end

-- The rules, on a path whose separator is "/". home is in the same form.
local function compressSlashed(fullPath, home)
    -- Step 1: substitute home with ~
    local display = fullPath
    local underHome = home ~= "" and fullPath:sub(1, #home) == home
    if underHome then
        display = "~" .. fullPath:sub(#home + 1)
    end

    -- Short enough already? Return the ~ form
    if #display <= COMPRESS_THRESHOLD then return display end

    -- Rule 1: Claude project paths ~/.claude/projects/SLUG/... or glob ~/.claude/projects/*
    local projectsPrefix = home .. CLAUDE_PROJECTS_SUFFIX
    if fullPath:sub(1, #projectsPrefix) == projectsPrefix then
        local rest = fullPath:sub(#projectsPrefix + 1)
        -- Glob source: rest is "*" or "*/memory" etc
        if rest == "*" then
            return "Claude Projects (glob)"
        elseif rest:sub(1, 1) == "*" then
            return "Claude Projects" .. rest:sub(2)
        end
        -- Concrete: rest is like "-home-deck-work-ark" or "-home-deck-work-ark/memory"
        local slug, tail = rest:match("^([^/]+)(.*)")
        if slug then
            -- Extract last segment of the slug (split on -)
            local projName = slug:match(".-([^%-]+)$") or slug
            if tail and tail ~= "" then
                return "Project: " .. projName .. tail
            else
                return "Project: " .. projName
            end
        end
    end

    local lastName = fullPath:match("([^/]+)$") or fullPath

    -- Rule 2: Home paths ~/very/long/path/dirname
    if underHome then
        return "~/…" .. lastName
    end

    -- Rule 3: Other user paths /home/otheruser/...
    local otherUser, otherRest = fullPath:match("^/home/([^/]+)(.*)")
    if otherUser then
        if otherRest and #otherRest > 1 then
            return "~" .. otherUser .. "/…" .. lastName
        else
            return "~" .. otherUser
        end
    end

    -- Rule 4: Other absolute paths /usr/share/long/path/dirname
    -- (or, on Windows, C:/long/path/dirname)
    local root, firstComp = fullPath:match("^(/)([^/]+)")
    if not root then root, firstComp = fullPath:match("^(%a:/)([^/]+)") end
    if firstComp and firstComp ~= lastName then
        return root .. firstComp .. "/…" .. lastName
    end

    return display
end

-- Pure, so a test can run the Windows branch on any platform.
function compressPathFor(fullPath, home, windows)
    if not fullPath or fullPath == "" then return "" end
    if not windows then return compressSlashed(fullPath, home or "") end
    local slashed = (fullPath:gsub("\\", "/"))
    local label = compressSlashed(slashed, ((home or ""):gsub("\\", "/")))
    return (label:gsub("/", "\\"))
end

function compressPath(fullPath)
    return compressPathFor(fullPath, HOME, IS_WINDOWS)
end

-- Forward declarations
-- searching: child types (Source, Project, etc.) reference the
-- searching view via this local. Assigned during instance creation.
local searching
local messaging
local curation
-- Forward-declared so Ark:new/mutate can see them before their definitions
local Searching, Messaging, MessageColumn, Message, Luhmann
-- Curation prototypes (Ark.Curation, Ark.PinnedChunk, Ark.TagSuggestion,
-- Ark.HotChunk, Ark.RelatedTag, Ark.DriftPair) live in ark.curation,
-- loaded via require near the bottom of this file.


-- The server replaces this doc with `@config-changed: N` each time it
-- installs a config (specs/config-tracking.md), so the source list can
-- follow edits made outside the app.
local CONFIG_DOC_PATH = "tmp://ark/config.md"
local TAG_CONFIG_CHANGED = "config-changed"
local CONFIG_PUBSUB_SESSION = "ark-config"

-- ui.arkOp writes each result here as well as handing it to the callback;
-- nothing reads it, every caller works from the callback.
local opResult = {}

-- Helper: the one door to the ark server. The app runs inside the server,
-- so ui.arkOp serves the route in-process (no socket, no child process,
-- the CLI's own handlers) and returns at once. cb(result, err) runs when
-- it finishes: result is the reply's JSON as Lua values (nil when empty),
-- err names the route, status and message. body is a table, or nil.
local function arkExec(method, path, body, cb)
    ui.arkOp(opResult, "result", method, path, body, cb)
end

-- Helper: run {method, path, body} operations one after another, each
-- starting when the previous finishes. each(result, err) sees every
-- result; done() runs last.
local function arkSeq(ops, each, done)
    local i = 0
    local function step()
        i = i + 1
        local op = ops[i]
        if not op then
            if done then done() end
            return
        end
        arkExec(op[1], op[2], op[3], function(result, err)
            if each then each(result, err) end
            step()
        end)
    end
    step()
end

-- Helper: list directory entries with type info, directories first.
-- A link to a directory counts as a directory.
local function listDir(dirPath)
    local entries = ui.listDir(dirPath) or {}
    table.sort(entries, function(a, b)
        if a.isDir ~= b.isDir then return a.isDir end
        return a.name < b.name
    end)
    return entries
end

-- Helper: query show-why for a path and apply results to a node, then
-- done(). _whyLoaded is set at once so whyTooltip() asks only once.
local function applyWhy(node, done)
    node._whyLoaded = true
    arkExec("POST", "/config/show-why", {path = node.fullPath}, function(why)
        if type(why) == "table" then
            node.state = why.status or "unresolved"
            node.whyPatterns = why.patterns and table.concat(why.patterns, ", ") or ""
            node.whySources = why.sources and table.concat(why.sources, ", ") or ""
            node.whyConflict = why.conflict or false
        end
        if done then done() end
    end)
end

-- Helper: a source's own include or exclude list from `ark config`. Each is
-- a PatternSpec, {Replace, Add}: replace the defaults or extend them, never
-- both. As in Go's appendToPatternSpec, Add is the form in use when it has
-- patterns, else Replace. A plain list (the older shape) is taken as is.
local function patternList(spec)
    if type(spec) ~= "table" then return {} end
    if spec[1] ~= nil then return spec end
    local add = spec.Add or spec.add
    if type(add) == "table" and #add > 0 then return add end
    local replace = spec.Replace or spec.replace
    if type(replace) == "table" then return replace end
    return {}
end

-- Helper: build the pattern string for a node (appends / for dirs, /** for dir includes)
local function nodePattern(node, mode)
    if mode == "include" and node.isDir then
        return node.relPath .. "/**"
    elseif node.isDir then
        return node.relPath .. "/"
    else
        return node.relPath
    end
end

------------------------------------------------------------------------
-- Ark (root shell — routes between Searching, Messaging, Curation,
-- and Luhmann views)
------------------------------------------------------------------------

Ark = session:prototype("Ark", {
    _viewMode = "searching",
    _searching = EMPTY,
    _messaging = EMPTY,
    _curation = EMPTY,
    _luhmann = EMPTY,
})

function Ark:new(instance)
    instance = session:create(Ark, instance)
    instance._searching = Searching:new()
    instance._messaging = Messaging:new()
    instance._curation = Curation:new()
    instance._luhmann = Luhmann:new()
    return instance
end

function Ark:currentView()
    if self._viewMode == "messaging" then
        return self._messaging
    elseif self._viewMode == "curation" then
        return self._curation
    elseif self._viewMode == "luhmann" then
        return self._luhmann
    end
    return self._searching
end

function Ark:showSearching()
    self._viewMode = "searching"
end

function Ark:showMessaging()
    self._viewMode = "messaging"
    self._messaging:refresh()
end

function Ark:showCuration()
    self._viewMode = "curation"
    self._curation:onViewOpen()
end

function Ark:showLuhmann()
    self._viewMode = "luhmann"
    -- Fresh mount + probe on every entry: the element stops probing once
    -- it announces asleep, so re-entering the view must not trust stale state.
    self._luhmann:wake()
end

-- Public entry point for "Curate this chunk" gestures. Always-add,
-- never-flip: the pin lands on top of the workspace and the user
-- stays where they are.
function Ark:curate(chunkID, fileID, path)
    self._curation:curate(chunkID, fileID, path)
end

function Ark:mutate()
    if self._searching == nil then
        self._searching = Searching:new()
    end
    if self._messaging == nil then
        self._messaging = Messaging:new()
    end
    if self._curation == nil then
        self._curation = Curation:new()
    end
    if self._luhmann == nil then
        self._luhmann = Luhmann:new()
    end
end

------------------------------------------------------------------------
-- Ark.Luhmann (terminal on the ark-hosted Luhmann session — the in-app
-- counterpart of `ark luhmann attach`; worked example:
-- install/html/luhmann-terminal.html)
------------------------------------------------------------------------

-- The launch publication (R3326): one tmp:// document, replaced per launch.
local LUHMANN_LAUNCH_DOC = "tmp://luhmann/launch.md"
local LUHMANN_PUBSUB_SESSION = "luhmann"
local TAG_LUHMANN_HOSTED = "luhmann-hosted"
local TAG_LUHMANN_LAUNCH_FAILED = "luhmann-launch-failed"
local TAG_LUHMANN_SETUP = "luhmann-setup"  -- the setup page, on a CLI failure

Ark.Luhmann = session:prototype("Ark.Luhmann", {
    termStatus = "connecting",  -- element state: connecting|connected|waiting|asleep
    termSession = "",
    termAttempt = 0,
    statusBridge = "",          -- JS→Lua bridge: JSON {state, session, attempt}
    confirmOpen = false,
    stopConfirmOpen = false,
    setupOpen = false,          -- setup dialog (CLI missing or signed out)
    setupReason = "",
    setupURL = "",
    _failedUI = false,          -- last failure was our launch (survives batches)
    _launching = false,         -- a launch the app started, awaiting its outcome
    _uiLaunch = false,          -- a UI launch awaiting its @luhmann-hosted id
    _uiSession = "",            -- session id of the launch this app started
    _lastHosted = false,        -- hosted() as syncHosted() last saw it
    _mountNonce = 1,
})
Luhmann = Ark.Luhmann

function Luhmann:new(instance)
    instance = session:create(Luhmann, instance)
    mcp.onpublish(LUHMANN_PUBSUB_SESSION, function(events)
        instance:onLaunchEvent(events)
    end)
    mcp.subscribe(LUHMANN_PUBSUB_SESSION, { tag = TAG_LUHMANN_HOSTED,
        filterFiles = { LUHMANN_LAUNCH_DOC } })
    mcp.subscribe(LUHMANN_PUBSUB_SESSION, { tag = TAG_LUHMANN_LAUNCH_FAILED,
        filterFiles = { LUHMANN_LAUNCH_DOC } })
    mcp.subscribe(LUHMANN_PUBSUB_SESSION, { tag = TAG_LUHMANN_SETUP,
        filterFiles = { LUHMANN_LAUNCH_DOC } })
    return instance
end

-- Whether a session is hosted, and its id, from Go (sys.luhmannStatus).
function Luhmann:status()
    if sys == nil or sys.luhmannStatus == nil then return false, "" end
    local ok, hosted, sid = pcall(sys.luhmannStatus)
    if not ok then return false, "" end
    return hosted == true, sid or ""
end

function Luhmann:hosted()
    local hosted = self:status()
    return hosted
end

-- Pubsub callback for the launch publication. The callback is itself an
-- event-loop cycle, so hosted() re-reads with it.
function Luhmann:onLaunchEvent(events)
    if type(events) ~= "table" then return end
    local failure, setup
    for _, e in ipairs(events) do
        if e.tag == TAG_LUHMANN_HOSTED then
            -- Not _launching: syncHosted() clears that as soon as hosted flips,
            -- which is before this event brings the session id.
            if self._uiLaunch then self._uiSession = e.value or "" end
            self._uiLaunch = false
            self._launching = false
        elseif e.tag == TAG_LUHMANN_LAUNCH_FAILED then
            failure = e.value or "unknown reason"
        elseif e.tag == TAG_LUHMANN_SETUP then
            setup = e.value or ""
        end
    end
    if failure or setup then self:onLaunchFailed(failure, setup) end
end

-- A failed launch; either argument may be nil. The publish order of the two
-- tags is not fixed and they may arrive in separate batches, so _failedUI
-- carries "this was our launch" over to a setup URL that comes second.
function Luhmann:onLaunchFailed(failure, setup)
    local ours = self._uiLaunch or self._failedUI
    self._uiLaunch = false
    self._launching = false
    self._failedUI = ours
    if failure then self.setupReason = failure end
    if setup and ours then
        self.setupURL = setup
        self.setupOpen = true
        self._failedUI = false
    elseif failure and not self.setupOpen then
        mcp:notify("Luhmann did not launch: " .. failure, "warning")
    end
end

function Luhmann:closeSetup()
    self.setupOpen = false
end

-- Bound ?priority=high in the DEFAULT viewdef: when the hosted state changes
-- (a launch or stop from anywhere), re-mount the terminal so the view follows.
function Luhmann:syncHosted()
    local hosted = self:hosted()
    if hosted ~= self._lastHosted then
        self._lastHosted = hosted
        if hosted then self._launching = false end
        self:wake()
    end
end

-- <ark-search>'s hunt attribute: bloodhound is offered only while Luhmann runs.
function Luhmann:huntAttr()
    return self:hosted() and "on" or "off"
end

-- <ark-search>'s mode attribute: bloodhound while the session this app
-- launched runs, "" (which the element ignores) otherwise. It changes only on a
-- UI launch and a stop, so a mode the user picks afterwards stands.
function Luhmann:searchModeAttr()
    local hosted, sid = self:status()
    if hosted and sid ~= "" and sid == self._uiSession then return "bloodhound" end
    return ""
end

-- This object, for rendering in the CONTROL namespace (the Luhmann view's
-- strip renders its own object there).
function Luhmann:control()
    return self
end

-- The element takes no attributes; the nonce comment exists only so wake()
-- changes this value, re-mounting the element for a fresh probe.
function Luhmann:terminalHtml()
    return '<luhmann-terminal></luhmann-terminal><!-- mount ' .. self._mountNonce .. ' -->'
end

function Luhmann:wake()
    self.termStatus = "connecting"
    self.termSession = ""
    self.termAttempt = 0
    self._mountNonce = self._mountNonce + 1
end

-- Bridge trigger (bound with ?priority=high): drain the status event
-- pushed by the viewdef's document listener.
function Luhmann:processStatus()
    if self.statusBridge == "" then return end
    local ok, detail = pcall(json.decode, self.statusBridge)
    self.statusBridge = ""
    if not ok or type(detail) ~= "table" then return end
    self.termStatus = detail.state or "connecting"
    self.termSession = detail.session or ""
    self.termAttempt = detail.attempt or 0
end

function Luhmann:reconnecting()
    return self.termStatus == "waiting"
end

function Luhmann:statusText()
    if self._launching then return "Luhmann: launching…" end
    local hosted, sid = self:status()
    if not hosted then return "Luhmann: asleep" end
    if self:reconnecting() then
        return "Luhmann: reconnecting (attempt " .. self.termAttempt .. ")"
    end
    if sid ~= "" then return "Luhmann: awake (session " .. sid:sub(1, 8) .. "…)" end
    return "Luhmann: awake"
end

function Luhmann:lampColor()
    if self._launching then return "var(--term-text-dim, #8888a0)" end
    if not self:hosted() then return "var(--term-text-muted, #6a6a80)" end
    if self:reconnecting() then return "var(--term-warning, #d29922)" end
    return "var(--term-success, #3fb950)"
end

function Luhmann:canLaunch()
    return not self._launching and not self:hosted()
end

function Luhmann:canStop()
    return self:hosted()
end

function Luhmann:hideLaunch()
    return not self:canLaunch()
end

function Luhmann:hideStop()
    return not self:canStop()
end

function Luhmann:openLaunchConfirm()
    self.confirmOpen = true
end

function Luhmann:cancelLaunch()
    self.confirmOpen = false
end

-- A user click, so R3114 (never start a paid session unbidden) holds.
function Luhmann:confirmLaunch()
    self.confirmOpen = false
    if sys == nil or sys.luhmannLaunch == nil then
        mcp:notify("Launching is not available yet; try again in a moment.", "warning")
        return
    end
    self._failedUI = false
    self.setupReason = ""
    self._launching = true
    self._uiLaunch = true
    local pok, ok, err = pcall(sys.luhmannLaunch)
    if not pok then ok, err = false, ok end
    if not ok then
        self._launching = false
        self._uiLaunch = false
        mcp:notify("Luhmann did not launch: " .. tostring(err), "warning")
    end
end

function Luhmann:openStopConfirm()
    self.stopConfirmOpen = true
end

function Luhmann:cancelStop()
    self.stopConfirmOpen = false
end

function Luhmann:confirmStop()
    self.stopConfirmOpen = false
    if sys == nil or sys.luhmannStop == nil then
        mcp:notify("Stopping is not available yet; try again in a moment.", "warning")
        return
    end
    local ok, started, err = pcall(sys.luhmannStop)
    if not ok then err = started end
    if not (ok and started) then
        mcp:notify("Luhmann did not stop: " .. tostring(err), "warning")
    end
end

------------------------------------------------------------------------
-- Ark.Searching (index manager + full-text search)
------------------------------------------------------------------------

Ark.Searching = session:prototype("Ark.Searching", {
    _sources = EMPTY,
    selectedSource = EMPTY,
    showAddForm = false,
    newDir = "",
    _dbPath = DB_PATH,
    _serverRunning = false,
    _statusCounts = EMPTY,
    -- Display grouping
    _displayItems = EMPTY,
    _projects = EMPTY,
    _dataSources = EMPTY,
    -- Project search panel
    _projectSearchOpen = false,
    _projectSearchQuery = "",
    _projectCandidates = EMPTY,
    -- Pattern editing
    _showPatterns = false,
})
Searching = Ark.Searching

Ark.Source = session:prototype("Ark.Source", {
    dir = "",
    strategy = "",
    includedCount = 0,
    excludedCount = 0,
    unresolvedCount = 0,
    _visibleNodes = EMPTY,
    _nodeMap = EMPTY,
    _loaded = false,
    _loading = false,
    _searchIncluded = true,
    -- Pattern editing
    _includePatterns = EMPTY,
    _excludePatterns = EMPTY,
    includeText = "",
    excludeText = "",
    _patternError = "",
})
local Source = Ark.Source

Ark.Project = session:prototype("Ark.Project", {
    name = "",
    slug = "",
    _fileSource = EMPTY,
    _claudeSource = EMPTY,
    _resolvedPath = "",
    filesOn = true,
    memoryOn = true,
    chatsOn = false,
    _hasFiles = false,
    _hasMemory = false,
    _hasChats = false,
})
local Project = Ark.Project

Ark.DataSource = session:prototype("Ark.DataSource", {
    _source = EMPTY,
    dataOn = true,
    name = "",
    _dir = "",
})
local DataSource = Ark.DataSource

Ark.ProjectCandidate = session:prototype("Ark.ProjectCandidate", {
    slug = "",
    name = "",
    _resolvedPath = "",
    selected = false,
    _wasConfigured = false,
})
local ProjectCandidate = Ark.ProjectCandidate

Ark.Node = session:prototype("Ark.Node", {
    name = "",
    relPath = "",
    fullPath = "",
    isDir = false,
    state = "unresolved",
    depth = 0,
    expanded = false,
    _childrenLoaded = false,
    isMissing = false,
    whyPatterns = "",
    whySources = "",
    whyConflict = false,
    _whyLoaded = false,
    hasIgnoreFile = false,
    honorIgnore = true,
    exceptionPattern = "",
})
local Node = Ark.Node

------------------------------------------------------------------------
-- Ark methods
------------------------------------------------------------------------

function Searching:mutate()
    if self._displayItems == nil then
        self._displayItems = {}
        self._projects = {}
        self._dataSources = {}
        self:buildDisplayItems()
    end
    if self._projectCandidates == nil then
        self._projectCandidates = {}
    end
end

function Searching:new(instance)
    instance = session:create(Searching, instance)
    instance._sources = instance._sources or {}
    instance._statusCounts = instance._statusCounts or {}
    instance:loadConfig()
    mcp.onpublish(CONFIG_PUBSUB_SESSION, function(events)
        instance:onConfigChanged(events)
    end)
    mcp.subscribe(CONFIG_PUBSUB_SESSION, { tag = TAG_CONFIG_CHANGED,
        filterFiles = { CONFIG_DOC_PATH } })
    return instance
end

-- Pubsub callback: a config change outside the app (hand edit, terminal
-- CLI) re-reads the source list. A selected source that is gone closes.
function Searching:onConfigChanged(events)
    if type(events) ~= "table" then return end
    for _, e in ipairs(events) do
        if e.tag == TAG_CONFIG_CHANGED then
            self:loadConfig(function()
                for _, s in ipairs(self._sources) do
                    if s == self.selectedSource then return end
                end
                self.selectedSource = nil
            end)
            return
        end
    end
end

-- The shared Luhmann state, shown left of the search bar (CONTROL namespace).
function Searching:luhmann()
    return ark and ark._luhmann
end

-- Re-read the config off the session and rebuild the source list, then
-- done() (also when the read fails).
function Searching:loadConfig(done)
    arkExec("GET", "/config", nil, function(cfg)
        if type(cfg) == "table" then
            self:applyConfig(cfg)
        end
        if done then done() end
    end)
end

function Searching:applyConfig(cfg)
    -- Rebuild sources from config
    local oldSources = {}
    for _, s in ipairs(self._sources or {}) do
        oldSources[s.dir] = s
    end

    self._sources = {}
    local sources = cfg.Sources or cfg.sources or {}
    for _, src in ipairs(sources) do
        local dir = src.Dir or src.dir or ""
        local strategy = src.Strategy or src.strategy or ""
        local inc = patternList(src.Include or src.include)
        local exc = patternList(src.Exclude or src.exclude)
        local fromGlob = src.FromGlob or src.from_glob or ""

        -- Reuse existing Source to preserve loaded state
        local existing = oldSources[dir]
        if existing then
            existing.strategy = strategy
            existing._includePatterns = inc
            existing._excludePatterns = exc
            existing._fromGlob = fromGlob
            existing.includeText = table.concat(inc, "\n")
            existing.excludeText = table.concat(exc, "\n")
            table.insert(self._sources, existing)
        else
            local s = session:create(Source)
            s.dir = dir
            s.strategy = strategy
            s._visibleNodes = {}
            s._nodeMap = {}
            s._includePatterns = inc
            s._excludePatterns = exc
            s._fromGlob = fromGlob
            s.includeText = table.concat(inc, "\n")
            s.excludeText = table.concat(exc, "\n")
            table.insert(self._sources, s)
        end
    end

    self:checkServer()
    self:buildDisplayItems()
end

function Searching:refresh()
    arkSeq({{"POST", "/scan"}, {"POST", "/refresh", {}}}, nil, function()
        self:loadConfig(function()
            if self.selectedSource and self.selectedSource._loaded then
                self.selectedSource._loaded = false
                self.selectedSource:loadRootNodes()
            end
        end)
    end)
end

function Searching:selectSource(source)
    if self.selectedSource == source then
        self.selectedSource = nil
        return
    end
    self.selectedSource = source
    self.showAddForm = false
    if not source._loaded and not source._loading then
        source:loadRootNodes()
    end
end

function Searching:deselectSource()
    self.selectedSource = nil
end

function Searching:openAddForm()
    self.showAddForm = true
end

function Searching:cancelAddForm()
    self.showAddForm = false
    self.newDir = ""
end

function Searching:addSource()
    if self.newDir == "" then return end
    local dir = self.newDir
    arkExec("POST", "/config/add-source", {dir = dir}, function()
        self:loadConfig(function()
            -- Select the newly added source
            for _, s in ipairs(self._sources) do
                -- Match by expanded home path or original
                if s.dir == dir or s.dir:match(dir:gsub("~/", "")) then
                    self:selectSource(s)
                    break
                end
            end
        end)
    end)
    self:cancelAddForm()
end

function Searching:removeSource()
    if not self.selectedSource then return end
    arkExec("POST", "/config/remove-source", {dir = self.selectedSource.dir}, function()
        self:loadConfig()
    end)
    self.selectedSource = nil
end

function Searching:saveSelectedPatterns()
    local source = self.selectedSource
    if not source then return end
    source:savePatterns(function()
        if (source._patternError or "") == "" then
            mcp:notify("Patterns saved", "success")
        else
            mcp:notify("Pattern errors: " .. source._patternError, "danger")
        end
    end)
end

function Searching:togglePatterns()
    self._showPatterns = not self._showPatterns
end

function Searching:hidePatterns()
    return not self._showPatterns or not self.selectedSource
end

function Searching:collapseResolved()
    if not self.selectedSource then return end
    local nodes = self.selectedSource._visibleNodes
    -- Iterate backwards to safely remove descendants
    local i = 1
    while i <= #nodes do
        local node = nodes[i]
        if node.isDir and node.expanded and (node.state == "included" or node.state == "excluded") then
            node:collapse()
        else
            i = i + 1
        end
    end
end

function Searching:checkServer()
    -- The app runs inside the server, so a status reply means it is running
    arkExec("GET", "/status", nil, function(st)
        self._serverRunning = type(st) == "table"
        if not self._serverRunning then return end
        self._statusCounts = {
            included = tonumber(st.files) or 0,
            stale = tonumber(st.stale) or 0,
            missing = 0, -- the server no longer reports missing files
            unresolved = tonumber(st.unresolved) or 0,
        }
    end)
end

function Searching:visibleNodes()
    if self.selectedSource then
        return self.selectedSource._visibleNodes or {}
    end
    return {}
end

function Searching:showSourceDetail()
    return self.selectedSource ~= nil and not self.showAddForm
end

function Searching:sourceHeaderText()
    if self.selectedSource then return compressPath(self.selectedSource.dir) end
    return ""
end

function Searching:sourceHeaderFullPath()
    if self.selectedSource then return self.selectedSource.dir end
    return ""
end

function Searching:statusText()
    local c = self._statusCounts or {}
    return string.format("✓ %d  |  ✗ %d  |  ? %d  |  👻 %d",
        c.included or 0, c.stale or 0, c.unresolved or 0, c.missing or 0)
end

function Searching:serverStatusText()
    if self._serverRunning then return "●" end
    return "○"
end


------------------------------------------------------------------------
-- Slug resolution: find real directory name from Claude project slug
------------------------------------------------------------------------

-- Resolve a Claude project slug to a human-readable project name.
-- The slug encodes a path with / replaced by -, which is ambiguous when
-- directory names contain hyphens. We resolve by walking the filesystem.
-- Returns name, resolvedPath
local function resolveSlugName(slug)
    local homeSlug = "-" .. HOME:sub(2):gsub("/", "-") .. "-"
    local rest = slug
    if slug:sub(1, #homeSlug) == homeSlug then
        rest = slug:sub(#homeSlug + 1)
    elseif rest:sub(1, 1) == "-" then
        rest = rest:sub(2)
    end

    -- Handle double-dash (nested Claude project scope): take only before --
    local mainRest, scopeSuffix = rest:match("^([^%-].-)[%-][%-](.*)")
    mainRest = mainRest or rest

    -- Split on single hyphens
    local parts = {}
    for part in mainRest:gmatch("[^%-]+") do
        table.insert(parts, part)
    end
    if #parts == 0 then return rest end

    -- Walk from HOME, trying LONGEST match first at each step
    local current = HOME
    local i = 1
    while i <= #parts do
        local found = false
        -- Try longest combination first (most specific match)
        for j = #parts, i, -1 do
            local combined = table.concat(parts, "-", i, j)
            local candidate = current .. "/" .. combined
            if ui.isDir(candidate) then
                current = candidate
                i = j + 1
                found = true
                break
            end
        end
        if not found then
            -- Remaining unconsumed parts are the project name
            local remaining = table.concat(parts, "-", i)
            if scopeSuffix then remaining = remaining .. " (" .. scopeSuffix .. ")" end
            return remaining, current .. "/" .. remaining
        end
    end

    -- All parts consumed — last directory is the name
    local name = current:match("([^/]+)$")
    if scopeSuffix then name = (name or rest) .. " (" .. scopeSuffix .. ")" end
    if current == HOME then
        if mainRest:sub(1, 5) == "work-" then mainRest = mainRest:sub(6) end
        local n = mainRest
        if scopeSuffix then n = n .. " (" .. scopeSuffix .. ")" end
        return n, HOME .. "/" .. mainRest
    end
    return name or rest, current
end

------------------------------------------------------------------------
-- Project search panel
------------------------------------------------------------------------

function Searching:openProjectSearch()
    self._projectSearchOpen = true
    self._projectSearchQuery = ""
    self:scanProjectCandidates()
end

function Searching:closeProjectSearch()
    self._projectSearchOpen = false
    self._projectCandidates = {}
    self._projectSearchQuery = ""
end

function Searching:hideProjectSearch()
    return not self._projectSearchOpen
end

function Searching:scanProjectCandidates()
    local claudeDir = HOME .. "/.claude/projects"
    local entries = listDir(claudeDir)

    -- Collect existing project slugs
    local existingSlugs = {}
    for _, p in ipairs(self._projects or {}) do
        existingSlugs[p.slug] = true
    end

    local candidates = {}
    for _, entry in ipairs(entries) do
        if entry.isDir and entry.name:sub(1, 1) == "-" then
            local slug = entry.name
            local c = session:create(ProjectCandidate)
            c.slug = slug
            local name, resolvedPath = resolveSlugName(slug)
            c.name = name
            c._resolvedPath = resolvedPath or ""
            local configured = existingSlugs[slug] or false
            c.selected = configured
            c._wasConfigured = configured
            table.insert(candidates, c)
        end
    end

    table.sort(candidates, function(a, b) return a.name:lower() < b.name:lower() end)
    self._projectCandidates = candidates
end

function Searching:refreshProjectSearch()
    self:scanProjectCandidates()
end


function Searching:saveProjects()
    local claudeDir = HOME .. "/.claude/projects"
    local added, removed = 0, 0
    -- Every edit, in order; they run one after another below
    local ops = {}
    local function op(path, body) ops[#ops + 1] = {"POST", path, body} end

    for _, c in ipairs(self._projectCandidates or {}) do
        if c.selected and not c._wasConfigured then
            -- Newly selected: add sources
            op("/config/add-strategy", {pattern = "*.jsonl", strategy = "chat-jsonl"})
            op("/config/add-strategy", {pattern = "*.md", strategy = "markdown"})
            local dir = claudeDir .. "/" .. c.slug
            op("/config/add-source", {dir = dir})
            op("/config/add-include", {pattern = "*.jsonl", source = dir})
            op("/config/add-include", {pattern = "memory/*.md", source = dir})
            if c._resolvedPath ~= "" then
                op("/config/add-source", {dir = c._resolvedPath})
            end
            added = added + 1
        elseif not c.selected and c._wasConfigured then
            -- Deselected: remove sources
            local dir = claudeDir .. "/" .. c.slug
            op("/config/remove-source", {dir = dir})
            op("/remove", {patterns = {dir .. "/**"}})
            -- Remove file source if it was matched
            for _, p in ipairs(self._projects or {}) do
                if p.slug == c.slug and p._fileSource then
                    op("/config/remove-source", {dir = p._fileSource.dir})
                    break
                end
            end
            removed = removed + 1
        end
    end

    self:closeProjectSearch()
    arkSeq(ops, nil, function()
        self:loadConfig()
        if added > 0 or removed > 0 then
            local parts = {}
            if added > 0 then table.insert(parts, added .. " added") end
            if removed > 0 then table.insert(parts, removed .. " removed") end
            mcp:notify(table.concat(parts, ", "), "success")
        end
    end)
end

function Searching:hasProjectChanges()
    for _, c in ipairs(self._projectCandidates or {}) do
        if c.selected ~= c._wasConfigured then return true end
    end
    return false
end

function Searching:hideProjectSave()
    return not self:hasProjectChanges()
end

function Searching:projectNewCount()
    local n = 0
    for _, c in ipairs(self._projectCandidates or {}) do
        if c.selected and not c._wasConfigured then n = n + 1 end
    end
    return n
end

function Searching:projectRemovedCount()
    local n = 0
    for _, c in ipairs(self._projectCandidates or {}) do
        if not c.selected and c._wasConfigured then n = n + 1 end
    end
    return n
end

function Searching:projectSaveText()
    local added = self:projectNewCount()
    local removed = self:projectRemovedCount()
    if added == 0 and removed == 0 then return "No changes" end
    local parts = {}
    if added > 0 then table.insert(parts, added .. " new") end
    if removed > 0 then table.insert(parts, removed .. " removed") end
    return "Save · " .. table.concat(parts, ", ")
end

function Searching:projectSelectedCount()
    local n = 0
    for _, c in ipairs(self._projectCandidates or {}) do
        if c.selected then n = n + 1 end
    end
    return n
end

function Searching:projectSelectedHeader()
    return "Projects (" .. self:projectSelectedCount() .. ")"
end

function Searching:projectAvailableCount()
    local q = (self._projectSearchQuery or ""):lower()
    local n = 0
    for _, c in ipairs(self._projectCandidates or {}) do
        if not c.selected then
            if q == "" or c.name:lower():find(q, 1, true) or c.slug:lower():find(q, 1, true) then
                n = n + 1
            end
        end
    end
    return n
end

function Searching:projectAvailableHeader()
    return "Available (" .. self:projectAvailableCount() .. ")"
end

function Searching:projectCandidatesUpper()
    -- Upper section: selected OR was configured (the "result" view)
    local q = (self._projectSearchQuery or ""):lower()
    local results = {}
    for _, c in ipairs(self._projectCandidates or {}) do
        if c.selected or c._wasConfigured then
            if q == "" or c.name:lower():find(q, 1, true) or c.slug:lower():find(q, 1, true) then
                table.insert(results, c)
            end
        end
    end
    table.sort(results, function(a, b) return a.name:lower() < b.name:lower() end)
    return results
end

function Searching:projectCandidatesLower()
    -- Lower section: not selected AND not configured (purely available)
    local q = (self._projectSearchQuery or ""):lower()
    local results = {}
    for _, c in ipairs(self._projectCandidates or {}) do
        if not c.selected and not c._wasConfigured then
            if q == "" or c.name:lower():find(q, 1, true) or c.slug:lower():find(q, 1, true) then
                table.insert(results, c)
            end
        end
    end
    table.sort(results, function(a, b) return a.name:lower() < b.name:lower() end)
    return results
end

function Searching:upperSectionCount()
    local n = 0
    for _, c in ipairs(self._projectCandidates or {}) do
        if c.selected or c._wasConfigured then n = n + 1 end
    end
    return n
end

function Searching:hideUpperSection()
    return self:upperSectionCount() == 0
end

function Searching:hideAvailableSection()
    return self:projectAvailableCount() == 0
end

function Searching:resetProjectSelections()
    for _, c in ipairs(self._projectCandidates or {}) do
        c.selected = c._wasConfigured
    end
end

function Searching:hideProjectReset()
    return not self:hasProjectChanges()
end

------------------------------------------------------------------------
-- Display grouping: sources → projects + data sources
------------------------------------------------------------------------

function Searching:buildDisplayItems()
    local claudePrefix = HOME .. "/.claude/projects/"
    local claudeBySlug = {}   -- slug → Source
    local fileSources = {}    -- array of {dir, source}

    for _, src in ipairs(self._sources or {}) do
        if src.dir:sub(1, #claudePrefix) == claudePrefix then
            local rest = src.dir:sub(#claudePrefix + 1)
            if rest ~= "*" and rest ~= "" then
                claudeBySlug[rest] = src
            end
        else
            table.insert(fileSources, src)
        end
    end

    -- Build projects from Claude dirs
    local projects = {}
    local matchedFileDirs = {}

    for slug, claudeSrc in pairs(claudeBySlug) do
        local proj = session:create(Project)
        proj.slug = slug
        proj._claudeSource = claudeSrc
        proj._hasMemory = true
        proj._hasChats = true
        proj.memoryOn = true
        proj.chatsOn = false

        -- Match file source by converting dir → slug
        for _, fileSrc in ipairs(fileSources) do
            local testSlug = "-" .. fileSrc.dir:sub(2):gsub("/", "-")
            if testSlug == slug then
                proj._fileSource = fileSrc
                proj._hasFiles = true
                proj.filesOn = true
                matchedFileDirs[fileSrc.dir] = true
                break
            end
        end

        -- Name: from file source dir, or resolve slug via filesystem
        if proj._fileSource then
            proj.name = proj._fileSource.dir:match("([^/]+)$") or slug
            proj._resolvedPath = proj._fileSource.dir
        else
            local name, resolvedPath = resolveSlugName(slug)
            proj.name = name
            proj._resolvedPath = resolvedPath
        end

        table.insert(projects, proj)
    end

    table.sort(projects, function(a, b) return a.name:lower() < b.name:lower() end)

    -- Emacs-style disambiguation: name<parent> with escalation
    -- _resolvedPath was set during name resolution (the actual filesystem path)
    -- For file sources, use the known dir; otherwise keep the resolved path

    local function disambiguate(items)
        -- Group by name
        local groups = {}
        for _, p in ipairs(items) do
            groups[p.name] = groups[p.name] or {}
            table.insert(groups[p.name], p)
        end

        for name, group in pairs(groups) do
            if #group > 1 then
                -- Try parent directory at increasing depth until unique
                local depth = 1
                local resolved = false
                while not resolved and depth <= 5 do
                    local suffixes = {}
                    local allUnique = true
                    for _, p in ipairs(group) do
                        -- Walk up the path to get parent components
                        local parts = {}
                        for seg in p._resolvedPath:gmatch("[^/]+") do
                            table.insert(parts, seg)
                        end
                        -- Get 'depth' parent components above the project name
                        local suffix = {}
                        local nameIdx = #parts  -- last component is the name
                        for d = 1, depth do
                            local idx = nameIdx - d
                            if idx >= 1 then
                                table.insert(suffix, 1, parts[idx])
                            end
                        end
                        local key = table.concat(suffix, "/")
                        suffixes[p] = key
                        -- Check uniqueness
                        for _, other in ipairs(group) do
                            if other ~= p and suffixes[other] == key then
                                allUnique = false
                            end
                        end
                    end
                    if allUnique then
                        for _, p in ipairs(group) do
                            p.name = name .. "<" .. suffixes[p] .. ">"
                        end
                        resolved = true
                    end
                    depth = depth + 1
                end
                -- If still not unique after 5 levels, append slug hash
                if not resolved then
                    for _, p in ipairs(group) do
                        p.name = name .. "<" .. p.slug:sub(-8) .. ">"
                    end
                end
            end
        end
    end

    disambiguate(projects)

    -- Re-sort after disambiguation
    table.sort(projects, function(a, b) return a.name:lower() < b.name:lower() end)

    -- Data sources: unmatched file sources
    local dataSources = {}
    for _, fileSrc in ipairs(fileSources) do
        if not matchedFileDirs[fileSrc.dir] then
            local ds = session:create(DataSource)
            ds._source = fileSrc
            ds._dir = fileSrc.dir
            ds.name = compressPath(fileSrc.dir)
            ds.dataOn = true
            table.insert(dataSources, ds)
        end
    end

    table.sort(dataSources, function(a, b) return a.name:lower() < b.name:lower() end)

    -- Preserve existing filter states on rebuild
    if self._projects then
        local oldBySlug = {}
        for _, p in ipairs(self._projects) do oldBySlug[p.slug] = p end
        for _, p in ipairs(projects) do
            local old = oldBySlug[p.slug]
            if old then
                p.filesOn = old.filesOn
                p.memoryOn = old.memoryOn
                p.chatsOn = old.chatsOn
            end
        end
    end
    if self._dataSources then
        local oldByDir = {}
        for _, d in ipairs(self._dataSources) do oldByDir[d._dir] = d end
        for _, ds in ipairs(dataSources) do
            local old = oldByDir[ds._dir]
            if old then ds.dataOn = old.dataOn end
        end
    end

    self._projects = projects
    self._dataSources = dataSources

    -- Combined display list: projects first, then data
    self._displayItems = {}
    for _, p in ipairs(projects) do
        table.insert(self._displayItems, p)
    end
    for _, d in ipairs(dataSources) do
        table.insert(self._displayItems, d)
    end
end

------------------------------------------------------------------------
-- Filter bar: tri-state toggles, solo, reset, invert
------------------------------------------------------------------------

-- Compute tri-state for a filter type: "on", "off", "mixed"
function Searching:computeFilterState(filterType)
    local allOn, allOff = true, true
    local hasItems = false

    if filterType == "data" then
        for _, d in ipairs(self._dataSources or {}) do
            hasItems = true
            if d.dataOn then allOff = false else allOn = false end
        end
    else
        for _, p in ipairs(self._projects or {}) do
            if filterType == "project" and p._hasFiles then
                hasItems = true
                if p.filesOn then allOff = false else allOn = false end
            elseif filterType == "memory" and p._hasMemory then
                hasItems = true
                if p.memoryOn then allOff = false else allOn = false end
            elseif filterType == "chats" and p._hasChats then
                hasItems = true
                if p.chatsOn then allOff = false else allOn = false end
            end
        end
    end

    if not hasItems then return "off" end
    if allOn then return "on"
    elseif allOff then return "off"
    else return "mixed" end
end

-- Generic toggle: mixed/off → on, on → off
local function nextToggleState(state)
    if state == "on" then return false end
    return true  -- mixed or off → on
end

function Searching:toggleFilterData()
    local newVal = nextToggleState(self:computeFilterState("data"))
    for _, d in ipairs(self._dataSources or {}) do
        d.dataOn = newVal
    end
    self:refilterSearch()
end

function Searching:toggleFilterProject()
    local newVal = nextToggleState(self:computeFilterState("project"))
    for _, p in ipairs(self._projects or {}) do
        if p._hasFiles then p.filesOn = newVal end
    end
    self:refilterSearch()
end

function Searching:toggleFilterMemory()
    local newVal = nextToggleState(self:computeFilterState("memory"))
    for _, p in ipairs(self._projects or {}) do
        if p._hasMemory then p.memoryOn = newVal end
    end
    self:refilterSearch()
end

function Searching:toggleFilterChats()
    local newVal = nextToggleState(self:computeFilterState("chats"))
    for _, p in ipairs(self._projects or {}) do
        if p._hasChats then p.chatsOn = newVal end
    end
    self:refilterSearch()
end

-- Solo: double-click turns only this type on, all others off
function Searching:soloFilterData()
    for _, d in ipairs(self._dataSources or {}) do d.dataOn = true end
    for _, p in ipairs(self._projects or {}) do
        p.filesOn = false; p.memoryOn = false; p.chatsOn = false
    end
    self:refilterSearch()
end

function Searching:soloFilterProject()
    for _, d in ipairs(self._dataSources or {}) do d.dataOn = false end
    for _, p in ipairs(self._projects or {}) do
        p.filesOn = p._hasFiles; p.memoryOn = false; p.chatsOn = false
    end
    self:refilterSearch()
end

function Searching:soloFilterMemory()
    for _, d in ipairs(self._dataSources or {}) do d.dataOn = false end
    for _, p in ipairs(self._projects or {}) do
        p.filesOn = false; p.memoryOn = p._hasMemory; p.chatsOn = false
    end
    self:refilterSearch()
end

function Searching:soloFilterChats()
    for _, d in ipairs(self._dataSources or {}) do d.dataOn = false end
    for _, p in ipairs(self._projects or {}) do
        p.filesOn = false; p.memoryOn = false; p.chatsOn = p._hasChats
    end
    self:refilterSearch()
end

-- Reset: project ON, memory ON, data ON, chats OFF
function Searching:resetFilters()
    for _, p in ipairs(self._projects or {}) do
        p.filesOn = p._hasFiles
        p.memoryOn = p._hasMemory
        p.chatsOn = false
    end
    for _, d in ipairs(self._dataSources or {}) do
        d.dataOn = true
    end
    self:refilterSearch()
end

-- Invert all filters
function Searching:invertFilters()
    for _, p in ipairs(self._projects or {}) do
        if p._hasFiles then p.filesOn = not p.filesOn end
        if p._hasMemory then p.memoryOn = not p.memoryOn end
        if p._hasChats then p.chatsOn = not p.chatsOn end
    end
    for _, d in ipairs(self._dataSources or {}) do
        d.dataOn = not d.dataOn
    end
    self:refilterSearch()
end

-- No-op: element picks up new sidebar filters on next search via JS bridge
function Searching:refilterSearch()
end

-- Filter bar icon methods (filled = on, outline = off/mixed)
function Searching:filterDataIcon()
    return self:computeFilterState("data") == "off" and "file-earmark" or "file-earmark-fill"
end
function Searching:filterProjectIcon()
    return self:computeFilterState("project") == "off" and "folder" or "folder-fill"
end
function Searching:filterMemoryIcon()
    return self:computeFilterState("memory") == "off" and "lightbulb" or "lightbulb-fill"
end
function Searching:filterChatsIcon()
    return self:computeFilterState("chats") == "off" and "chat" or "chat-fill"
end

-- Filter bar boolean methods for ui-class bindings
function Searching:filterDataIsOn() return self:computeFilterState("data") == "on" end
function Searching:filterDataIsMixed() return self:computeFilterState("data") == "mixed" end
function Searching:filterProjectIsOn() return self:computeFilterState("project") == "on" end
function Searching:filterProjectIsMixed() return self:computeFilterState("project") == "mixed" end
function Searching:filterMemoryIsOn() return self:computeFilterState("memory") == "on" end
function Searching:filterMemoryIsMixed() return self:computeFilterState("memory") == "mixed" end
function Searching:filterChatsIsOn() return self:computeFilterState("chats") == "on" end
function Searching:filterChatsIsMixed() return self:computeFilterState("chats") == "mixed" end

-- Tooltip text for filter buttons
function Searching:filterDataTooltip()
    return "Data sources (" .. self:computeFilterState("data") .. ") — double-click to solo"
end
function Searching:filterProjectTooltip()
    return "Project files (" .. self:computeFilterState("project") .. ") — double-click to solo"
end
function Searching:filterMemoryTooltip()
    return "Memories (" .. self:computeFilterState("memory") .. ") — double-click to solo"
end
function Searching:filterChatsTooltip()
    return "Chat logs (" .. self:computeFilterState("chats") .. ") — double-click to solo"
end

-- Build sidebar filter arrays as JSON for the <ark-search> JS bridge.
-- Returns a JSON string with filter_files and exclude_files arrays
-- derived from sidebar source buttons and per-source toggles.
function Searching:searchFiltersJSON()
    local filter_files = {}
    local exclude_files = {}

    -- Source filter: uses filter_files when any source needs sub-filtering,
    -- otherwise uses exclude_files for fully disabled sources.
    local hasPartial = false

    for _, p in ipairs(self._projects or {}) do
        if p._claudeSource then
            if (p.memoryOn and not p.chatsOn) or (p.chatsOn and not p.memoryOn) then
                hasPartial = true
                break
            end
        end
    end

    if hasPartial then
        for _, p in ipairs(self._projects or {}) do
            if p._fileSource and p.filesOn then
                table.insert(filter_files, p._fileSource.dir .. "/**")
            end
            if p._claudeSource then
                local cdir = p._claudeSource.dir
                if p.memoryOn and p.chatsOn then
                    table.insert(filter_files, cdir .. "/**")
                elseif p.memoryOn then
                    table.insert(filter_files, cdir .. "/memory/**")
                elseif p.chatsOn then
                    table.insert(filter_files, cdir .. "/**")
                    table.insert(exclude_files, cdir .. "/memory/**")
                end
            end
        end
        for _, d in ipairs(self._dataSources or {}) do
            if d.dataOn then
                table.insert(filter_files, d._source.dir .. "/**")
            end
        end
    else
        for _, p in ipairs(self._projects or {}) do
            if p._fileSource and not p.filesOn then
                table.insert(exclude_files, p._fileSource.dir .. "/**")
            end
            if p._claudeSource then
                if not p.memoryOn and not p.chatsOn then
                    table.insert(exclude_files, p._claudeSource.dir .. "/**")
                end
            end
        end
        for _, d in ipairs(self._dataSources or {}) do
            if not d.dataOn then
                table.insert(exclude_files, d._source.dir .. "/**")
            end
        end
    end

    return json.encode({filter_files = filter_files, exclude_files = exclude_files})
end

------------------------------------------------------------------------
-- Source methods
------------------------------------------------------------------------

function Source:displayDir()
    return compressPath(self.dir)
end

function Source:selectMe()
    if searching._filterClicked then
        searching._filterClicked = false
        return
    end
    searching:selectSource(self)
end

function Source:isSelected()
    return self == searching.selectedSource
end

function Source:countsText()
    return string.format("%d / %d / %d", self.includedCount, self.excludedCount, self.unresolvedCount)
end

function Source:loadRootNodes()
    self._loading = true
    self._visibleNodes = {}
    self._nodeMap = {}

    -- Single in-process call replaces listDir + N applyWhy subprocesses
    local nodes = mcp.listSource(self.dir, Node)
    local included, excluded, unresolved = 0, 0, 0

    for _, node in ipairs(nodes) do
        node.depth = 0
        node._whyLoaded = true
        self._nodeMap[node.relPath] = node
        table.insert(self._visibleNodes, node)
        if node.state == "included" then included = included + 1
        elseif node.state == "excluded" then excluded = excluded + 1
        else unresolved = unresolved + 1 end
    end

    self.includedCount = included
    self.excludedCount = excluded
    self.unresolvedCount = unresolved
    self._loaded = true
    self._loading = false
end


function Source:loadChildren(parentNode)
    if parentNode._childrenLoaded then return end

    -- Single in-process call for this directory level
    local entries = mcp.listSource(parentNode.fullPath, Node)
    local nodes = {}

    for _, node in ipairs(entries) do
        node.depth = parentNode.depth + 1
        node._whyLoaded = true
        self._nodeMap[node.relPath] = node
        table.insert(nodes, node)
    end

    -- Find parent index and insert children after it
    local parentIdx = nil
    for i, n in ipairs(self._visibleNodes) do
        if n == parentNode then
            parentIdx = i
            break
        end
    end

    if parentIdx then
        for j, node in ipairs(nodes) do
            table.insert(self._visibleNodes, parentIdx + j, node)
        end
    end

    parentNode._childrenLoaded = true
end

function Source:removeDescendants(parentNode)
    local parentIdx = nil
    for i, n in ipairs(self._visibleNodes) do
        if n == parentNode then
            parentIdx = i
            break
        end
    end
    if not parentIdx then return end

    local removeFrom = parentIdx + 1
    local removeTo = parentIdx
    for i = removeFrom, #self._visibleNodes do
        if self._visibleNodes[i].depth <= parentNode.depth then
            break
        end
        removeTo = i
    end

    for _ = removeFrom, removeTo do
        table.remove(self._visibleNodes, removeFrom)
    end
end

function Source:refreshCounts()
    local inc, exc, unr = 0, 0, 0
    for _, node in pairs(self._nodeMap) do
        if node.state == "included" then inc = inc + 1
        elseif node.state == "excluded" then exc = exc + 1
        else unr = unr + 1 end
    end
    self.includedCount = inc
    self.excludedCount = exc
    self.unresolvedCount = unr
end

function Source:removeMe()
    searching:removeSource()
end

function Source:isLoading()
    return self._loading
end

function Source:notLoading()
    return not self._loading
end

-- Parse textarea text into pattern list (one per line, skip blanks)
local function parsePatterns(text)
    local patterns = {}
    for line in (text or ""):gmatch("[^\n]+") do
        local trimmed = line:match("^%s*(.-)%s*$")
        if trimmed ~= "" then
            table.insert(patterns, trimmed)
        end
    end
    return patterns
end

-- Apply the edited pattern text as config edits, one after another, then
-- reload and call done(); _patternError holds any failures.
function Source:savePatterns(done)
    local newInc = parsePatterns(self.includeText)
    local newExc = parsePatterns(self.excludeText)
    local oldInc = self._includePatterns or {}
    local oldExc = self._excludePatterns or {}

    -- Build sets for diffing
    local oldIncSet, newIncSet = {}, {}
    for _, p in ipairs(oldInc) do oldIncSet[p] = true end
    for _, p in ipairs(newInc) do newIncSet[p] = true end

    local oldExcSet, newExcSet = {}, {}
    for _, p in ipairs(oldExc) do oldExcSet[p] = true end
    for _, p in ipairs(newExc) do newExcSet[p] = true end

    -- The pattern edits for this source, in order
    local ops = {}
    local function patternCmd(sub, p)
        ops[#ops + 1] = {"POST", "/config/" .. sub, {pattern = p, source = self.dir}}
    end

    -- Remove old includes not in new
    for _, p in ipairs(oldInc) do
        if not newIncSet[p] then
            patternCmd("remove-pattern", p)
        end
    end

    -- Remove old excludes not in new
    for _, p in ipairs(oldExc) do
        if not newExcSet[p] then
            patternCmd("remove-pattern", p)
        end
    end

    -- Add new includes not in old
    for _, p in ipairs(newInc) do
        if not oldIncSet[p] then
            patternCmd("add-include", p)
        end
    end

    -- Add new excludes not in old
    for _, p in ipairs(newExc) do
        if not oldExcSet[p] then
            patternCmd("add-exclude", p)
        end
    end

    -- Record each failed edit
    local errors = {}
    local function check(_, err)
        if err then table.insert(errors, err) end
    end

    arkSeq(ops, check, function()
        self._patternError = table.concat(errors, "\n")

        -- Reload to sync state
        searching:loadConfig()

        -- Refresh tree if loaded
        if self._loaded then
            self._loaded = false
            self:loadRootNodes()
        end
        if done then done() end
    end)
end


------------------------------------------------------------------------
-- Project methods
------------------------------------------------------------------------

function Project:selectMe()
    if not searching then return end
    if searching._filterClicked then
        searching._filterClicked = false
        return
    end
    local source = self._fileSource or self._claudeSource
    if source then
        searching:selectSource(source)
    end
end

function Project:isSelected()
    if not searching.selectedSource then return false end
    return searching.selectedSource == self._fileSource or searching.selectedSource == self._claudeSource
end

function Project:toggleFiles()
    searching._filterClicked = true
    if self._hasFiles then
        self.filesOn = not self.filesOn
        searching:refilterSearch()
    end
end

function Project:toggleMemory()
    searching._filterClicked = true
    if self._hasMemory then
        self.memoryOn = not self.memoryOn
        searching:refilterSearch()
    end
end

function Project:toggleChats()
    searching._filterClicked = true
    if self._hasChats then
        self.chatsOn = not self.chatsOn
        searching:refilterSearch()
    end
end

function Project:filesIcon()
    if not self._hasFiles then return "folder" end
    return self.filesOn and "folder-fill" or "folder"
end

function Project:memoryIcon()
    if not self._hasMemory then return "lightbulb" end
    return self.memoryOn and "lightbulb-fill" or "lightbulb"
end

function Project:chatsIcon()
    if not self._hasChats then return "chat" end
    return self.chatsOn and "chat-fill" or "chat"
end

function Project:filesIsOn()
    return self._hasFiles and self.filesOn
end
function Project:filesIsDisabled()
    return not self._hasFiles
end

function Project:memoryIsOn()
    return self._hasMemory and self.memoryOn
end
function Project:memoryIsDisabled()
    return not self._hasMemory
end

function Project:chatsIsOn()
    return self._hasChats and self.chatsOn
end
function Project:chatsIsDisabled()
    return not self._hasChats
end

function Project:filesTooltip()
    if not self._hasFiles then return "No file source configured" end
    return self.filesOn and "Files: included in search" or "Files: excluded from search"
end

function Project:memoryTooltip()
    if not self._hasMemory then return "No memory patterns configured" end
    return self.memoryOn and "Memory: included in search" or "Memory: excluded from search"
end

function Project:chatsTooltip()
    if not self._hasChats then return "No chat patterns configured" end
    return self.chatsOn and "Chats: included in search" or "Chats: excluded from search"
end

function Project:displayPath()
    if self._fileSource then
        return compressPath(self._fileSource.dir)
    end
    return compressPath(self._resolvedPath or "")
end

function Project:fullPath()
    if self._fileSource then return self._fileSource.dir end
    return self._resolvedPath or ""
end

function Project:removeMe()
    -- Open the project editor instead of removing directly
    searching:openProjectSearch()
end

------------------------------------------------------------------------
-- DataSource methods
------------------------------------------------------------------------

function DataSource:selectMe()
    if searching._filterClicked then
        searching._filterClicked = false
        return
    end
    if self._source then
        searching:selectSource(self._source)
    end
end

function DataSource:isSelected()
    return searching.selectedSource == self._source
end

function DataSource:toggleData()
    searching._filterClicked = true
    self.dataOn = not self.dataOn
    searching:refilterSearch()
end

function DataSource:dataIcon()
    return self.dataOn and "file-earmark-fill" or "file-earmark"
end

function DataSource:dataIsOn()
    return self.dataOn
end

function DataSource:dataTooltip()
    return self.dataOn and "Included in search" or "Excluded from search"
end

function DataSource:displayDir()
    return self.name
end

function DataSource:fullDir()
    return self._dir
end

function DataSource:removeMe()
    if searching.selectedSource == self._source then
        searching.selectedSource = nil
    end
    if self._source then
        arkExec("POST", "/config/remove-source", {dir = self._source.dir}, function()
            searching:loadConfig()
        end)
    else
        searching:loadConfig()
    end
end

------------------------------------------------------------------------
-- ProjectCandidate methods
------------------------------------------------------------------------

function ProjectCandidate:toggleSelect()
    self.selected = not self.selected
end

function ProjectCandidate:isSelected()
    return self.selected
end

function ProjectCandidate:isDeselected()
    return not self.selected
end

function ProjectCandidate:checkIcon()
    if self.selected then return "check-square-fill" end
    return "square"
end

function ProjectCandidate:isNew()
    return self.selected and not self._wasConfigured
end

function ProjectCandidate:hideNew()
    return not self:isNew()
end

function ProjectCandidate:isRemoved()
    return not self.selected and self._wasConfigured
end

function ProjectCandidate:hideRemoved()
    return not self:isRemoved()
end

function ProjectCandidate:displayPath()
    return compressPath(self._resolvedPath or "")
end

------------------------------------------------------------------------
-- Node methods
------------------------------------------------------------------------

function Node:toggle()
    if not self.isDir then return end
    if self.expanded then
        self:collapse()
    else
        self:expand()
    end
end

-- A file's /content page, opened by its name's link; nil (no link) for a
-- directory or a file /content cannot serve.
function Node:contentURL()
    if not self:isOpenable() then return nil end
    return (mcp.contentURL(self.fullPath))
end

function Node:isOpenable()
    return not self.isDir and self.state == "included" and not self.isMissing
end

function Node:expand()
    if not self.isDir or self.expanded then return end
    local source = searching.selectedSource
    if not source then return end
    source:loadChildren(self)
    self.expanded = true
end

function Node:collapse()
    if not self.isDir or not self.expanded then return end
    local source = searching.selectedSource
    if not source then return end
    source:removeDescendants(self)
    self._childrenLoaded = false
    self.expanded = false
end

function Node:cycleState()
    local source = searching.selectedSource
    if not source or self._cycling then return end

    local function edit(sub, pattern)
        return {"POST", "/config/" .. sub, {pattern = pattern, source = source.dir}}
    end
    local ops
    if self.state == "included" then
        -- Switch to excluded: remove current pattern, add exclude
        ops = {edit("remove-pattern", self.name), edit("add-exclude", nodePattern(self, "exclude"))}
    elseif self.state == "excluded" then
        -- Clear to unresolved: remove the exclude pattern
        ops = {edit("remove-pattern", nodePattern(self, "exclude"))}
    else
        -- Unresolved → included
        ops = {edit("add-include", nodePattern(self, "include"))}
    end

    -- Ignore further clicks until this one has re-classified the node
    self._cycling = true
    arkSeq(ops, nil, function()
        applyWhy(self, function()
            self._cycling = false
            source:refreshCounts()
        end)
    end)
end

function Node:stateIcon()
    if self.state == "included" then return "✓" end
    if self.state == "excluded" then return "✗" end
    return "?"
end

function Node:stateIncluded()
    return self.state == "included"
end

function Node:stateExcluded()
    return self.state == "excluded"
end

function Node:stateUnresolved()
    return self.state == "unresolved"
end

function Node:indentPx()
    return tostring(self.depth * 20) .. "px"
end

function Node:notExpandable()
    return not self.isDir
end

function Node:expandIcon()
    if self.expanded then return "▼" end
    return "▶"
end

function Node:showExpandIcon()
    return self.isDir
end

function Node:hideExpandIcon()
    return not self.isDir
end

function Node:whyTooltip()
    if not self._whyLoaded then
        self:loadWhy()
    end
    if self.whyPatterns == "" then
        return "No matching pattern"
    end
    local text = self.state:sub(1,1):upper() .. self.state:sub(2) .. " by: " .. self.whyPatterns
    if self.whySources ~= "" then
        text = text .. " (" .. self.whySources .. ")"
    end
    if self.whyConflict then
        text = text .. " — include wins conflict"
    end
    return text
end

function Node:loadWhy()
    applyWhy(self)
end

function Node:hasExceptions()
    return self.isDir and self.state ~= "unresolved"
end

function Node:noExceptions()
    return not self:hasExceptions()
end

function Node:reloadChildren()
    if self.expanded then
        self:collapse()
        self._childrenLoaded = false
        self:expand()
    end
end

function Node:applyException()
    if self.exceptionPattern == "" then return end
    local source = searching.selectedSource
    if not source then return end

    local pattern = self.relPath .. "/" .. self.exceptionPattern

    local sub = self.state == "included" and "add-exclude" or "add-include"
    arkExec("POST", "/config/" .. sub, {pattern = pattern, source = source.dir}, function()
        self:reloadChildren()
    end)
    self.exceptionPattern = ""
end

function Node:showIgnoreCheckbox()
    return self.isDir and self.hasIgnoreFile
end

function Node:hideIgnoreCheckbox()
    return not self:showIgnoreCheckbox()
end

function Node:toggleHonorIgnore()
    self.honorIgnore = not self.honorIgnore
    self:reloadChildren()
end

------------------------------------------------------------------------
-- Ark.Messaging (cross-project message dashboard)
------------------------------------------------------------------------

Ark.Messaging = session:prototype("Ark.Messaging", {
    _messages = EMPTY,
    _loading = false,
    _chips = EMPTY,       -- Ark.FilterChip[] — one per project
    _statusChips = EMPTY, -- Ark.StatusChip[] — one per status
    columns = EMPTY,      -- public: bound as data in viewdef, rebuilt on filter change
    _sortField = "date",  -- "date", "to", "from", "subject"
    _sortDesc = true,     -- true = descending (newest/Z first)
    _detail = EMPTY,      -- Ark.MessageDetail or nil
})
Messaging = Ark.Messaging

Ark.MessageColumn = session:prototype("Ark.MessageColumn", {
    status = "",
    count = 0,
    items = EMPTY,
})
MessageColumn = Ark.MessageColumn

-- Filter chip: one per project, cycles none → to → from → both → none
-- modes: "none", "to", "from", "both"
Ark.FilterChip = session:prototype("Ark.FilterChip", {
    project = "",
    mode = "all",      -- default: unfiltered (show all involving this project)
    matchCount = 0,
    toCount = 0,       -- messages where this project is the target
    fromCount = 0,     -- messages where this project is the sender
})
local FilterChip = Ark.FilterChip

function FilterChip:cycle()
    -- Build available states based on counts
    local states = {"all"}  -- unfiltered is always available
    if self.toCount > 0 then table.insert(states, "to") end
    if self.fromCount > 0 then table.insert(states, "from") end
    table.insert(states, "none")  -- deselected is always available
    -- Find current and advance
    for i, s in ipairs(states) do
        if s == self.mode then
            self.mode = states[(i % #states) + 1]
            if messaging then messaging:rebuildColumns() end
            return
        end
    end
    self.mode = "all"
    if messaging then messaging:rebuildColumns() end
end

function FilterChip:label()
    local counts = " " .. self.toCount .. "/" .. self.fromCount
    if self.mode == "all" or self.mode == "none" then
        return self.project .. counts
    end
    return self.mode .. ": " .. self.project .. counts
end

function FilterChip:chipClass()
    if self.mode == "none" then return "msg-chip msg-chip-inactive" end
    if self.matchCount == 0 then return "msg-chip msg-chip-empty" end
    return "msg-chip msg-chip-active"
end

-- Status chip: toggle column visibility
Ark.StatusChip = session:prototype("Ark.StatusChip", {
    status = "",
    visible = true,
    count = 0,
})
local StatusChip = Ark.StatusChip

local STATUS_LABELS = {
    open = "open",
    accepted = "accepted",
    ["in-progress"] = "in progress",
    future = "future",
    completed = "completed",
    denied = "denied",
}

local STATUS_CSS = {
    open = "msg-status-open",
    accepted = "msg-status-active",
    ["in-progress"] = "msg-status-active",
    future = "msg-status-future",
    completed = "msg-status-done",
    denied = "msg-status-denied",
}

function StatusChip:toggle()
    self.visible = not self.visible
    if messaging then messaging:rebuildColumns() end
end

function StatusChip:label()
    return (STATUS_LABELS[self.status] or self.status) .. " " .. self.count
end

function StatusChip:chipClass()
    local base = "msg-schip"
    local color = STATUS_CSS[self.status] or ""
    if not self.visible then return base .. " msg-schip-hidden " .. color end
    if self.count == 0 then return base .. " msg-schip-empty " .. color end
    return base .. " msg-schip-visible " .. color
end

-- Ark.Message represents a conversation: a request + optional response.
-- Column placement uses the request's @status (requester owns the issue).
Ark.Message = session:prototype("Ark.Message", {
    requestId = "",
    kind = "",          -- "request", "response", or "self"
    -- Request fields
    reqStatus = "",
    reqTo = "",
    reqFrom = "",
    reqSummary = "",
    reqPath = "",
    -- Response fields (empty if no response)
    respStatus = "",
    respTo = "",
    respFrom = "",
    respSummary = "",
    respPath = "",
    _hasResponse = false,
    -- Bookmark fields (populated from @response-handled / @request-handled)
    -- Empty until Go inbox plumbing lands; UI is ready for them.
    reqResponseHandled = "",   -- request's @response-handled value
    respRequestHandled = "",   -- response's @request-handled value
    statusDate = "",           -- @status-date for sorting ("1970-01-01" if missing)
})
Message = Ark.Message

-- Status rank for determining column placement (higher = more advanced)
local STATUS_RANK = {
    open = 1, future = 2, accepted = 3,
    ["in-progress"] = 4, completed = 5, done = 5, denied = 6,
}

function Messaging:new(instance)
    instance = session:create(Messaging, instance)
    instance._messages = {}
    instance._chips = {}
    instance._statusChips = {}
    instance.columns = {}
    return instance
end

function Messaging:mutate()
    if self._statusChips == nil then
        self._statusChips = {}
    end
    if self.columns == nil then
        self.columns = {}
    end
    if self._sortField == nil then
        self._sortField = "date"
        self._sortDesc = true
    end
    if self._chips == nil then
        self._chips = {}
        self:refresh()
    end
end

function Messaging:refresh()
    self._loading = true
    local entries = mcp.inbox(true)
    self._loading = false
    if not entries then
        self._messages = {}
        return
    end
    -- Group by requestId
    local byId = {}   -- requestId -> {request=entry, response=entry}
    local order = {}   -- preserve first-seen order
    for _, e in ipairs(entries) do
        local id = e.requestId or ""
        if id == "" then id = e.path end  -- fallback for untagged
        if not byId[id] then
            byId[id] = {}
            table.insert(order, id)
        end
        if e.kind == "response" then
            byId[id].response = e
        else
            byId[id].request = e
        end
    end
    -- Build merged Message objects
    local msgs = {}
    for _, id in ipairs(order) do
        local pair = byId[id]
        local m = session:create(Message)
        m.requestId = id
        local req = pair.request
        local resp = pair.response
        if req then
            m.kind = req.kind or "request"
            m.reqStatus = req.status
            m.reqTo = req.to
            m.reqFrom = req.from
            m.reqSummary = req.summary
            m.reqPath = req.path
            m.reqResponseHandled = req.responseHandled or ""
            local d = req.statusDate or ""
            if d == "" then d = "1970-01-01" end
            m.statusDate = d
        end
        if resp then
            m._hasResponse = true
            m.respStatus = resp.status
            m.respTo = resp.to
            m.respFrom = resp.from
            m.respSummary = resp.summary
            m.respPath = resp.path
            m.respRequestHandled = resp.requestHandled or ""
            if not req then
                -- Orphan response with no request — use response fields for display
                m.kind = "response"
                m.reqTo = resp.from    -- swap: response's from is request's to
                m.reqFrom = resp.to
                m.reqSummary = resp.summary
            end
        end
        table.insert(msgs, m)
    end
    self._messages = msgs
    -- Rebuild chips: one per distinct project, preserving existing modes
    local oldModes = {}
    for _, chip in ipairs(self._chips or {}) do
        oldModes[chip.project] = chip.mode
    end
    local seen = {}
    local projects = {}
    for _, m in ipairs(msgs) do
        for _, p in ipairs({m.reqFrom, m.reqTo}) do
            if p and p ~= "" and not seen[p] then
                seen[p] = true
                table.insert(projects, p)
            end
        end
    end
    table.sort(projects)
    local chips = {}
    for _, p in ipairs(projects) do
        local chip = session:create(FilterChip)
        chip.project = p
        chip.mode = oldModes[p] or "none"
        table.insert(chips, chip)
    end
    self._chips = chips
    -- Rebuild status chips, preserving visibility
    local oldVis = {}
    for _, sc in ipairs(self._statusChips or {}) do
        oldVis[sc.status] = sc.visible
    end
    local statusOrder = {"open", "accepted", "in-progress", "future", "completed", "denied"}
    local schips = {}
    for _, s in ipairs(statusOrder) do
        local sc = session:create(StatusChip)
        sc.status = s
        sc.visible = oldVis[s] ~= false  -- default true
        table.insert(schips, sc)
    end
    self._statusChips = schips
    self:rebuildColumns()
end

function Messaging:statusChips()
    return self._statusChips or {}
end

local SORT_FIELDS = {"date", "to", "from", "subject"}
local SORT_PROP = {date = "statusDate", to = "reqTo", from = "reqFrom", subject = "reqSummary"}

function Messaging:rebuildColumns()
    -- Update chip match counts
    local msgs = self._messages or {}
    for _, chip in ipairs(self._chips or {}) do
        local toC, fromC = 0, 0
        local p = chip.project
        for _, m in ipairs(msgs) do
            if m.reqTo == p then toC = toC + 1 end
            if m.reqFrom == p then fromC = fromC + 1 end
        end
        chip.toCount = toC
        chip.fromCount = fromC
        local mode = chip.mode
        if mode == "to" then chip.matchCount = toC
        elseif mode == "from" then chip.matchCount = fromC
        elseif mode == "all" then
            local allC = 0
            for _, m in ipairs(msgs) do
                if m.reqTo == p or m.reqFrom == p then allC = allC + 1 end
            end
            chip.matchCount = allC
        else chip.matchCount = 0
        end
    end
    -- Build status visibility lookup and count per status
    local statusVisible = {}
    for _, sc in ipairs(self._statusChips or {}) do
        statusVisible[sc.status] = sc.visible
    end
    local colOrder = {"open", "accepted", "in-progress", "future", "completed", "denied"}
    local filtered = self:filteredMessages()
    local statusCounts = {}
    for _, m in ipairs(filtered) do
        local s = m:effectiveStatus()
        statusCounts[s] = (statusCounts[s] or 0) + 1
    end
    -- Update status chip counts
    for _, sc in ipairs(self._statusChips or {}) do
        sc.count = statusCounts[sc.status] or 0
    end
    -- Rebuild columns with new objects (identity change triggers tracker update)
    if not self.columns then self.columns = {} end
    for i = #self.columns, 1, -1 do
        table.remove(self.columns, i)
    end
    for _, status in ipairs(colOrder) do
        if statusVisible[status] ~= false then
            local colItems = {}
            for _, m in ipairs(filtered) do
                if m:effectiveStatus() == status then
                    table.insert(colItems, m)
                end
            end
            if #colItems > 0 then
                -- Sort items within column
                local prop = SORT_PROP[self._sortField] or "statusDate"
                local isDate = (self._sortField == "date")
                mcp.sort(colItems, prop, isDate, self._sortDesc)
                local col = session:create(MessageColumn)
                col.status = status
                col.count = #colItems
                col.items = colItems
                table.insert(self.columns, col)
            end
        end
    end
end

function Messaging:messageCount()
    return #(self._messages or {})
end

function Messaging:isLoading()
    return self._loading
end

function Messaging:isEmpty()
    return self:messageCount() == 0 and not self._loading
end

function Messaging:statusText()
    local filtered = self:filteredMessages()
    local total = #(self._messages or {})
    local n = #filtered
    if total == 0 then return "No messages" end
    if n == total then
        if n == 1 then return "1 conversation" end
        return tostring(n) .. " conversations"
    end
    return tostring(n) .. " of " .. tostring(total) .. " conversations"
end

function Messaging:chips()
    return self._chips or {}
end

function Messaging:hasActiveFilters()
    for _, chip in ipairs(self._chips or {}) do
        if chip.mode ~= "none" then return true end
    end
    return false
end

function Messaging:filteredMessages()
    local msgs = self._messages or {}
    if not self:hasActiveFilters() then return msgs end
    local result = {}
    for _, m in ipairs(msgs) do
        local matched = false
        for _, chip in ipairs(self._chips) do
            if chip.mode ~= "none" then
                local p = chip.project
                if chip.mode == "from" and m.reqFrom == p then matched = true end
                if chip.mode == "to" and m.reqTo == p then matched = true end
                if chip.mode == "all" and (m.reqFrom == p or m.reqTo == p) then matched = true end
            end
        end
        if matched then table.insert(result, m) end
    end
    return result
end

function Messaging:cycleSortField()
    for i, f in ipairs(SORT_FIELDS) do
        if f == self._sortField then
            self._sortField = SORT_FIELDS[(i % #SORT_FIELDS) + 1]
            self:rebuildColumns()
            return
        end
    end
    self._sortField = "date"
    self:rebuildColumns()
end

function Messaging:toggleSortDir()
    self._sortDesc = not self._sortDesc
    self:rebuildColumns()
end

function Messaging:sortLabel()
    return self._sortField or "date"
end

function Messaging:sortDirLabel()
    if self._sortDesc then return "▼" end
    return "▲"
end

function MessageColumn:statusLabel()
    local l = STATUS_LABELS[self.status]
    if l then return l:sub(1,1):upper() .. l:sub(2) end
    return self.status
end

function MessageColumn:itemCount()
    return self.count
end

function MessageColumn:statusClass()
    return STATUS_CSS[self.status] or ""
end

-- The effective status determines column placement.
-- Request's status drives the column — the requester owns the issue.
function Message:effectiveStatus()
    local s = self.reqStatus
    if s == "done" then s = "completed" end
    return s
end

function Message:openFile()
    local path = self.reqPath
    if path == "" then path = self.respPath end
    mcp.open(path)
end

function Message:openResponse()
    if self._hasResponse and self.respPath ~= "" then
        mcp.open(self.respPath)
    end
end

function Message:shortSummary()
    local s = self.reqSummary or ""
    if #s > 60 then
        s = s:sub(1, 57) .. "..."
    end
    return s
end

function Message:projectLabel()
    local from = self.reqFrom or "?"
    local to = self.reqTo or "?"
    return from .. " → " .. to
end

function Message:hasResponse()
    return self._hasResponse
end

function Message:noResponse()
    return not self._hasResponse
end

function Message:responseStatusLabel()
    if not self._hasResponse then return "" end
    return STATUS_LABELS[self.respStatus] or self.respStatus
end

function Message:statusClass()
    return STATUS_CSS[self:effectiveStatus()] or ""
end

function Message:showDetail()
    if messaging then messaging:showDetail(self) end
end

------------------------------------------------------------------------
-- Ark.MessageDetail (presenter for message detail view)
------------------------------------------------------------------------

Ark.MessageDetail = session:prototype("Ark.MessageDetail", {
    _message = EMPTY,       -- the Ark.Message being viewed
    _html = "",             -- rendered markdown body
    _tags = EMPTY,          -- {name=value, ...} from tag block
    _reqPath = "",          -- request file path
    _respPath = "",         -- response file path
    _respHtml = "",         -- rendered response body (if exists)
    _respTags = EMPTY,      -- response tags
    -- Editable fields (pre-populated from tags)
    status = "",
    reqResponseHandled = "",
    respRequestHandled = "",
    _open = false,          -- dialog visibility
    _showResponse = false,  -- toggle: false=request, true=response
})
local MessageDetail = Ark.MessageDetail

function MessageDetail:load(msg)
    self._message = msg
    self._reqPath = msg.reqPath
    self._respPath = msg.respPath
    self.status = msg:effectiveStatus()
    self.reqResponseHandled = msg.reqResponseHandled or ""
    self.respRequestHandled = msg.respRequestHandled or ""
    -- Load request content
    if msg.reqPath ~= "" then
        local r = mcp.readMessage(msg.reqPath)
        if r then
            self._html = r.html or ""
            self._tags = r.tags or {}
        end
    end
    -- Load response content
    if msg._hasResponse and msg.respPath ~= "" then
        local r = mcp.readMessage(msg.respPath)
        if r then
            self._respHtml = r.html or ""
            self._respTags = r.tags or {}
        end
    else
        self._respHtml = ""
        self._respTags = {}
    end
    self._showResponse = false
    self._open = true
end

function MessageDetail:close()
    self._open = false
end

function MessageDetail:isOpen()
    return self._open
end

function MessageDetail:title()
    local msg = self._message
    if not msg then return "" end
    return msg.reqSummary or msg.requestId or ""
end

function MessageDetail:projectLabel()
    local msg = self._message
    if not msg then return "" end
    return (msg.reqFrom or "?") .. " → " .. (msg.reqTo or "?")
end

function MessageDetail:dateLabel()
    local msg = self._message
    if not msg then return "" end
    local d = msg.statusDate
    if d == "1970-01-01" or d == "" then return "" end
    return d
end

function MessageDetail:hasDate()
    return self:dateLabel() ~= ""
end

function MessageDetail:noDate()
    return not self:hasDate()
end

function MessageDetail:hasResponse()
    local msg = self._message
    return msg and msg._hasResponse
end

function MessageDetail:noResponse()
    return not self:hasResponse()
end

function MessageDetail:requestHtml()
    return self._html
end

function MessageDetail:responseHtml()
    return self._respHtml
end

function MessageDetail:bodyHtml()
    if self._showResponse then return self._respHtml end
    return self._html
end

function MessageDetail:showRequest()
    self._showResponse = false
end

function MessageDetail:showResponse()
    self._showResponse = true
end

function MessageDetail:isRequestTab()
    return not self._showResponse
end

function MessageDetail:isResponseTab()
    return self._showResponse
end

function MessageDetail:onStatusChange()
    -- Called when status dropdown changes
    local newStatus = self.status
    if newStatus == "" or not self._reqPath or self._reqPath == "" then return end
    local ok, err = mcp.setTags(self._reqPath, {status = newStatus})
    if ok then
        self._message.reqStatus = newStatus
        messaging:refresh()
    end
end

function MessageDetail:onReqResponseHandled()
    if self._reqPath == "" then return end
    local ok, err = mcp.setTags(self._reqPath, {["response-handled"] = self.reqResponseHandled})
    if ok then
        self._message.reqResponseHandled = self.reqResponseHandled
        messaging:refresh()
    end
end

function MessageDetail:onRespRequestHandled()
    if not self._respPath or self._respPath == "" then return end
    local ok, err = mcp.setTags(self._respPath, {["request-handled"] = self.respRequestHandled})
    if ok then
        self._message.respRequestHandled = self.respRequestHandled
        messaging:refresh()
    end
end

function MessageDetail:complete()
    local tags = {status = "completed"}
    if self._reqPath ~= "" then
        tags["response-handled"] = "completed"
        mcp.setTags(self._reqPath, tags)
    end
    if self._respPath and self._respPath ~= "" then
        mcp.setTags(self._respPath, {["request-handled"] = "completed"})
    end
    self.status = "completed"
    self.reqResponseHandled = "completed"
    self.respRequestHandled = "completed"
    self._open = false
    messaging:refresh()
end

function MessageDetail:openInEditor()
    local path = self._reqPath
    if path == "" then path = self._respPath end
    if path ~= "" then mcp.open(path) end
end

-- Messaging methods for detail view

function Messaging:showDetail(msg)
    if not self._detail then
        self._detail = session:create(MessageDetail)
    end
    self._detail:load(msg)
end

function Messaging:detail()
    if not self._detail then
        self._detail = session:create(MessageDetail)
    end
    return self._detail
end

function Messaging:hasDetail()
    return self._detail ~= nil and self._detail._open
end

require("ark.curation")

------------------------------------------------------------------------
-- Instance creation
------------------------------------------------------------------------

if not session.reloading or not ark then
    ark = Ark:new()
end
-- Update the forward-declared locals that all methods close over
searching = ark._searching
messaging = ark._messaging
curation = ark._curation
