# Sequence: Bloodhound Hunt from the Search Component

**Requirements:** R3901, R3907-3913, R3918, R3920, R3929

```
user           ark-search                 Host page                     Server
  |                 |                          |                             |
1.
  |--Enter--------->|                          |                             |
1.1                 |  gen++, start = now; results: "Hunting… 0s", tick 1s   |
1.2                 |--hunt(query)------------>|                             |
1.3                 |                          |--POST /bloodhound/search {payload: query}
1.3.1               |                          |<--503: failure no-luhmann---|
1.3.2               |                          |<--429: failure busy---------|
1.4                 |                          |<--{id}----------------------|
1.5                 |                          |--GET /bloodhound/result?id=…|
1.5.1               |                          |<--X-Bloodhound-Timeout: failure timeout
1.6                 |                          |<--JSONL findings------------|
1.7                 |<--{findings} | {failure}-|                             |
1.8                 |  gen changed (new Enter, mode change, query edit)? drop it
1.9                 |  findings: one group per path, chunk iframe per range, note caption
1.10                |  failure: one-line message (no-luhmann names the need for Luhmann)
```
