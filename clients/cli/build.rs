use std::collections::{BTreeMap, BTreeSet};
use std::env;
use std::fs;
use std::path::{Path, PathBuf};

struct RawDoc {
    slug: String,
    raw_path: String,
    category: String,
    title: String,
    description: String,
    body: String,
}

fn main() {
    println!("cargo:rerun-if-changed=build.rs");

    let manifest_dir =
        PathBuf::from(env::var("CARGO_MANIFEST_DIR").expect("CARGO_MANIFEST_DIR missing"));
    let repo_root = manifest_dir.join("../..");
    let docs_root = repo_root.join("docs");
    let api_ref_root = repo_root.join("docs-web/content/docs/api/reference");
    let openapi_spec = repo_root.join("runtime/internal/transport/server/openapi/v1.yaml");

    if openapi_spec.exists() {
        println!("cargo:rerun-if-changed={}", openapi_spec.display());
    }

    let mut collected: Vec<RawDoc> = Vec::new();
    let mut seen_slugs: BTreeSet<String> = BTreeSet::new();

    if docs_root.is_dir() {
        println!("cargo:rerun-if-changed={}", docs_root.display());
        let mut files = Vec::new();
        collect_doc_files(&docs_root, &docs_root, true, &mut files);
        files.sort();

        for path in files {
            println!("cargo:rerun-if-changed={}", path.display());
            let Ok(raw) = fs::read_to_string(&path) else {
                continue;
            };
            let rel = path
                .strip_prefix(&docs_root)
                .unwrap_or(&path)
                .to_string_lossy()
                .replace('\\', "/");
            if let Some(doc) = parse_markdown_doc(&rel, &raw, false) {
                if seen_slugs.insert(doc.slug.clone()) {
                    collected.push(doc);
                }
            }
        }
    }

    if api_ref_root.is_dir() {
        println!("cargo:rerun-if-changed={}", api_ref_root.display());
        let mut ref_files = Vec::new();
        collect_doc_files(&api_ref_root, &api_ref_root, false, &mut ref_files);
        ref_files.sort();

        for path in ref_files {
            println!("cargo:rerun-if-changed={}", path.display());
            let Ok(raw) = fs::read_to_string(&path) else {
                continue;
            };
            let sub = path
                .strip_prefix(&api_ref_root)
                .unwrap_or(&path)
                .to_string_lossy()
                .replace('\\', "/");
            let rel = format!("api/reference/{sub}");
            if let Some(doc) = parse_markdown_doc(&rel, &raw, true) {
                if seen_slugs.insert(doc.slug.clone()) {
                    collected.push(doc);
                }
            }
        }
    }

    collected.sort_by(|a, b| {
        category_rank(&a.category)
            .cmp(&category_rank(&b.category))
            .then_with(|| a.slug.cmp(&b.slug))
    });

    let out_dir = PathBuf::from(env::var("OUT_DIR").expect("OUT_DIR missing"));
    let dest = out_dir.join("embedded_docs.rs");
    let mut code = String::with_capacity(collected.len() * 2048 + 256);
    code.push_str("pub const EMBEDDED_DOCS: &[EmbeddedDocEntry] = &[\n");
    for d in &collected {
        code.push_str("    EmbeddedDocEntry {\n");
        code.push_str(&format!("        slug: {:?},\n", d.slug));
        code.push_str(&format!("        raw_path: {:?},\n", d.raw_path));
        code.push_str(&format!("        category: {:?},\n", d.category));
        code.push_str(&format!("        title: {:?},\n", d.title));
        code.push_str(&format!("        description: {:?},\n", d.description));
        code.push_str(&format!("        body: {:?},\n", d.body));
        code.push_str("    },\n");
    }
    code.push_str("];\n");

    fs::write(&dest, code).expect("failed writing embedded_docs.rs");
}

fn collect_doc_files(root: &Path, dir: &Path, skip_root_non_pages: bool, out: &mut Vec<PathBuf>) {
    println!("cargo:rerun-if-changed={}", dir.display());
    let Ok(entries) = fs::read_dir(dir) else {
        return;
    };
    let mut children: Vec<PathBuf> = entries.filter_map(|e| e.ok().map(|x| x.path())).collect();
    children.sort();

    for path in children {
        let Some(name) = path.file_name().and_then(|n| n.to_str()) else {
            continue;
        };
        if path.is_dir() {
            if skip_root_non_pages && dir == root && matches!(name, "assets" | "design") {
                continue;
            }
            collect_doc_files(root, &path, skip_root_non_pages, out);
        } else if path.is_file() {
            if skip_root_non_pages && dir == root && name == "README.md" {
                continue;
            }
            if name.ends_with(".md") || name.ends_with(".mdx") {
                out.push(path);
            }
        }
    }
}

