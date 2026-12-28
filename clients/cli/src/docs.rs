#[derive(Debug)]
pub struct EmbeddedDocEntry {
    pub slug: &'static str,
    pub raw_path: &'static str,
    pub category: &'static str,
    pub title: &'static str,
    pub description: &'static str,
    pub body: &'static str,
}

include!(concat!(env!("OUT_DIR"), "/embedded_docs.rs"));

#[derive(Debug, Clone)]
pub struct DocSection {
    pub level: usize,
    pub heading: String,
    pub anchor: String,
    pub start_line: usize,
    pub end_line: usize,
}

const AUTO_OUTLINE_LINE_THRESHOLD: usize = 520;
const AUTO_OUTLINE_PREVIEW_LINES: usize = 140;

pub fn normalize_doc_query_target(raw: &str) -> String {
    let mut s = raw.trim();
    for prefix in [
        "https://tidert.dev/docs/",
        "http://tidert.dev/docs/",
        "https://tidert.dev/docs",
        "/docs/",
        "docs/",
    ] {
        if let Some(rest) = s.strip_prefix(prefix) {
            s = rest;
            break;
        }
    }
    s = s.trim_matches('/');
    if let Some(stripped) = s.strip_suffix(".mdx").or_else(|| s.strip_suffix(".md")) {
        s = stripped;
    }
    if let Some(stripped) = s.strip_suffix("/index") {
        s = stripped;
    }
    if s.is_empty() {
        "index".to_string()
    } else {
        s.to_string()
    }
}

pub fn resolve_doc(
    target: &str,
) -> Result<&'static EmbeddedDocEntry, Vec<&'static EmbeddedDocEntry>> {
    let norm = normalize_doc_query_target(target);
    let low = norm.to_lowercase();

    for doc in EMBEDDED_DOCS {
        if doc.slug.eq_ignore_ascii_case(&low) || doc.raw_path.eq_ignore_ascii_case(&low) {
            return Ok(doc);
        }
    }

    // Prefer exact built-in module match when given a bare module name (e.g. `tide docs rag` or `tide docs mcp`)
    if !low.contains('/') {
        let mod_slug = format!("reference/modules/{low}");
        if let Some(doc) = EMBEDDED_DOCS
            .iter()
            .find(|d| d.slug.eq_ignore_ascii_case(&mod_slug))
        {
            return Ok(doc);
        }
        let howto_slug = format!("howtos/{low}");
        if let Some(doc) = EMBEDDED_DOCS
            .iter()
            .find(|d| d.slug.eq_ignore_ascii_case(&howto_slug))
        {
            return Ok(doc);
        }
    }

    let suffix = format!("/{low}");
    let candidates: Vec<&'static EmbeddedDocEntry> = EMBEDDED_DOCS
        .iter()
        .filter(|d| {
            d.slug.to_lowercase().ends_with(&suffix) || d.raw_path.to_lowercase().ends_with(&suffix)
        })
        .collect();

    if candidates.len() == 1 {
        return Ok(candidates[0]);
    }
    if !candidates.is_empty() {
        return Err(candidates);
    }

    // Category prefix match (e.g. `tide docs howtos` or `tide docs api/reference`)
    let prefix = format!("{low}/");
    let cat_children: Vec<&'static EmbeddedDocEntry> = EMBEDDED_DOCS
        .iter()
        .filter(|d| d.slug.to_lowercase().starts_with(&prefix))
        .collect();
    if !cat_children.is_empty() {
        return Err(cat_children);
    }

    Err(Vec::new())
}

pub fn parse_sections(body: &str) -> Vec<DocSection> {
    let lines: Vec<&str> = body.lines().collect();
    let mut raw_sections: Vec<(usize, String, String, usize)> = Vec::new();
    let mut in_fence = false;

    for (idx, line) in lines.iter().enumerate() {
        let trimmed = line.trim_start();
        if trimmed.starts_with("```") {
            in_fence = !in_fence;
            continue;
        }
        if in_fence || !trimmed.starts_with('#') {
            continue;
        }
        let level = trimmed.chars().take_while(|&c| c == '#').count();
        if !(1..=4).contains(&level) {
            continue;
        }
        let after = trimmed[level..].trim();
        if after.is_empty() {
            continue;
        }
        let (clean_heading, explicit_anchor) = split_heading_anchor(after);
        let anchor = explicit_anchor.unwrap_or_else(|| slugify_anchor(&clean_heading));
        if !anchor.is_empty() {
            raw_sections.push((level, clean_heading, anchor, idx));
        }
    }

    let mut sections = Vec::with_capacity(raw_sections.len());
    for i in 0..raw_sections.len() {
        let (level, ref heading, ref anchor, start_line) = raw_sections[i];
        let mut end_line = lines.len();
        for &(next_level, _, _, next_start) in &raw_sections[i + 1..] {
            if next_level <= level {
                end_line = next_start;
                break;
            }
        }
        sections.push(DocSection {
            level,
            heading: heading.clone(),
            anchor: anchor.clone(),
            start_line,
            end_line,
        });
    }
    sections
}

