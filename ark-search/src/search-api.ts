// CRC: crc-SearchAPI.md | R1352-R1355, R3900-R3902

/** A single chunk within a search result group. */
export interface SearchChunk {
  range: string;
  score: number;
  content: string;
  contentType: "markdown" | "text" | "json" | "code";
  preview: string;
}

/** A group of search results for one file. */
export interface SearchResultGroup {
  path: string;
  strategy: string;
  chunks: SearchChunk[];
}

/** Tag completion entry. */
export interface TagCompletionItem {
  name: string;
  description?: string;
}

/** Value completion entry. */
export interface TagValueCompletionItem {
  value: string;
  count?: number;
}

/** A related-tags entry: a tag value, or a term of a list value, near a query. */
export interface TagMatch {
  tag: string;
  value: string;
  count: number;
  score: number;
}

/** A tag/value pair. */
export interface TagAlt {
  tag: string;
  value: string;
}

/** One finding of a bloodhound hunt: a chunk and the hunt's note on it. */
export interface HuntFinding {
  path: string;
  range: string;
  note: string;
}

/** What a hunt resolves to: its findings, or why there are none. */
export type HuntResult =
  | { findings: HuntFinding[] }
  | { failure: "no-luhmann" | "busy" | "timeout" | "error"; message: string };

/**
 * Contract between the search component and the server.
 * The search-relevant subset of HostAPI — no CM6-specific
 * methods (save, setTags). HostAPI extends this interface.
 *
 * The optional methods add related tags, candidates and bloodhound
 * hunts; without them the element is literal search alone. R3900, R3902
 */
export interface SearchAPI {
  search(query: string, mode?: string): Promise<SearchResultGroup[]>;
  tagComplete(prefix: string): Promise<TagCompletionItem[]>;
  tagValueComplete(tag: string, prefix: string): Promise<TagValueCompletionItem[]>;
  navigate(path: string): void;
  showInFolder?(path: string): Promise<void>;

  /** The tag values and terms nearest the query in meaning. R3900 */
  relatedTags?(query: string, k?: number): Promise<TagMatch[]>;
  /** The files carrying each tag/value pair. R3900 */
  tagFiles?(tags: TagAlt[]): Promise<SearchResultGroup[]>;
  /** A bloodhound hunt for the clue. R3900, R3901 */
  hunt?(clue: string): Promise<HuntResult>;

  /** Extended search with chunk-level and file-level filters. R1416-R1418 */
  searchFiltered?(query: string, request: FilteredSearchRequest): Promise<SearchResultGroup[]>;
}

/** Parameters for a chunk-level filter row. R1416, R2442, R2452, R2453 */
export interface ChunkFilterParam {
  polarity: "with" | "without";
  mode: "contains" | "fuzzy" | "regex" | "tag" | "file-tag" | "files" | "about";
  /** For mode "tag" and "file-tag", the query is the sigil form
   *  `[~|:]NAME [(=|:|~) VALUE]` (R2442). For other modes, it's the
   *  raw query string. */
  query: string;
}

/** Full search request with filters. R1416-R1418, R2442, R2453 */
export interface FilteredSearchRequest {
  mode?: string;
  chunkFilters?: ChunkFilterParam[];
  filterFiles?: string[];
  excludeFiles?: string[];
  /** R2442: primary tag predicate in sigil form (`[~|:]NAME [(=|:|~) VALUE]`).
   *  Set when -tag (or -file-tag) is the only primary driver; the server
   *  resolves chunkIDs via the shared TagMatcher and bypasses FTS. */
  primaryTagQuery?: string;
  /** R2453: switches the primary tag predicate to file-scoped — every
   *  chunk on a matching file rather than only the chunks that directly
   *  carry the tag. */
  primaryFileTag?: boolean;
}
