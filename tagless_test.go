package ark

// CRC: crc-Indexer.md, crc-DB.md, crc-Store.md | Test: test-TaglessChunker.md

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/zot/microfts2"
	"go.etcd.io/bbolt"
)

// preRuleChatStrategy indexes chats the way chat-jsonl did before it became
// tagless: the same chunking, no Tagless method. Swapping the tagless
// JSONLChunker in under this name afterwards reproduces an index built
// before the rule.
const preRuleChatStrategy = "chat-pre-rule"

type preRuleChat struct{}

func (preRuleChat) Chunks(path string, content []byte, yield func(microfts2.Chunk) bool) error {
	return JSONLChunker{}.Chunks(path, content, yield)
}

// openTaglessDB opens a real index (Init + Open, the production wiring, so
// chunkerByName is exactly what a user has) whose one source is its own dir.
func openTaglessDB(t *testing.T) *DB {
	t.Helper()
	dir := t.TempDir()
	seed := "[[source]]\n  dir = '" + dir + "'\n"
	if err := Init(dir, InitOpts{ConfigSeed: []byte(seed)}); err != nil {
		t.Fatal(err)
	}
	db, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	return db
}

// chatLines renders each text as one user turn of a transcript.
func chatLines(t *testing.T, texts ...string) []byte {
	t.Helper()
	var b bytes.Buffer
	for _, text := range texts {
		line, err := json.Marshal(map[string]any{
			"type": "user", "origin": map[string]any{"kind": "human"},
			"message": map[string]any{"role": "user", "content": text},
		})
		if err != nil {
			t.Fatal(err)
		}
		b.Write(line)
		b.WriteByte('\n')
	}
	return b.Bytes()
}

