package ark

import "testing"

// CRC: crc-Searcher.md | Test: test-DisplayTags.md | R3862
//
// The tag summary of a result set reads each chunk by its own chunker:
// markdown's fence rule only for markdown (or an unset Chunker), nothing at
// all for a tagless chunker.
func TestExtractResultTags_ChunkerRules(t *testing.T) {
	fenced := "```\n@fenced: x\n```\n@real: y\n"
	results := []SearchResultEntry{
		{Path: "/a.md", Range: "1", Text: fenced, Chunker: "markdown"},
		{Path: "/b.go", Range: "1", Text: fenced, Chunker: "line"},
		{Path: "/c.jsonl", Range: "1", Text: "@chat: z\n", Chunker: "chat-jsonl"},
		{Path: "/d.md", Range: "1", Text: fenced},
	}
	tagless := func(s string) bool { return s == "chat-jsonl" }
	files := map[string]map[string]bool{}
	for _, tr := range ExtractResultTags(results, tagless) {
		for _, v := range tr.Values {
			for _, loc := range v.Locations {
				if files[tr.Tag] == nil {
					files[tr.Tag] = map[string]bool{}
				}
				files[tr.Tag][loc.Path] = true
			}
		}
	}
	if !files["real"]["/a.md"] || !files["real"]["/b.go"] || !files["real"]["/d.md"] {
		t.Errorf("real should come from a.md, b.go and d.md: %v", files["real"])
	}
	if f := files["fenced"]; len(f) != 1 || !f["/b.go"] {
		t.Errorf("fenced is a tag only under the non-markdown chunker: %v", f)
	}
	if len(files["chat"]) != 0 {
		t.Errorf("a tagless chunker's chunk yielded tags: %v", files["chat"])
	}
}

// CRC: crc-Searcher.md | Test: test-DisplayTags.md | R3861, R3864
//
// FillChunks records the file's chunker on each result, and ChunkInfo
// reports the same strategy for the chunk.
func TestChunkerStrategyReachesResultsAndChunkInfo(t *testing.T) {
	_, db := setupRecall(t)
	cid, fp := indexLine(t, db, "note.md", "first line\nsecond line\n")
	info, err := db.ChunkInfo(cid)
	if err != nil {
		t.Fatal(err)
	}
	if info.Strategy != "line" {
		t.Errorf("ChunkInfo.Strategy = %q, want line", info.Strategy)
	}
	out, err := db.FillChunks([]SearchResultEntry{{Path: fp, Range: info.Range, FileID: info.FileID, ChunkNum: cid}})
	if err != nil || len(out) != 1 {
		t.Fatalf("FillChunks: %v, %d results", err, len(out))
	}
	if out[0].Chunker != "line" {
		t.Errorf("result Chunker = %q, want line", out[0].Chunker)
	}
}
