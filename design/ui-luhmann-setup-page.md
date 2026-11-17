# UI: Luhmann setup page
**Requirements:** R3964-3968, R3991

`install/html/luhmann-setup.html`, served at `/luhmann-setup.html` on the UI
port. Plain HTML and JavaScript, no Frictionless: every launch route that finds
the CLI missing or signed out points here. One panel, one state at a time, read
from `GET /luhmann/setup/state` on load and after every action.

## Layout

```
┌──────────────────────────────────────────────────────────┐
│ Luhmann setup                                            │
│                                                          │
│ [state message]                                          │
│ [state body: list | link + code box | detail]            │
│ [primary button]                                         │
└──────────────────────────────────────────────────────────┘
```

| state        | message                                         | body                                   | button          |
|--------------|-------------------------------------------------|----------------------------------------|-----------------|
| `no-cli`     | Luhmann needs the Claude desktop app or Claude Code. Install one, then check again. | the places ark looked (a list) | Check again |
| `signed-out` | Claude Code is installed but not signed in.     | the last sign-in's detail, if any       | Sign in         |
| `signing-in` | Finish signing in in the browser window that opened. | the fallback URL as a link; when `prompt`, a code box with Submit; the CLI's reply to a code (R3977) | (none) |
| `ready`      | Claude Code is signed in.                       | the next step: the claude.ai sign-in tab can be closed, and Start Luhmann launches Luhmann (R3991) | Start Luhmann   |

- Start Luhmann posts `/luhmann/setup/launch`; on success the page navigates to
  `/luhmann-terminal.html`, and on a setup error it shows the returned state.
- While `signing-in`, the page re-reads the state every two seconds (R3967).
- Colors and font come from ark's theme (`/themes/base.css`), like the
  terminal page. Slim DOM: the panel is the body; one message, one body, one
  button element, filled per state.