func writeAndAdd(t *testing.T, db *DB, path string, content []byte, strategy string) {
	t.Helper()
	if err := os.WriteFile(path, content, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := db.Add([]string{path}, strategy); err != nil {
		t.Fatalf("add %s: %v", path, err)
	}
	db.WaitWritesIdle()
}

func fileAndChunks(t *testing.T, db *DB, path string) (uint64, []uint64) {
	t.Helper()
	st, err := db.fts.CheckFile(path)
	if err != nil || st.FileID == 0 {
		t.Fatalf("%s not indexed: %v", path, err)
	}
	info, err := db.fts.FileInfoByID(st.FileID)
	if err != nil {
		t.Fatal(err)
	}
	var ids []uint64
	for _, c := range info.Chunks {
		ids = append(ids, c.ChunkID)
	}
	return st.FileID, ids
}

// fRecords counts the F records naming any of chunks.
func fRecords(t *testing.T, db *DB, chunks []uint64) int {
	t.Helper()
	n := 0
	err := db.store.bolt.View(func(txn *bbolt.Tx) error {
		for _, cid := range chunks {
			p := microfts2.AppendKeyID([]byte{byte(prefixTagFile)}, cid)
			c := arkBucket(txn).Cursor()
			for k, _ := c.Seek(p); k != nil && bytes.HasPrefix(k, p); k, _ = c.Next() {
				n++
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return n
}

// hasDefs reports whether any D record names fileID.
func hasDefs(t *testing.T, db *DB, fileID uint64) bool {
	t.Helper()
	found := false
	err := db.store.bolt.View(func(txn *bbolt.Tx) error {
		return scanPrefix(txn, []byte{byte(prefixTagDef)}, func(k, _ []byte) error {
			if _, fid, ok := parseTagIDKey(k, 1); ok && fid == fileID {
				found = true
			}
			return nil
		})
	})
	if err != nil {
		t.Fatal(err)
	}
	return found
}

// valueChunks is the number of chunks a tag value is indexed on, inline and
// routed.
func valueChunks(t *testing.T, db *DB, tag, value string) int {
	t.Helper()
	vals, err := db.store.QueryTagValues(tag, value)
	if err != nil {
		t.Fatal(err)
	}
	for _, v := range vals {
		if v.Value == value {
			return v.Count
		}
	}
	return 0
}

const taglessFixture = "@decision: fixture-x\n@tag: fixture-tag a definition written in a chat"

// R3850, R3851, R3852, R3853: a chat yields no tag records; the same text in
// markdown does.
func TestTaglessChatYieldsNoTagsOnAdd(t *testing.T) {
	db := openTaglessDB(t)
	chat := filepath.Join(db.dbPath, "session.jsonl")
	md := filepath.Join(db.dbPath, "control.md")
	writeAndAdd(t, db, chat, chatLines(t, taglessFixture), "chat-jsonl")
	writeAndAdd(t, db, md, []byte(taglessFixture+"\n"), "markdown")

	chatFile, chatChunks := fileAndChunks(t, db, chat)
	mdFile, mdChunks := fileAndChunks(t, db, md)
	if n := fRecords(t, db, chatChunks); n != 0 {
		t.Errorf("chat chunks carry %d F records, want 0", n)
	}
	if hasDefs(t, db, chatFile) {
		t.Errorf("chat file has a D record")
	}
	if n := valueChunks(t, db, "decision", "fixture-x"); n != 1 {
		t.Errorf("fixture-x on %d chunks, want 1 (the markdown control)", n)
	}
	if fRecords(t, db, mdChunks) == 0 || !hasDefs(t, db, mdFile) {
		t.Errorf("markdown control lost its tags: the rule reached past chats")
	}
	// R3851: the file-level pass reads the raw JSONL. There a lone escaped
	// quote makes the quote count before an @ even, so without the gate the
	// tag would read as a use; the control shows these bytes do yield one.
	raw := chatLines(t, `it\" is @decision: fixture-q`)
	if vals := ExtractTagValues(raw, "chat-jsonl"); len(vals) == 0 {
		t.Fatalf("control: the raw line yields no value, so the gate below proves nothing:\n%s", raw)
	}
	if vals, defs := db.indexer.fileLevelTags(chat, raw, "chat-jsonl"); len(vals) != 0 || len(defs) != 0 {
		t.Errorf("file-level pass over a chat yielded %v, %v", vals, defs)
	}
}

// R3850, R3851: the append path honors the declaration too.
func TestTaglessChatYieldsNoTagsOnAppend(t *testing.T) {
	db := openTaglessDB(t)
	chat := filepath.Join(db.dbPath, "session.jsonl")
	first := chatLines(t, "a plain opening turn")
	writeAndAdd(t, db, chat, first, "chat-jsonl")
	fileBefore, _ := fileAndChunks(t, db, chat)

	f, err := os.OpenFile(chat, os.O_APPEND|os.O_WRONLY, 0)
	if err != nil {
		t.Fatal(err)
	}
	f.Write(chatLines(t, "@decision: fixture-y"))
	f.Close()
	if err := db.Refresh([]string{chat}); err != nil {
		t.Fatal(err)
	}
	db.WaitWritesIdle()

	fileAfter, chunks := fileAndChunks(t, db, chat)
	if fileAfter != fileBefore {
		t.Fatalf("refresh re-indexed in full (file %d → %d); the append path did not run", fileBefore, fileAfter)
	}
	if len(chunks) != 2 {
		t.Fatalf("chat has %d chunks after the append, want 2", len(chunks))
	}
	if n := valueChunks(t, db, "decision", "fixture-y"); n != 0 {
		t.Errorf("fixture-y on %d chunks after an append, want 0", n)
	}
	if n := fRecords(t, db, chunks); n != 0 {
		t.Errorf("chat chunks carry %d F records after an append, want 0", n)
	}
}

// R3854: an @ext written in an ordinary file still routes onto a chat chunk.
func TestTaglessChatStillTakesExtRoutings(t *testing.T) {
	db := openTaglessDB(t)
	chat := filepath.Join(db.dbPath, "session.jsonl")
	writeAndAdd(t, db, chat, chatLines(t, "a turn worth tagging"), "chat-jsonl")
	_, chatChunks := fileAndChunks(t, db, chat)

	src := extMirrorSource(t, db, "notes.md")
	writeAndAdd(t, db, src, []byte("@ext: "+chat+" @topic: fixture-z\n"), "lines")
	if err := db.extmap.Rebuild(db); err != nil {
		t.Fatal(err)
	}
	got := db.extmap.ExtTagValueChunks("topic", "fixture-z")
	if len(got) == 0 || got[0] != chatChunks[0] {
		t.Errorf("fixture-z routed onto %v, want the chat chunk %d", got, chatChunks[0])
	}
}

// plantPreRule indexes a chat under the pre-rule chunker, with a value it
// shares with a markdown file, a value of its own, a definition, and an @ext
// routing onto the markdown file; then makes its strategy tagless. The chat
// sits in the mirror tree, since only a mirror may author @ext (R3264).
func plantPreRule(t *testing.T, db *DB) (chat, md string) {
	t.Helper()
	if err := db.addChunker(preRuleChatStrategy, preRuleChat{}); err != nil {
		t.Fatal(err)
	}
	md = filepath.Join(db.dbPath, "control.md")
	writeAndAdd(t, db, md, []byte("@decision: fixture-x\n@tag: md-tag a markdown definition\n"), "markdown")
	chat = extMirrorSource(t, db, "session.jsonl")
	writeAndAdd(t, db, chat, chatLines(t,
		"@decision: fixture-x",
		"@decision: chat-only",
		"@ext: "+md+" @topic: from-chat",
	), preRuleChatStrategy)
	if err := db.extmap.Rebuild(db); err != nil {
		t.Fatal(err)
	}
	chatFile, chatChunks := fileAndChunks(t, db, chat)
	// Definitions come only from the file-level pass over the raw JSONL, where
	// an @tag: always follows a quote or an escaped newline and so was already
	// a mention. Plant one directly, so the clear's D removal has work to do.
	if err := db.store.UpdateTagDefs(chatFile, map[string]string{"chat-tag": "a definition written in a chat"}); err != nil {
		t.Fatal(err)
	}
	// Preconditions: the planted records exist, so the clear has work to do.
	if fRecords(t, db, chatChunks) == 0 || !hasDefs(t, db, chatFile) {
		t.Fatalf("planting failed: the pre-rule chat has no tag records")
	}
	if valueChunks(t, db, "decision", "fixture-x") != 2 || valueChunks(t, db, "topic", "from-chat") == 0 {
		t.Fatalf("planting failed: fixture-x on %d chunks, from-chat on %d",
			valueChunks(t, db, "decision", "fixture-x"), valueChunks(t, db, "topic", "from-chat"))
	}
	db.chunkerByName[preRuleChatStrategy] = JSONLChunker{} // the chunker becomes tagless
	if err := db.store.ISetCounter(hcSweepCounter, 7); err != nil {
		t.Fatal(err)
	}
	return chat, md
}

// R3855, R3856, R3857: the clear removes the planted records and nothing else.
func TestClearTaglessTagsRemovesPlantedRecords(t *testing.T) {
	db := openTaglessDB(t)
	chat, md := plantPreRule(t, db)
	chatFile, chatChunks := fileAndChunks(t, db, chat)
	mdFile, mdChunks := fileAndChunks(t, db, md)
	mdF := fRecords(t, db, mdChunks)

	res, err := db.ClearTaglessTags(false)
	if err != nil {
		t.Fatalf("ClearTaglessTags: %v", err)
	}
	if res.Files != 1 || res.Chunks != len(chatChunks) {
		t.Errorf("result names %d files and %d chunks, want 1 and %d", res.Files, res.Chunks, len(chatChunks))
	}
	if n := fRecords(t, db, chatChunks); n != 0 {
		t.Errorf("%d F records still name chat chunks", n)
	}
	if hasDefs(t, db, chatFile) {
		t.Errorf("the chat's D record survived")
	}
	if n := valueChunks(t, db, "decision", "chat-only"); n != 0 {
		t.Errorf("chat-only still on %d chunks", n)
	}
	if n := valueChunks(t, db, "decision", "fixture-x"); n != 1 {
		t.Errorf("fixture-x on %d chunks, want 1 (the markdown file's)", n)
	}
	if n := valueChunks(t, db, "topic", "from-chat"); n != 0 {
		t.Errorf("the chat's @ext routing still puts from-chat on %d chunks", n)
	}
	if fRecords(t, db, mdChunks) != mdF || !hasDefs(t, db, mdFile) {
		t.Errorf("the markdown file's tag records changed")
	}
	if _, after := fileAndChunks(t, db, chat); len(after) != len(chatChunks) {
		t.Errorf("chat has %d chunks after the clear, want %d", len(after), len(chatChunks))
	}
	for _, class := range []string{"EC", "EF"} {
		if res.Before[class] != res.After[class] {
			t.Errorf("%s changed: %+v → %+v", class, res.Before[class], res.After[class])
		}
	}
	if v, _ := db.store.IGetCounter(hcSweepCounter); v != 0 {
		t.Errorf("hcsweep = %d, want 0", v)
	}
	// Verify recounts T from F and checks every @ext routing.
	var out strings.Builder
	if vr, err := db.Verify(VerifyOptions{}, &out); err != nil || vr.Issues != 0 {
		t.Errorf("verify after the clear: %+v, %v\n%s", vr, err, out.String())
	}
}

// R3858, R3859: a dry run reports the work and changes nothing.
func TestClearTaglessTagsDryRunChangesNothing(t *testing.T) {
	db := openTaglessDB(t)
	chat, _ := plantPreRule(t, db)
	chatFile, chatChunks := fileAndChunks(t, db, chat)
	before, err := db.store.RecordCounts()
	if err != nil {
		t.Fatal(err)
	}
	res, err := db.ClearTaglessTags(true)
	if err != nil {
		t.Fatalf("dry run: %v", err)
	}
	if res.After["F"].Count >= res.Before["F"].Count {
		t.Errorf("dry run reports F %d → %d, want a decrease", res.Before["F"].Count, res.After["F"].Count)
	}
	after, err := db.store.RecordCounts()
	if err != nil {
		t.Fatal(err)
	}
	for class, st := range before {
		if after[class].Count != st.Count {
			t.Errorf("dry run changed %s: %d → %d records", class, st.Count, after[class].Count)
		}
	}
	if fRecords(t, db, chatChunks) == 0 || !hasDefs(t, db, chatFile) {
		t.Errorf("dry run removed the planted records")
	}
	if v, _ := db.store.IGetCounter(hcSweepCounter); v != 7 {
		t.Errorf("dry run reset hcsweep to %d", v)
	}
}

// R3855, R3858: a second clear finds nothing, and its read-back passes.
func TestClearTaglessTagsTwiceRemovesNothingMore(t *testing.T) {
	db := openTaglessDB(t)
	plantPreRule(t, db)
	if _, err := db.ClearTaglessTags(false); err != nil {
		t.Fatal(err)
	}
	res, err := db.ClearTaglessTags(false)
	if err != nil {
		t.Fatalf("second clear: %v", err)
	}
	for class, st := range res.Before {
		if class == "S" {
			continue
		}
		if res.After[class].Count != st.Count {
			t.Errorf("second clear changed %s: %d → %d", class, st.Count, res.After[class].Count)
		}
	}
}