fn split_heading_anchor(heading: &str) -> (String, Option<String>) {
    if let Some(open) = heading.rfind("[#") {
        if heading.ends_with(']') && open + 2 < heading.len() - 1 {
            let anchor = heading[open + 2..heading.len() - 1].trim().to_lowercase();
            let clean = heading[..open].trim().to_string();
            if !anchor.is_empty() {
                return (clean, Some(anchor));
            }
        }
    }
    (heading.to_string(), None)
}

pub fn slugify_anchor(heading: &str) -> String {
    let mut out = String::new();
    let mut prev_dash = false;
    for ch in heading.chars() {
        if ch == '`' || ch == '\'' || ch == '"' {
            continue;
        }
        if ch.is_ascii_alphanumeric() {
            out.push(ch.to_ascii_lowercase());
            prev_dash = false;
        } else if !prev_dash && !out.is_empty() {
            out.push('-');
            prev_dash = true;
        }
    }
    while out.ends_with('-') {
        out.pop();
    }
    out
}

pub fn format_catalog_index(category_filter: Option<&str>) -> String {
    let mut out = String::new();
    let filter_norm = category_filter
        .map(normalize_doc_query_target)
        .filter(|s| !s.is_empty() && s != "all");

    out.push_str(&format!(
        "TideRT Embedded Documentation ({} pages compiled into `tide`)\n",
        EMBEDDED_DOCS.len()
    ));
    out.push_str("Usage:\n");
    out.push_str(
        "  tide docs <slug>              Read a page (e.g. `tide docs howtos/connect-your-saas`)\n",
    );
    out.push_str("  tide docs <slug>#<section>    Read one section only (e.g. `tide docs api/reference/objects#approval`)\n");
    out.push_str(
        "  tide docs <slug> --outline    List `#section` anchors and line counts of a page\n",
    );
    out.push_str("  tide docs search <keywords>   Search titles, section headings, and content\n");
    out.push_str(
        "  tide llms <agent-id>          Fetch live `/v1/agents/<id>/llms.txt` from runtime\n",
    );

    let categories: &[(&str, &str)] = &[
        ("getting-started", "Getting Started"),
        ("howtos", "How-To Guides (`howtos/*`)"),
        (
            "reference/modules",
            "Built-in Modules (`reference/modules/*`)",
        ),
        ("language", "App YAML & Language (`language/*`)"),
        ("api", "Client API /v1 Guides (`api/*`)"),
        (
            "api/reference",
            "Client API /v1 Wire Reference (`api/reference/*`)",
        ),
        ("gateway", "Model Gateway (`gateway/*`)"),
        ("deployment", "Deployment (`deployment/*`)"),
        ("concepts", "Core Concepts (`concepts/*`)"),
        ("reference", "Runtime Reference (`reference/*`)"),
        ("tutorial", "Tutorials (`tutorial/*`)"),
        ("examples", "Examples (`examples/*`)"),
    ];

    for &(cat_key, cat_label) in categories {
        if let Some(ref f) = filter_norm {
            if !cat_key.eq_ignore_ascii_case(f) && !cat_key.starts_with(&format!("{f}/")) {
                continue;
            }
        }
        let entries: Vec<&EmbeddedDocEntry> = EMBEDDED_DOCS
            .iter()
            .filter(|d| d.category == cat_key)
            .collect();
        if entries.is_empty() {
            continue;
        }
        out.push_str(&format!("\n## {cat_label} ({})\n", entries.len()));
        if filter_norm.is_none() && cat_key == "reference/modules" {
            let names: Vec<&str> = entries
                .iter()
                .filter_map(|d| d.slug.strip_prefix("reference/modules/"))
                .collect();
            out.push_str(&format!(
                "  Modules (`tide docs reference/modules/<name>`): {}\n",
                names.join(", ")
            ));
            continue;
        }
        for d in entries {
            if filter_norm.is_some() && !d.description.is_empty() {
                out.push_str(&format!(
                    "  - {:<36} {} - {}\n",
                    d.slug, d.title, d.description
                ));
            } else {
                out.push_str(&format!("  - {:<36} {}\n", d.slug, d.title));
            }
        }
    }
    out
}

