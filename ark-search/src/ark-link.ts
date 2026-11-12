// <ark-link src="file:///…">text</ark-link>: a link to a file, resolved by
// the server's one rule rather than computed here (specs/ark-link.md).
//
// CRC: crc-ArkLink.md | R3942-R3946

import { createLinkBatcher, isMissing, missingReason, previewURL, type LinkAnswer } from "./link-batch";

/** How long the pointer rests on a link before its preview shows. R3945 */
const HOVER_MS = 500;
const PREVIEW_ID = "ark-link-preview";
const STYLE_ID = "ark-link-style";
const MISSING_CLASS = "ark-link-missing";

const STYLE = `
ark-link { color: var(--term-accent-bright, #0645ad); text-decoration: underline; cursor: pointer; }
ark-link.${MISSING_CLASS} { text-decoration: line-through; opacity: 0.6; cursor: default; }
#${PREVIEW_ID} { position: fixed; width: 480px; height: 320px; z-index: 2000;
  border: 1px solid var(--term-border, #ccc); background: var(--term-bg, #fff);
  box-shadow: 0 4px 16px rgba(0,0,0,0.25); }
`;

// R3942: one resolver per page, so every link a render produces shares a POST.
const resolveLink = createLinkBatcher((refs) =>
  fetch("/content-links", {
    method: "POST",
    headers: { "Content-Type": "application/json" },
    body: JSON.stringify(refs),
  }).then((r) => {
    if (!r.ok) throw new Error(`HTTP ${r.status}`);
    return r.json() as Promise<LinkAnswer[]>;
  }),
);

function ensureStyle(): void {
  if (document.getElementById(STYLE_ID)) return;
  const style = document.createElement("style");
  style.id = STYLE_ID;
  style.textContent = STYLE;
  document.head.appendChild(style);
}

/** R3945: one preview frame per page, shared by every link. */
function showPreview(link: HTMLElement, url: string): void {
  let frame = document.getElementById(PREVIEW_ID) as HTMLIFrameElement | null;
  if (!frame) {
    frame = document.createElement("iframe");
    frame.id = PREVIEW_ID;
    document.body.appendChild(frame);
  }
  const src = previewURL(url);
  if (frame.getAttribute("src") !== src) frame.src = src;
  const r = link.getBoundingClientRect();
  frame.style.left = `${Math.max(0, Math.min(r.left, window.innerWidth - 480))}px`;
  frame.style.top = `${r.bottom + 320 + 4 <= window.innerHeight ? r.bottom + 4 : Math.max(0, r.top - 324)}px`;
  frame.hidden = false;
}

function hidePreview(): void {
  const frame = document.getElementById(PREVIEW_ID);
  if (frame) frame.hidden = true;
}

/** R3944: hand the file to the desktop's viewer; the server refuses a remote
 *  request or an unindexed file. */
function openInDesktop(path: string): void {
  fetch("/file/open", {
    method: "POST",
    headers: { "Content-Type": "application/json" },
    body: JSON.stringify({ path }),
  }).then((r) => {
    if (!r.ok) r.text().then((t) => console.warn("ark-link: open:", t));
  });
}

// CRC: crc-ArkLink.md | R3943-R3946
export class ArkLinkElement extends HTMLElement {
  static get observedAttributes(): string[] { return ["src"]; }

  private answer: LinkAnswer | null = null;
  private hoverTimer: ReturnType<typeof setTimeout> | null = null;
  private wired = false;

  connectedCallback(): void {
    ensureStyle();
    this.setAttribute("role", "link"); // R3943: the element is the link
    if (!this.wired) {
      this.wired = true;
      this.addEventListener("click", (e) => this.onClick(e));
      this.addEventListener("keydown", (e) => { if (e.key === "Enter") this.follow(); });
      this.addEventListener("mouseenter", () => this.onEnter());
      this.addEventListener("mouseleave", () => this.onLeave());
    }
    this.resolve();
  }

  disconnectedCallback(): void {
    this.onLeave();
  }

  attributeChangedCallback(): void {
    if (this.isConnected) this.resolve();
  }

  private resolve(): void {
    const src = this.getAttribute("src");
    if (!src) return;
    this.answer = null;
    resolveLink(src).then((a) => {
      if (this.getAttribute("src") === src) this.apply(a); // a newer src won
    });
  }

  private apply(a: LinkAnswer): void {
    this.answer = a;
    const missing = isMissing(a); // R3946
    this.classList.toggle(MISSING_CLASS, missing);
    if (missing) {
      this.removeAttribute("href");
      this.removeAttribute("tabindex");
      this.setAttribute("aria-disabled", "true");
      this.title = missingReason(a);
    } else {
      this.setAttribute("href", a.url);
      this.tabIndex = 0;
      this.removeAttribute("aria-disabled");
      this.title = a.path;
    }
  }

  private live(): LinkAnswer | null {
    return this.answer && !isMissing(this.answer) ? this.answer : null;
  }

  private onClick(e: MouseEvent): void {
    const a = this.live();
    if (!a) return;
    e.preventDefault();
    if (e.ctrlKey || e.metaKey) openInDesktop(a.path); // R3944
    else this.follow();
  }

  /** R3943: same tab, unless target="_blank". */
  private follow(): void {
    const a = this.live();
    if (!a) return;
    if (this.getAttribute("target") === "_blank") window.open(a.url, "_blank");
    else location.assign(a.url);
  }

  private onEnter(): void {
    const a = this.live();
    if (!a) return;
    this.hoverTimer = setTimeout(() => showPreview(this, a.url), HOVER_MS); // R3945
  }

  private onLeave(): void {
    if (this.hoverTimer) clearTimeout(this.hoverTimer);
    this.hoverTimer = null;
    hidePreview();
  }
}

if (!customElements.get("ark-link")) {
  customElements.define("ark-link", ArkLinkElement);
}
