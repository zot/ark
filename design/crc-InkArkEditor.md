# InkArkEditor
**Requirements:** R1187, R3933

`createInkArkEditor` (`ink-spike.ts`): an ink-mde editor with ark's extensions
injected, the editor behind the content page's pencil and the chunk previews.

## Knows
- config: parent element, document, file path, host API, optional highlight patterns.

## Does
- create: build the ink-mde editor with ark's tag grammar, tag widgets, search blocks, tag completion, and the highlight extension when there are patterns (R1187).
- appearance: take ink-mde's light or dark appearance from the host element's inherited text color at creation, through `appearanceForColor` (`appearance.ts`, pure): light text means a dark theme. A color it cannot parse leaves `auto`. Not `prefers-color-scheme`, which an iframe reads from an embedding page that declares no scheme (R3933).

## Collaborators
- ArkTagParser, TagWidget, ArkSearchBlock, TagCompletion, HighlightExtension: the injected extensions.
