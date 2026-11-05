# Migration: ordered id keys

## Problem

ark's records keyed by a chunk id or file id carry it as a LEB128 uvarint, as
microfts2's did, so consecutive ids sort far apart and every new record is a
random insert into the middle of the `ark` bucket's tree, splitting full pages
into half-full ones. A handful of keys (`D`, `ED`, `HC`, `N`) carry a fixed
8-byte big-endian id instead, a second id encoding for no reason the code
needs.

Measured in the storage carve (Item 19) on a copy of the index, replaying a
real day's writes: with every id key ordered and both buckets written at
`FillPercent` 0.9, the file grew 94.7 MB against 108.6 MB with today's keys,
and ark's appended `EC` pages kept 78.4% fill against 72.8%. microfts2 makes
the same change as its format "7" (its `specs/migrations/ordered-id-keys.md`);
both change in one migration.

## Target state

### One id encoding in keys

Every chunk id and file id in an `ark`-bucket **key** is written in microfts2's
order-preserving varint (`microfts2.AppendKeyID` / `microfts2.KeyID`, SQLite4's
varint), so byte order is numeric order. Tvids, page numbers and every
**value** keep LEB128.

| Prefix | Key |
|---|---|
| `D` | `D` + tagname + `\x00` + fileid |
| `EC` | `EC` + chunkid |
| `ED` | `ED` + tagname + `\x00` + fileid |
| `EF` | `EF` + fileid |
| `F` | `F` + chunkid + tagname |
| `HC` | `HC` + tagname + `\x00` + chunkid |
| `N` | `N` + fileid |
| `PC` | `PC` + fileid + page (LEB128) |
| `RC` | `RC` + source tvid (LEB128) + target chunkid |
| `RF` | `RF` + chunkid |
| `RJ` | `RJ` + source tvid (LEB128) + target chunkid |
| `RM` | `RM` + session bytes + `\x00` + chunkid |
| `X` | `X` + tvid (LEB128) + target chunkid |

**Tagname keys take a NUL.** The ordered varint reads only forward (its first
byte gives its length) and its one-byte form overlaps ASCII, so a key that puts
a tagname before an id separates them with `\x00`, as `V`, `RD` and `RM`
already do; tagnames never contain NUL. Reading such a key splits at the first
NUL, and a scan for one tag's records seeks tagname + `\x00`, which no longer
reaches a longer tagname that begins with the same characters.

`S` stamps (`S` + the stamped record's key) follow their record's key, so
`SEC`, `SED`, `SHC` and any other stamp over a converted class carry the new
form with no change of their own.

### Fill

Every write sets the `ark` bucket's `FillPercent` to 0.9 on the handle it
writes through. bbolt fills a page it splits to that fraction, and its default,
0.5, would leave appended pages half full.

## The migration program

A throwaway program in ark, like those for microfts2 formats "5" and "6". With
the server stopped (a copy of the live index can be torn under `NoSync`), in
one write transaction: refuse unless microfts2's `version` is `"6"`; rewrite
every `fts` `C`, `F` and `D` key and every `ark` key in the table above (and
its `S` stamp) in the new form, values untouched, every id kept; refuse if any
key of a converted class does not parse exactly; set `version` to `"7"`. Any
failure aborts the transaction. A dry run comes first. The next
`ark serve`'s startup compaction then sees the new fill.

It ran on 2026-11-05 against ark's live index (500.4 MB, format "6", a copy
kept beside it). The dry run, on the file itself inside a rolled-back
transaction, left it byte-identical; the real run took about 53 s and
rewrote, besides microfts2's keys, 156,148 `EC` and as many `SEC`, 25,603 `F`,
5,054 `EF`, 2,063 `PC`, 217 each of `D`, `ED` and `SED`, and 24 `RM`, every
key read back in its new form before commit. The index held no `HC`, `N`,
`RC`, `RF`, `RJ` or `X` records. The next start purged 2,545 dead chunks and
packed the file from 611.7 MB to 396.4 MB.