fn parse_markdown_doc(rel: &str, raw: &str, is_generated_mdx: bool) -> Option<RawDoc> {
    let normalized = raw.replace("\r\n", "\n");
    let (meta, raw_body) = split_frontmatter(&normalized);

    let raw_no_ext = rel
        .strip_suffix(".mdx")
        .or_else(|| rel.strip_suffix(".md"))
        .unwrap_or(rel)
        .to_string();

    let (dir, file_stem) = match raw_no_ext.rsplit_once('/') {
        Some((d, f)) => (d, f),
        None => ("", raw_no_ext.as_str()),
    };

    let stripped_stem = strip_numeric_prefix(file_stem);
    let fm_slug = meta.get("slug").map(|s| unquote(s)).unwrap_or_default();
    let is_index = fm_slug == "/"
        || (fm_slug.ends_with('/') && fm_slug.trim_matches('/') == dir)
        || matches!(stripped_stem, "index" | "README");

    let effective_stem = if is_index {
        "index".to_string()
    } else if let Some(id) = meta.get("id").map(|s| unquote(s)).filter(|s| !s.is_empty()) {
        id
    } else {
        stripped_stem.to_string()
    };

    let slug = if effective_stem == "index" {
        if dir.is_empty() {
            "index".to_string()
        } else {
            dir.to_string()
        }
    } else if dir.is_empty() {
        effective_stem
    } else {
        format!("{dir}/{effective_stem}")
    };

    let category = compute_category(&slug);

    let cleaned_body = if is_generated_mdx {
        clean_generated_api_mdx(raw_body)
    } else {
        clean_admonitions(raw_body)
    };
    let trimmed_body = cleaned_body.trim().to_string();
    if trimmed_body.is_empty() {
        return None;
    }

    let (extracted_h1, body_after_h1) = extract_leading_h1(&trimmed_body);
    let title = meta
        .get("title")
        .map(|s| unquote(s))
        .filter(|s| !s.is_empty())
        .or(extracted_h1)
        .unwrap_or_else(|| slug.clone());

    let description = meta
        .get("description")
        .map(|s| unquote(s))
        .filter(|s| !s.is_empty())
        .unwrap_or_else(|| first_prose_sentence(body_after_h1));

    let final_body = if trimmed_body.starts_with("# ") {
        trimmed_body
    } else {
        format!("# {title}\n\n{trimmed_body}")
    };

    Some(RawDoc {
        slug,
        raw_path: raw_no_ext,
        category,
        title,
        description,
        body: final_body,
    })
}

fn split_frontmatter(text: &str) -> (BTreeMap<String, String>, &str) {
    let mut meta = BTreeMap::new();
    let Some(rest) = text.strip_prefix("---\n") else {
        return (meta, text);
    };
    let Some(end_idx) = rest.find("\n---\n") else {
        return (meta, text);
    };
    let fm_block = &rest[..end_idx];
    for line in fm_block.lines() {
        if let Some((k, v)) = line.split_once(':') {
            let key = k.trim();
            if !key.is_empty() && key.chars().all(|c| c.is_ascii_alphanumeric() || c == '_') {
                meta.insert(key.to_string(), v.trim().to_string());
            }
        }
    }
    (meta, &rest[end_idx + 5..])
}

fn unquote(v: &str) -> String {
    let s = v.trim();
    if s.len() >= 2
        && ((s.starts_with('"') && s.ends_with('"')) || (s.starts_with('\'') && s.ends_with('\'')))
    {
        s[1..s.len() - 1].replace("\\\"", "\"").replace("''", "'")
    } else {
        s.to_string()
    }
}

fn strip_numeric_prefix(stem: &str) -> &str {
    let bytes = stem.as_bytes();
    let mut i = 0;
    while i < bytes.len() && bytes[i].is_ascii_digit() {
        i += 1;
    }
    if i > 0 && i < bytes.len() && matches!(bytes[i], b'-' | b'_' | b'.') {
        return &stem[i + 1..];
    }
    // Also handle e.g. `04b-builtin-tools` -> `builtin-tools` when no frontmatter `id` is set
    if i > 0
        && i + 1 < bytes.len()
        && bytes[i].is_ascii_lowercase()
        && matches!(bytes[i + 1], b'-' | b'_' | b'.')
    {
        return &stem[i + 2..];
    }
    stem
}

