# Sequence: Tag Value Embedding

**Requirements:** R1274, R1275, R1277-R1296, R2154-R2158, R3882-R3887

The query path is seq-related-tags.md.

## Cold Start (model not loaded)

```
Browser/CLI       Librarian              yzma
  |                  |                      |
  |--EmbedQuery()--->|                      |
  |                  |--loadModel()         |
  |                  |  llama.LoadModel()--->|
  |                  |  model.NewContext()-->|
  |                  |<--model + ctx--------|
  |                  |--start TTL timer     |
  |                  |--model.Embed()------>|
  |                  |<--[]float32----------|
  |<--vector---------|                      |
```

## TTL Expiry (unload model)

```
                  Librarian              yzma
                      |                      |
                      |--timer fires         |
                      |--unloadModel()       |
                      |  ctx.Close()-------->|
                      |  model.Close()------>|
                      |  nil model, ctx      |
```

## Batch Embed After Reconcile

```
Server              DB Actor            Store           Librarian
  |                    |                   |                |
  |--reconcile done--->|                   |                |
  |                    |--enqueue embed    |                |
  |                    |  batch (write     |                |
  |                    |  goroutine)       |                |
  |                    |                   |                |
  |                    |  (write goroutine)|                |
  |                    |--MissingTagName-->|                |
  |                    |  Embeddings()     |                |
  |                    |<--[]string tags---|                |
  |                    |                   |                |
  |                    |--MissingTagValue->|                |
  |                    |  Embeddings()     |                |
  |                    |<--[]uint64 tvids--|                |
  |                    |                   |                |
  |                    |--ScanVRecordTvids |                |
  |                    |<--tvid→{tag,val}--|                |
  |                    |                   |                |
  |                    |  for each missing tag:             |
  |                    |--EmbedQuery()-----|--------------->|
  |                    |  "tag name"       |   (hyphens→    |
  |                    |  (spaces)         |    spaces)     |
  |                    |<--vector----------|----------------|
  |                    |--WriteTagNameEmb->|                |
  |                    |  (tag, vec)       |                |
  |                    |                   |                |
  |                    |  for each missing tvid:            |
  |                    |  resolve tvid→tag+value            |
  |                    |--EmbedQuery()-----|--------------->|
  |                    |  "tag: value"     |   (hyphens→    |
  |                    |  (spaces)         |    spaces)     |
  |                    |<--vector----------|----------------|
  |                    |--WriteTagValueEmb>|                |
  |                    |  (tvid, vec)      |                |
  |                    |                   |                |
  |                    |--MissingTagDef--->|                |
  |                    |  Embeddings()     |                |
  |                    |<--[]TagDefRef-----|                |
  |                    |  (tag, fileid)    |                |
  |                    |                   |                |
  |                    |  for each missing (tag, fileid):   |
  |                    |  D record → description            |
  |                    |--EmbedQuery()-----|--------------->|
  |                    |  description      |  (no tag name) |
  |                    |  (raw text)       |                |
  |                    |<--vector----------|----------------|
  |                    |--WriteTagDefEmb-->|                |
  |                    |  (tag, fileid,    |                |
  |                    |   vec)            |                |
  |                    |                   |                |
  |                    |--ScanTermEmbed--->|                |
  |                    |  dings()          |                |
  |                    |<--(tag,term) set--|                |
  |                    |  live terms: tagTerms(value) for   |
  |                    |  each tvid→{tag,val}; missing =    |
  |                    |  live terms without an EW record   |
  |                    |  for each missing (tag, term):     |
  |                    |--EmbedBatch()-----|--------------->|
  |                    |  term (hyphens    |                |
  |                    |  → spaces)        |                |
  |                    |<--vector----------|----------------|
  |                    |--WriteTermEmbed-->|                |
  |                    |  (tag, term, vec) |  int8 EW       |
```

## Drop on Model Swap (DropEmbeddings)

```
DB.Open              Store
  |                    |
  |--[embedding] model |
  |  changed?--------->|
  |                    |
  |<--yes--------------|
  |                    |
  |--DropEmbeddings()->|
  |                    |  strip vectors from T records (keep count)
  |                    |  delete all EV records
  |                    |  delete all ED records
  |                    |  delete all EW records
  |<--ok---------------|
  |
  | next batch-embed pass picks up missing T-name + EV + ED + EW
```
