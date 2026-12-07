---
id: previewshot
title: previewshot Module
sidebar_label: previewshot
description: Headless screenshot of a built preview URL for gallery thumbs.
---

# previewshot

Renders a headless screenshot of a session's **built** preview so
galleries can show a real thumbnail. Kept separate from `web` /
`browser` so thumbnail work can run in its own worker pool without
blocking the daemon hot path.

> **Internal module — not granted to agents by default.** The daemon uses it
> itself to make project thumbnails; a builder-assistant does not normally call
> it. To capture a real image *for a template preview*, an agent renders the file
> with its own shell (`soffice`/`pdftoppm`, headless Chrome) — see
> the template's own build steps.
> This tool's `kind` (`html`/`pdf`/`embed`) and `format` (`jpeg`/`png`) are its
> own — unrelated to a template's `preview_path` extension, to
> `ui.workspace.render_mode`, or to `usePreviewAttach().kind`. See
> [Which "preview" is which?](preview.md#which-preview-is-which).

| Property | Value |
|----------|-------|
| Module id | `previewshot` |
| Tool | `screenshot` |

## Tool

### `previewshot.screenshot`

| Param | Notes |
|-------|-------|
| `url` | Required. Preview URL to capture. |
| `kind` | `html` (default), `pdf`, or `embed`. |
| `settle_ms` | Optional wait after load. |
| `format` | `jpeg` (default) or `png`. |
| `page` | PDF page (1-based); ignored for html/embed. |

Returns image bytes (typically as a data URL) for the caller to
store or display.

## Related

- Live inspect / drive of the preview pane: [`preview`](preview.md)
- HTTP serve path for built assets:
  the session preview surface