fn compute_category(slug: &str) -> String {
    if slug.starts_with("reference/modules") {
        "reference/modules".to_string()
    } else if slug.starts_with("api/reference") {
        "api/reference".to_string()
    } else if let Some((top, _)) = slug.split_once('/') {
        top.to_string()
    } else {
        "getting-started".to_string()
    }
}

fn category_rank(cat: &str) -> usize {
    match cat {
        "getting-started" => 0,
        "howtos" => 1,
        "reference/modules" => 2,
        "language" => 3,
        "api" => 4,
        "api/reference" => 5,
        "gateway" => 6,
        "deployment" => 7,
        "concepts" => 8,
        "reference" => 9,
        "tutorial" => 10,
        "examples" => 11,
        _ => 12,
    }
}

fn extract_leading_h1(body: &str) -> (Option<String>, &str) {
    let trimmed = body.trim_start();
    if let Some(after_hash) = trimmed.strip_prefix("# ") {
        if let Some((h1, rest)) = after_hash.split_once('\n') {
            return (
                Some(h1.trim().replace('`', "")),
                rest.trim_start_matches('\n'),
            );
        }
    }
    (None, trimmed)
}

fn first_prose_sentence(body: &str) -> String {
    let mut in_fence = false;
    let mut paragraph = String::new();
    for line in body.lines() {
        let t = line.trim();
        if t.starts_with("```") {
            in_fence = !in_fence;
            continue;
        }
        if in_fence {
            continue;
        }
        if t.is_empty() {
            if !paragraph.is_empty() {
                break;
            }
            continue;
        }
        if t.starts_with('#')
            || t.starts_with('|')
            || t.starts_with(":::")
            || t.starts_with('<')
            || t.starts_with("{/*")
            || t.starts_with("![")
        {
            if !paragraph.is_empty() {
                break;
            }
            continue;
        }
        if !paragraph.is_empty() {
            paragraph.push(' ');
        }
        paragraph.push_str(t);
    }
    let clean = strip_inline_markdown(&paragraph);
    if clean.is_empty() {
        return String::new();
    }
    let end = clean
        .char_indices()
        .find(|&(idx, ch)| {
            matches!(ch, '.' | '!' | '?')
                && clean[idx + ch.len_utf8()..]
                    .chars()
                    .next()
                    .is_none_or(|n| n.is_whitespace())
        })
        .map(|(idx, ch)| idx + ch.len_utf8())
        .unwrap_or(clean.len());
    let sentence = clean[..end].trim();
    truncate_chars(sentence, 180)
}

fn strip_inline_markdown(s: &str) -> String {
    let mut out = String::with_capacity(s.len());
    let chars: Vec<char> = s.chars().collect();
    let mut i = 0;
    while i < chars.len() {
        if chars[i] == '[' {
            if let Some(close_br) = chars[i + 1..].iter().position(|&c| c == ']') {
                let text_end = i + 1 + close_br;
                if text_end + 1 < chars.len() && chars[text_end + 1] == '(' {
                    if let Some(close_par) = chars[text_end + 2..].iter().position(|&c| c == ')') {
                        for &ch in &chars[i + 1..text_end] {
                            if !matches!(ch, '`' | '*') {
                                out.push(ch);
                            }
                        }
                        i = text_end + 2 + close_par + 1;
                        continue;
                    }
                }
            }
        }
        if !matches!(chars[i], '`' | '*') {
            out.push(chars[i]);
        }
        i += 1;
    }
    out.split_whitespace().collect::<Vec<_>>().join(" ")
}

fn truncate_chars(s: &str, max_chars: usize) -> String {
    if s.chars().count() <= max_chars {
        return s.to_string();
    }
    let mut out: String = s.chars().take(max_chars.saturating_sub(3)).collect();
    out.push_str("...");
    out
}

fn clean_admonitions(body: &str) -> String {
    let mut out = Vec::new();
    let mut in_fence = false;
    for line in body.lines() {
        let trimmed = line.trim_start();
        if trimmed.starts_with("```") {
            in_fence = !in_fence;
            out.push(line.to_string());
            continue;
        }
        if !in_fence {
            if let Some(rest) = line.strip_prefix(":::") {
                let rest_t = rest.trim();
                if rest_t.is_empty() {
                    continue;
                }
                let (kind, title) = match rest_t.split_once(char::is_whitespace) {
                    Some((k, t)) => (k.to_uppercase(), t.trim()),
                    None => (rest_t.to_uppercase(), ""),
                };
                if title.is_empty() {
                    out.push(format!("> **[{kind}]**"));
                } else {
                    out.push(format!("> **[{kind}] {title}**"));
                }
                continue;
            }
        }
        out.push(line.to_string());
    }
    out.join("\n")
}