pub fn format_doc_outline(doc: &EmbeddedDocEntry) -> String {
    let total_lines = doc.body.lines().count();
    let mut out = format!("# {} (`{}` - {} lines)\n", doc.title, doc.slug, total_lines);
    if !doc.description.is_empty() {
        out.push_str(&format!("{}\n", doc.description));
    }
    out.push_str("\nSections:\n");
    for sec in parse_sections(doc.body) {
        if sec.level == 1 {
            continue;
        }
        let indent = "  ".repeat(sec.level.saturating_sub(1));
        let span = sec.end_line.saturating_sub(sec.start_line);
        out.push_str(&format!(
            "{indent}- `tide docs {}#{}` : {} ({} lines)\n",
            doc.slug, sec.anchor, sec.heading, span
        ));
    }
    out
}

pub fn format_doc_view(
    doc: &EmbeddedDocEntry,
    section_query: Option<&str>,
    outline_only: bool,
    full: bool,
) -> Result<String, String> {
    if outline_only {
        return Ok(format_doc_outline(doc));
    }

    let lines: Vec<&str> = doc.body.lines().collect();
    if let Some(raw_sec) = section_query.map(str::trim).filter(|s| !s.is_empty()) {
        let wanted = slugify_anchor(raw_sec);
        let raw_low = raw_sec.trim_start_matches('#').to_lowercase();
        let sections = parse_sections(doc.body);

        let matched = sections
            .iter()
            .find(|s| s.anchor == raw_low || s.anchor == wanted)
            .or_else(|| {
                sections.iter().find(|s| {
                    s.anchor.contains(&wanted)
                        || (!wanted.is_empty() && s.heading.to_lowercase().contains(&raw_low))
                })
            });

        if let Some(sec) = matched {
            let slice = lines[sec.start_line..sec.end_line.min(lines.len())].join("\n");
            return Ok(format!(
                "Source: `tide docs {}#{}` ({})\n\n{}\n",
                doc.slug, sec.anchor, doc.title, slice
            ));
        }

        let available: Vec<String> = sections
            .iter()
            .filter(|s| s.level >= 2)
            .map(|s| format!("  - `tide docs {}#{}` ({})", doc.slug, s.anchor, s.heading))
            .collect();
        return Err(format!(
            "Section `#{raw_sec}` not found in `{}`.\nAvailable sections:\n{}",
            doc.slug,
            available.join("\n")
        ));
    }

    if !full && lines.len() > AUTO_OUTLINE_LINE_THRESHOLD {
        let preview = lines[..AUTO_OUTLINE_PREVIEW_LINES.min(lines.len())].join("\n");
        let sections = parse_sections(doc.body);
        let mut out = format!(
            "Source: `tide docs {}` ({} lines total; showing lead + section index to keep context compact)\n\n{}\n\n---\n## Section Index (`tide docs {}#<anchor>` or `--full`)\n",
            doc.slug,
            lines.len(),
            preview,
            doc.slug
        );
        for sec in sections.into_iter().filter(|s| s.level == 2) {
            let span = sec.end_line.saturating_sub(sec.start_line);
            out.push_str(&format!(
                "- `tide docs {}#{}` : {} ({} lines)\n",
                doc.slug, sec.anchor, sec.heading, span
            ));
        }
        out.push_str(&format!(
            "\nTip: read a single section with `tide docs {}#<anchor>` or the entire {} lines with `tide docs {} --full`.\n",
            doc.slug,
            lines.len(),
            doc.slug
        ));
        return Ok(out);
    }

    Ok(format!(
        "Source: `tide docs {}`\n\n{}\n",
        doc.slug, doc.body
    ))
}

