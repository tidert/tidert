// @ts-check
const { themes: prismThemes } = require("prism-react-renderer");

/** @type {import('@docusaurus/types').Config} */
const config = {
  title: "FluxRT",
  tagline: "Build, run and ship AI agents",
  favicon: "img/favicon.ico",

  url: "https://docs.fluxrt.dev",
  baseUrl: "/",
  trailingSlash: false,

  organizationName: "fluxrt",
  projectName: "fluxrt",

  // Fail the build on missing pages (keeps deploy from shipping a blank/broken nav).
  onBrokenLinks: "throw",
  onBrokenAnchors: "warn",

  i18n: {
    defaultLocale: "en",
    locales: ["en"],
  },

  markdown: {
    mermaid: true,
    hooks: {
      onBrokenMarkdownLinks: "warn",
    },
  },

  themes: [
    "@docusaurus/theme-mermaid",
    [
      require.resolve("@easyops-cn/docusaurus-search-local"),
      /** @type {import('@easyops-cn/docusaurus-search-local').PluginOptions} */
      ({
        hashed: true,
        indexBlog: false,
        indexPages: true,
        docsRouteBasePath: "/docs",
        highlightSearchTermsOnTargetPage: true,
        searchResultLimits: 8,
        searchBarShortcut: false,
        searchBarShortcutHint: false,
      }),
    ],
  ],

  customFields: {
    // Key for the "Ask AI" widget, scoped to the fluxrt-docs app.
    //
    // It is meant to be public: the iframe URL carries it, so any visitor can
    // read it from the page source. What bounds it is the key itself — it can
    // only ever open this one app, everything it does is billed to its owner,
    // and it dies the moment it is revoked from the app's settings.
    askAiKey: process.env.FLUXRT_DOCS_KEY || "",
    // Point the Ask AI panel at another web app (a local build, a preview).
    // Empty keeps the production origin.
    embedBase: process.env.FLUXRT_EMBED_BASE || "",
  },

  presets: [
    [
      "classic",
      /** @type {import('@docusaurus/preset-classic').Options} */
      ({
        docs: {
          path: "docs",
          routeBasePath: "/docs",
          sidebarPath: "./sidebars.js",
          // No "Edit this page" — these docs are for app authors, not a
          // contributor workflow into the docs repo.
          // archive/ = daemon API & internal notes, not user YAML docs
          exclude: [
            "_internal/**",
            "archive/**",
            "**/_drafts/**",
            "reference/api/**",
          ],
        },
        blog: false,
        theme: {
          customCss: "./src/css/custom.css",
        },
        sitemap: {
          lastmod: "date",
          changefreq: "weekly",
          priority: 0.5,
          filename: "sitemap.xml",
        },
      }),
    ],
  ],

  themeConfig:
    /** @type {import('@docusaurus/preset-classic').ThemeConfig} */
    ({
      image: "img/og-default.png",

      metadata: [
        {
          name: "description",
          content:
            "FluxRT - build AI agent apps in YAML. Multi-agent apps, MCP, hooks, credentials, and a clear module toolkit.",
        },
        { name: "keywords", content: "AI agents, LLM, YAML, MCP, multi-agent, declarative, OpenAI, Anthropic, DeepSeek" },
        { name: "theme-color", content: "#A78BFA" },
        { name: "robots", content: "index, follow" },
        { name: "msvalidate.01", content: "BC6F5335D6247EA4DA70816F635BDD2B" },
        { name: "twitter:card", content: "summary_large_image" },
        { name: "twitter:title", content: "FluxRT - AI agent apps in YAML" },
        { name: "twitter:description", content: "Write FluxRT applications in YAML: agents, tools, MCP, hooks, security." },
        { property: "og:type", content: "website" },
        { property: "og:site_name", content: "FluxRT" },
        { property: "og:title", content: "FluxRT - AI agent apps in YAML" },
        { property: "og:description", content: "Write FluxRT applications in YAML: agents, tools, MCP, hooks, security." },
      ],

      navbar: {
        // The logo (ribbon "D") plays the initial → reads "FluxRT".
        title: "igitorn",
        logo: {
          alt: "FluxRT",
          src: "img/fluxrt-mark-light.svg",
          srcDark: "img/fluxrt-mark-dark.svg",
          width: 28,
          height: 28,
          className: "brand-logo",
        },
        hideOnScroll: false,
        items: [
          {
            type: "docSidebar",
            sidebarId: "guideSidebar",
            position: "left",
            label: "Language",
          },
          {
            type: "docSidebar",
            sidebarId: "modulesSidebar",
            position: "left",
            label: "Reference",
          },
          {
            to: "/docs/tutorial/",
            position: "left",
            label: "Tutorial",
          },
          {
            to: "/docs/concepts/",
            position: "left",
            label: "Concepts",
          },
          {
            href: "https://github.com/fluxrt/fluxrt",
            position: "right",
            className: "header-github-link",
            "aria-label": "GitHub repository",
          },
        ],
      },

      footer: {
        style: "light",
        logo: {
          alt: "FluxRT",
          src: "img/fluxrt-mark-light.svg",
          width: 30,
          height: 30,
          className: "brand-logo",
        },
        links: [
          {
            title: "Documentation",
            items: [
              { label: "Getting started", to: "/docs/language/getting-started" },
              { label: "Language reference", to: "/docs/language/" },
              { label: "Module reference", to: "/docs/reference/modules/" },
              { label: "Concepts", to: "/docs/concepts/" },
            ],
          },
          {
            title: "Build apps",
            items: [
              { label: "Tutorial", to: "/docs/tutorial/" },
              { label: "YAML building blocks", to: "/docs/concepts/yaml-surface" },
              { label: "Deployment", to: "/docs/deployment/" },
            ],
          },
          {
            title: "Project",
            items: [
              { label: "Versioning", to: "/docs/versioning" },
              { label: "GitHub", href: "https://github.com/fluxrt/fluxrt" },
              { label: "Issues", href: "https://github.com/fluxrt/fluxrt/issues" },
            ],
          },
        ],
        copyright: `© ${new Date().getFullYear()} FluxRT`,
      },

      prism: {
        theme: prismThemes.oneLight,
        darkTheme: prismThemes.oneDark,
        additionalLanguages: [
          "bash",
          "yaml",
          "toml",
          "json",
          "diff",
          "ini",
          "docker",
          "python",
          "tsx",
        ],
      },

      mermaid: {
        // Force the dark palette in both color modes so diagrams stay
        // legible whether the docs page is light or dark - they are
        // self-contained dark cards either way.
        theme: { light: "dark", dark: "dark" },
        options: {
          fontFamily:
            "Inter, -apple-system, BlinkMacSystemFont, sans-serif",
          themeVariables: {
            // Brand palette
            primaryColor: "#1A1A1A",
            primaryTextColor: "#E6E6E6",
            primaryBorderColor: "#A78BFA",
            secondaryColor: "#141414",
            secondaryTextColor: "#E6E6E6",
            secondaryBorderColor: "#3B82F6",
            tertiaryColor: "#0D0D0D",
            tertiaryTextColor: "#E6E6E6",
            tertiaryBorderColor: "#3B82F6",
            // Edges and labels
            lineColor: "#7C7C8A",
            textColor: "#E6E6E6",
            edgeLabelBackground: "#0D0D0D",
            // Default node colors (used when no classDef is applied)
            mainBkg: "#1A1A1A",
            secondBkg: "#141414",
            nodeBorder: "#A78BFA",
            nodeTextColor: "#E6E6E6",
            // Subgraph / cluster colors
            clusterBkg: "rgba(167, 139, 250, 0.05)",
            clusterBorder: "#3B82F6",
            titleColor: "#E6E6E6",
            // Sequence diagram specifics
            actorBkg: "#1A1A1A",
            actorBorder: "#A78BFA",
            actorTextColor: "#E6E6E6",
            actorLineColor: "#7C7C8A",
            signalColor: "#E6E6E6",
            signalTextColor: "#E6E6E6",
            labelBoxBkgColor: "#1A1A1A",
            labelBoxBorderColor: "#A78BFA",
            labelTextColor: "#E6E6E6",
            loopTextColor: "#E6E6E6",
            noteBkgColor: "#0D0D0D",
            noteBorderColor: "#3B82F6",
            noteTextColor: "#E6E6E6",
            activationBkgColor: "#1A1A1A",
            activationBorderColor: "#A78BFA",
            sequenceNumberColor: "#0D0D0D",
            // Page background stays transparent so the card sits on
            // the docs surface without a hard rectangle.
            background: "transparent",
          },
        },
      },

      colorMode: {
        defaultMode: "dark",
        disableSwitch: false,
        respectPrefersColorScheme: true,
      },

      tableOfContents: {
        minHeadingLevel: 2,
        maxHeadingLevel: 4,
      },

      docs: {
        sidebar: {
          hideable: true,
          autoCollapseCategories: false,
        },
      },
    }),
};

module.exports = config;