fn clean_generated_api_mdx(body: &str) -> String {
    let mut out = Vec::new();
    let mut in_fence = false;
    let mut in_type_table = false;

    for line in body.lines() {
        let trimmed = line.trim();
        if trimmed.starts_with("```") {
            in_fence = !in_fence;
            out.push(line.to_string());
            continue;
        }
        if in_fence {
            out.push(line.to_string());
            continue;
        }
        if trimmed.starts_with("{/*") && trimmed.ends_with("*/}") {
            continue;
        }
        if trimmed.starts_with("<TypeTable") {
            in_type_table = true;
            continue;
        }
        if in_type_table {
            if trimmed == "/>" {
                in_type_table = false;
                continue;
            }
            if let Some(formatted) = parse_type_table_entry(trimmed) {
                out.push(formatted);
            }
            continue;
        }
        out.push(line.to_string());
    }
    out.join("\n")
}

fn parse_type_table_entry(line: &str) -> Option<String> {
    if !line.starts_with('"') {
        return None;
    }
    let (field_name, rest) = parse_quoted_prefix(line)?;
    let rest = rest.trim_start();
    let rest = rest.strip_prefix(':')?;

    let desc = if let Some(d_start) = rest.find("description: <>") {
        let after = &rest[d_start + "description: <>".len()..];
        let d_end = after.find("</>")?;
        decode_jsx_inline_fragments(&after[..d_end])
    } else {
        String::new()
    };

    let ty = if let Some(t_start) = rest.find("type: \"") {
        let after = &rest[t_start..];
        let (_, ty_rest) = after.split_once("type: ")?;
        let (parsed_ty, _) = parse_quoted_prefix(ty_rest.trim_start())?;
        parsed_ty
    } else {
        "any".to_string()
    };

    let required = rest.contains("required: true");
    let req_badge = if required { ", required" } else { "" };
    if desc.is_empty() {
        Some(format!("- `{field_name}` (`{ty}`{req_badge})"))
    } else {
        Some(format!("- `{field_name}` (`{ty}`{req_badge}): {desc}"))
    }
}

fn parse_quoted_prefix(s: &str) -> Option<(String, &str)> {
    let mut chars = s.char_indices();
    let (_, first) = chars.next()?;
    if first != '"' {
        return None;
    }
    let mut val = String::new();
    let mut escaped = false;
    for (idx, ch) in chars {
        if escaped {
            match ch {
                'n' => val.push(' '),
                '"' => val.push('"'),
                '\\' => val.push('\\'),
                other => val.push(other),
            }
            escaped = false;
            continue;
        }
        if ch == '\\' {
            escaped = true;
            continue;
        }
        if ch == '"' {
            return Some((val, &s[idx + 1..]));
        }
        val.push(ch);
    }
    None
}

fn decode_jsx_inline_fragments(fragment: &str) -> String {
    let mut out = String::new();
    let mut rest = fragment;
    let mut in_code = false;

    while !rest.is_empty() {
        if let Some(after) = rest.strip_prefix("<code>") {
            out.push('`');
            in_code = true;
            rest = after;
            continue;
        }
        if let Some(after) = rest.strip_prefix("</code>") {
            if in_code {
                out.push('`');
                in_code = false;
            }
            rest = after;
            continue;
        }
        if let Some(after) = rest.strip_prefix('{') {
            let trimmed = after.trim_start();
            if trimmed.starts_with('"') {
                if let Some((lit, rem)) = parse_quoted_prefix(trimmed) {
                    out.push_str(&lit);
                    let rem = rem.trim_start();
                    rest = rem.strip_prefix('}').unwrap_or(rem);
                    continue;
                }
            }
        }
        if let Some(idx) = rest.find(['<', '{']) {
            if idx == 0 {
                let mut ch_it = rest.chars();
                ch_it.next();
                rest = ch_it.as_str();
            } else {
                out.push_str(&rest[..idx]);
                rest = &rest[idx..];
            }
        } else {
            out.push_str(rest);
            break;
        }
    }
    out.split_whitespace().collect::<Vec<_>>().join(" ")
}
