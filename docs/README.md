# TideRT documentation

The pages are the Markdown files in this folder: edit them here. `assets/`
holds the images of the root README and `design/` design notes; neither is a
page of the site. The runtime's
tests compile the app YAML they hold.

The site at https://tidert.dev is built from them by [`docs-web/`](../docs-web),
a [Fumadocs](https://fumadocs.dev) site, and published on GitHub Pages by
`.github/workflows/docs.yml` on every push to `main`. After changing a page:

```bash
cd ../docs-web
npm ci
npm run content   # docs/ -> docs-web/content/docs
npm run llms      # public/llms.txt and public/llms-full.txt
```

and commit what they changed; the workflow fails when either is out of date.

The `tide` CLI (`clients/cli/build.rs`) also compiles `docs/` and
`docs-web/content/docs/api/reference/` straight into the binary for `tide docs`
and `Tide Build`, watching every directory and page via `cargo:rerun-if-changed`.
No separate regeneration step is needed for the CLI, and `cargo test` in `CI`
fails if a page or `#section` referenced by `Tide Build`'s skills is renamed or
removed.
