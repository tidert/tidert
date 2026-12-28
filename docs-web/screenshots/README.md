# Dashboard screenshots and videos

The gateway pages of the docs show the dashboard with invented data. These
scripts make that data and take every screenshot and video again, in the light
and the dark theme, so the pictures follow the interface when it changes.

No real provider is called: a small local server answers in their place, and
every person, company and message is made up.

## 1. Build a gateway that serves the dashboard

```bash
cd dashboard && DASHBOARD_BASE=/dashboard/ npx vite build
rm -rf ../gateway/internal/dashboardui/dist && cp -r dist ../gateway/internal/dashboardui/dist
cd ../gateway && go build -o /tmp/tide-gateway-docs ./cmd/gateway
git restore internal/dashboardui/dist
```

## 2. Fill it with demo data

```bash
cd docs-web/screenshots
node demo.mjs --gateway=/tmp/tide-gateway-docs --dir=/tmp/tidert-docs-demo
```

It starts the gateway on `127.0.0.1:8130`, adds three providers, six models,
plans, routes, alert rules and API keys, then sends 60 days of conversations
from six apps and fourteen users, with tool calls, failures and an experiment.
Each call is moved back to its day afterwards. This takes about fifteen
minutes. When it is done it prints a sign-in link and keeps sending a call
every three seconds, so the Live panel has something to show. Stop it with
`Ctrl C`.

| Option | Default | |
| --- | --- | --- |
| `--days` | `60` | How many days of history. |
| `--turns` | `70` | Conversation turns on a busy day. |
| `--workers` | `4` | Turns sent at once. More can make the gateway drop trace batches; the script stops if it does. |
| `--port`, `--mock-port` | `8130`, `8131` | Where the gateway and the fake providers listen. |
| `--serve` | | Start the gateway again on a folder already filled: the history is not sent again, only the live calls. |

## 3. Take the screenshots

```bash
node shoot.mjs --signin='<the link demo.mjs printed>' --showcase=/tmp/tidert-docs-demo/showcase.json
```

It writes `name.webp` and `name-dark.webp` into `docs-web/public/img/gateway`.
The docs show the one that matches the reader's theme. `--only=overview,traces`
takes some of them again, `--themes=dark` one theme only, and `--out` writes
somewhere else. A sign-in link works once: for another run, start the gateway
again with `--serve` and use the new link.

`shots.mjs` lists every screenshot: the page, what to click, and the part of
the page to keep. `{trace}`, `{session}` and `{user}` in a path are taken from
`showcase.json`.

## 4. Record the videos

```bash
node record.mjs --signin='<a new sign-in link>' --showcase=/tmp/tidert-docs-demo/showcase.json
```

It drives the dashboard with a visible pointer and writes `name.mp4` and
`name-dark.mp4` into `docs-web/public/video/gateway`; it needs `ffmpeg`. The
same `--only`, `--themes` and `--out` options apply. `clips.mjs` lists every
video: the page it starts on, then each step: move to and click an element,
type, press a key, scroll or wait. A clip with `focus` keeps one part of the
page, recorded at a higher density so it stays sharp.

In a docs page, a video is written like an image, `![What it shows](/video/gateway/name.mp4)`:
it plays muted and in a loop, and the dark one shows in the dark theme.