pub fn search_embedded_docs(query: &str, limit: usize) -> String {
    let tokens: Vec<String> = query
        .split(|c: char| !c.is_ascii_alphanumeric() && c != '_' && c != '-')
        .map(|t| t.trim().to_lowercase())
        .filter(|t| t.len() >= 2)
        .collect();

    if tokens.is_empty() {
        return format_catalog_index(None);
    }

    struct Hit {
        score: usize,
        doc: &'static EmbeddedDocEntry,
        best_anchor: Option<(String, String)>,
        snippet: Option<String>,
    }

    let mut hits: Vec<Hit> = Vec::new();

    for doc in EMBEDDED_DOCS {
        let slug_low = doc.slug.to_lowercase();
        let title_low = doc.title.to_lowercase();
        let desc_low = doc.description.to_lowercase();
        let body_low = doc.body.to_lowercase();

        let mut score = 0usize;
        let mut matched_tokens = 0usize;

        for tok in &tokens {
            let mut tok_hit = false;
            if slug_low == *tok || slug_low.ends_with(&format!("/{tok}")) {
                score += 45;
                tok_hit = true;
            } else if slug_low.contains(tok) {
                score += 22;
                tok_hit = true;
            }
            if title_low.contains(tok) {
                score += 18;
                tok_hit = true;
            }
            if desc_low.contains(tok) {
                score += 8;
                tok_hit = true;
            }
            let body_matches = body_low.matches(tok.as_str()).count();
            if body_matches > 0 {
                score += body_matches.min(6) * 2;
                tok_hit = true;
            }
            if tok_hit {
                matched_tokens += 1;
            }
        }

        if score == 0 {
            continue;
        }
        // Multi-token coverage bonus
        if matched_tokens == tokens.len() && tokens.len() > 1 {
            score += 25;
        }

        let sections = parse_sections(doc.body);
        let mut best_sec: Option<(usize, String, String)> = None;
        for sec in sections.into_iter().filter(|s| s.level >= 2) {
            let h_low = sec.heading.to_lowercase();
            let a_low = sec.anchor.to_lowercase();
            let sec_hits = tokens
                .iter()
                .filter(|t| h_low.contains(t.as_str()) || a_low.contains(t.as_str()))
                .count();
            if sec_hits > 0 {
                let s_score = sec_hits * 12;
                if best_sec.as_ref().is_none_or(|(prev, _, _)| s_score > *prev) {
                    best_sec = Some((s_score, sec.anchor, sec.heading));
                }
            }
        }
        if let Some((sec_bonus, _, _)) = &best_sec {
            score += *sec_bonus;
        }

        let snippet = doc
            .body
            .lines()
            .map(str::trim)
            .find(|l| {
                !l.is_empty()
                    && !l.starts_with('#')
                    && !l.starts_with("```")
                    && tokens.iter().any(|t| l.to_lowercase().contains(t.as_str()))
            })
            .map(|l| {
                if l.chars().count() > 130 {
                    let mut s: String = l.chars().take(127).collect();
                    s.push_str("...");
                    s
                } else {
                    l.to_string()
                }
            });

        hits.push(Hit {
            score,
            doc,
            best_anchor: best_sec.map(|(_, a, h)| (a, h)),
            snippet,
        });
    }

    hits.sort_by(|a, b| {
        b.score
            .cmp(&a.score)
            .then_with(|| a.doc.slug.cmp(b.doc.slug))
    });
    hits.truncate(limit.max(1));

    if hits.is_empty() {
        return format!(
            "No embedded TideRT documentation matched `{query}`.\nRun `tide docs` to browse all categories and built-in modules.\n"
        );
    }

    let mut out = format!(
        "Top {} TideRT documentation match(es) for `{query}`:\n\n",
        hits.len()
    );
    for hit in hits {
        out.push_str(&format!(
            "- `tide docs {}` : {}\n",
            hit.doc.slug, hit.doc.title
        ));
        if !hit.doc.description.is_empty() {
            out.push_str(&format!("    {}\n", hit.doc.description));
        }
        if let Some((anchor, heading)) = hit.best_anchor {
            out.push_str(&format!(
                "    Section: `tide docs {}#{}` ({})\n",
                hit.doc.slug, anchor, heading
            ));
        } else if let Some(snip) = hit.snippet {
            out.push_str(&format!("    Match: {snip}\n"));
        }
    }
    out
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn embeds_tidert_docs_and_api_reference_with_zero_vendor_strings() {
        assert!(
            EMBEDDED_DOCS.len() >= 140,
            "Expected >= 140 embedded TideRT docs from ../../docs, got {}",
            EMBEDDED_DOCS.len()
        );

        // Must cover every core documentation surface
        for required_slug in [
            "howtos/connect-your-saas",
            "howtos/build-a-coding-assistant",
            "howtos/use-your-existing-users",
            "howtos/build-a-rag-bot",
            "reference/modules/mcp",
            "reference/modules/rag",
            "reference/modules/filesystem",
            "reference/modules/bash",
            "reference/modules/agent_spawn",
            "language/modes",
            "language/guard",
            "language/client-manifest",
            "language/app-yaml-reference",
            "api/api-index",
            "api/api-conversations",
            "api/api-your-interface",
            "api/reference/events",
            "api/reference/objects",
            "api/reference/conversations",
        ] {
            assert!(
                resolve_doc(required_slug).is_ok(),
                "Missing required embedded doc slug: {required_slug}"
            );
        }

        // Raw numbered path and full tidert.dev URL must also resolve cleanly
        assert_eq!(
            resolve_doc("language/42-modes").unwrap().slug,
            "language/modes"
        );
        assert_eq!(
            resolve_doc("https://tidert.dev/docs/howtos/connect-your-saas")
                .unwrap()
                .slug,
            "howtos/connect-your-saas"
        );

        // Generated OpenAPI MDX `<TypeTable>` must be converted to clean Markdown bullets (zero `<TypeTable` leak)
        let objects = resolve_doc("api/reference/objects").unwrap();
        assert!(!objects.body.contains("<TypeTable"));
        let approval_sec =
            format_doc_view(objects, Some("approval"), false, false).expect("approval section");
        assert!(approval_sec.contains("## Approval"));

        // Zero prohibited vendor names in any embedded doc
        for d in EMBEDDED_DOCS {
            let low = d.body.to_lowercase();
            assert!(
                !low.contains("nzela") && !low.contains("digitorn"),
                "Embedded doc `{}` contains prohibited vendor string",
                d.slug
            );
        }
    }

    #[test]
    fn every_tide_docs_reference_in_bundled_agent_resolves_cleanly() {
        let sources = [
            crate::bundled_agent::EMBEDDED_APP_YAML,
            crate::bundled_agent::EMBEDDED_SKILL_ARCHITECT,
            crate::bundled_agent::EMBEDDED_SKILL_REVIEW,
            crate::bundled_agent::EMBEDDED_SKILL_TEST,
            crate::bundled_agent::EMBEDDED_SKILL_BUILD_AGENT,
            crate::bundled_agent::EMBEDDED_SKILL_AGENTIC_SYSTEM,
            crate::bundled_agent::EMBEDDED_SKILL_CODING_AGENT,
            crate::bundled_agent::EMBEDDED_SKILL_CONNECT_SAAS,
            crate::bundled_agent::EMBEDDED_SKILL_FULLSTACK_APP,
            crate::bundled_agent::EMBEDDED_SKILL_BUILD_CLIENT,
        ];

        let mut checked = 0usize;
        for src in sources {
            for segment in src.split("`tide docs ").skip(1) {
                let Some((inside_ticks, _)) = segment.split_once('`') else {
                    continue;
                };
                let cmd_args = inside_ticks.trim();
                if cmd_args.is_empty()
                    || cmd_args == "..."
                    || cmd_args.starts_with("search ")
                    || cmd_args.starts_with("list")
                    || cmd_args.contains('<')
                    || cmd_args.contains('*')
                {
                    continue;
                }
                let first_arg = cmd_args.split_whitespace().next().unwrap_or("");
                if first_arg.starts_with('-') {
                    continue;
                }
                let (slug_part, sec_part) = match first_arg.split_once('#') {
                    Some((s, a)) => (s, Some(a)),
                    None => (first_arg, None),
                };
                let doc = resolve_doc(slug_part).unwrap_or_else(|_| {
                    panic!("Bundled skill references unknown doc `tide docs {cmd_args}`")
                });
                if let Some(anchor) = sec_part {
                    format_doc_view(doc, Some(anchor), false, false).unwrap_or_else(|e| {
                        panic!(
                            "Bundled skill references missing section `tide docs {cmd_args}`: {e}"
                        )
                    });
                }
                checked += 1;
            }
        }
        assert!(
            checked >= 15,
            "Expected bundled agent & skills to verify >= 15 concrete `tide docs` references, checked {checked}"
        );
    }
}
