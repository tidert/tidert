use serde_json::{Map, Number, Value};

#[derive(Debug, Clone)]
struct Line {
    number: usize,
    indent: usize,
    text: String,
}

pub fn parse_yaml(raw: &str) -> Result<Value, String> {
    let raw = raw.strip_prefix('\u{feff}').unwrap_or(raw);
    let mut lines = Vec::new();
    for (i, original) in raw.lines().enumerate() {
        if original.trim_start().starts_with('\t') || original.starts_with('\t') {
            return Err(format!(
                "line {}: tabs are not allowed for indentation",
                i + 1
            ));
        }
        let text = strip_comment(original);
        if text.trim().is_empty() || text.trim() == "---" {
            continue;
        }
        let indent = text.len() - text.trim_start().len();
        lines.push(Line {
            number: i + 1,
            indent,
            text: text.trim().to_string(),
        });
    }
    if lines.is_empty() {
        return Ok(Value::Object(Map::new()));
    }
    let mut parser = Parser { lines, pos: 0 };
    let indent = parser.lines[0].indent;
    let value = parser.block(indent)?;
    if let Some(line) = parser.lines.get(parser.pos) {
        return Err(format!("line {}: unexpected indentation", line.number));
    }
    Ok(value)
}

struct Parser {
    lines: Vec<Line>,
    pos: usize,
}

impl Parser {
    fn block(&mut self, indent: usize) -> Result<Value, String> {
        let line = &self.lines[self.pos];
        if is_list_item(&line.text) {
            self.list(indent)
        } else {
            self.map(indent)
        }
    }

    fn map(&mut self, indent: usize) -> Result<Value, String> {
        let mut map = Map::new();
        while let Some(line) = self.lines.get(self.pos).cloned() {
            if line.indent < indent {
                break;
            }
            if line.indent > indent {
                return Err(format!("line {}: unexpected indentation", line.number));
            }
            if is_list_item(&line.text) {
                break;
            }
            let (key, rest) = split_key(&line.text)
                .ok_or_else(|| format!("line {}: expected `key: value`", line.number))?;
            let key = scalar_string(&key).map_err(|e| format!("line {}: {e}", line.number))?;
            self.pos += 1;
            let value = if rest.is_empty() {
                match self.lines.get(self.pos) {
                    Some(next) if next.indent > indent => self.block(next.indent)?,
                    Some(next) if next.indent == indent && is_list_item(&next.text) => {
                        self.list(indent)?
                    }
                    _ => Value::Null,
                }
            } else if rest == "|" || rest == ">" || rest == "|-" || rest == ">-" {
                self.block_scalar(indent, &rest)
            } else {
                inline(&rest).map_err(|e| format!("line {}: {e}", line.number))?
            };
            if map.insert(key.clone(), value).is_some() {
                return Err(format!("line {}: key `{key}` appears twice", line.number));
            }
        }
        Ok(Value::Object(map))
    }

    fn list(&mut self, indent: usize) -> Result<Value, String> {
        let mut items = Vec::new();
        while let Some(line) = self.lines.get(self.pos).cloned() {
            if line.indent != indent || !is_list_item(&line.text) {
                if line.indent > indent {
                    return Err(format!("line {}: unexpected indentation", line.number));
                }
                break;
            }
            let rest = line.text[1..].trim_start().to_string();
            if rest.is_empty() {
                self.pos += 1;
                match self.lines.get(self.pos) {
                    Some(next) if next.indent > indent => items.push(self.block(next.indent)?),
                    _ => items.push(Value::Null),
                }
            } else if split_key(&rest).is_some() || is_list_item(&rest) {
                let offset = line.text.len() - rest.len();
                self.lines[self.pos] = Line {
                    number: line.number,
                    indent: indent + offset,
                    text: rest,
                };
                items.push(self.block(indent + offset)?);
            } else {
                self.pos += 1;
                items.push(inline(&rest).map_err(|e| format!("line {}: {e}", line.number))?);
            }
        }
        Ok(Value::Array(items))
    }

    fn block_scalar(&mut self, indent: usize, style: &str) -> Value {
        let mut parts = Vec::new();
        while let Some(line) = self.lines.get(self.pos) {
            if line.indent <= indent {
                break;
            }
            parts.push(line.text.clone());
            self.pos += 1;
        }
        let joined = if style.starts_with('|') {
            parts.join("\n")
        } else {
            parts.join(" ")
        };
        if style.ends_with('-') {
            Value::String(joined)
        } else {
            Value::String(joined + "\n")
        }
    }
}

fn is_list_item(text: &str) -> bool {
    text == "-" || text.starts_with("- ")
}

fn strip_comment(line: &str) -> String {
    let mut quote: Option<char> = None;
    let mut prev = ' ';
    let mut escaped = false;
    for (i, c) in line.char_indices() {
        match quote {
            Some('"') if escaped => escaped = false,
            Some('"') if c == '\\' => escaped = true,
            Some(q) if c == q => quote = None,
            Some(_) => {}
            None if (c == '"' || c == '\'')
                && (prev == ' '
                    || prev == ':'
                    || prev == '-'
                    || prev == '['
                    || prev == '{'
                    || prev == ','
                    || i == 0) =>
            {
                quote = Some(c)
            }
            None if c == '#' && (i == 0 || prev == ' ') => return line[..i].trim_end().to_string(),
            None => {}
        }
        prev = c;
    }
    line.trim_end().to_string()
}

fn split_key(text: &str) -> Option<(String, String)> {
    let mut quote: Option<char> = None;
    let mut escaped = false;
    let chars: Vec<(usize, char)> = text.char_indices().collect();
    for (idx, &(i, c)) in chars.iter().enumerate() {
        match quote {
            Some('"') if escaped => escaped = false,
            Some('"') if c == '\\' => escaped = true,
            Some(q) if c == q => quote = None,
            Some(_) => {}
            None if (c == '"' || c == '\'') && i == 0 => quote = Some(c),
            None if c == '{' || c == '[' => return None,
            None if c == ':' => {
                let next = chars.get(idx + 1).map(|&(_, n)| n);
                if next.is_none() || next == Some(' ') {
                    let key = text[..i].trim().to_string();
                    if key.is_empty() {
                        return None;
                    }
                    return Some((key, text[i + 1..].trim().to_string()));
                }
            }
            None => {}
        }
    }
    None
}

fn inline(text: &str) -> Result<Value, String> {
    let t = text.trim();
    if t.starts_with('[') {
        let inner = t
            .strip_prefix('[')
            .and_then(|x| x.strip_suffix(']'))
            .ok_or("unclosed `[`")?;
        let mut out = Vec::new();
        for part in split_flow(inner)? {
            out.push(inline(&part)?);
        }
        return Ok(Value::Array(out));
    }
    if t.starts_with('{') {
        let inner = t
            .strip_prefix('{')
            .and_then(|x| x.strip_suffix('}'))
            .ok_or("unclosed `{`")?;
        let mut out = Map::new();
        for part in split_flow(inner)? {
            let (k, v) =
                split_key(&part).ok_or_else(|| format!("expected `key: value` in `{part}`"))?;
            out.insert(
                scalar_string(&k)?,
                if v.is_empty() {
                    Value::Null
                } else {
                    inline(&v)?
                },
            );
        }
        return Ok(Value::Object(out));
    }
    scalar(t)
}

fn split_flow(inner: &str) -> Result<Vec<String>, String> {
    let mut parts = Vec::new();
    let mut depth = 0i32;
    let mut quote: Option<char> = None;
    let mut escaped = false;
    let mut current = String::new();
    for c in inner.chars() {
        match quote {
            Some('"') if escaped => escaped = false,
            Some('"') if c == '\\' => escaped = true,
            Some(q) if c == q => quote = None,
            Some(_) => {}
            None => match c {
                '"' | '\'' => quote = Some(c),
                '[' | '{' => depth += 1,
                ']' | '}' => depth -= 1,
                ',' if depth == 0 => {
                    parts.push(current.trim().to_string());
                    current.clear();
                    continue;
                }
                _ => {}
            },
        }
        current.push(c);
    }
    if quote.is_some() || depth != 0 {
        return Err(format!("unbalanced `{inner}`"));
    }
    if !current.trim().is_empty() {
        parts.push(current.trim().to_string());
    }
    Ok(parts)
}

fn scalar_string(text: &str) -> Result<String, String> {
    match scalar(text)? {
        Value::String(s) => Ok(s),
        other => Ok(other.to_string()),
    }
}

fn scalar(t: &str) -> Result<Value, String> {
    if t.starts_with('"') {
        return serde_json::from_str::<String>(t)
            .map(Value::String)
            .map_err(|e| format!("bad quoted string {t}: {e}"));
    }
    if let Some(inner) = t.strip_prefix('\'') {
        let inner = inner
            .strip_suffix('\'')
            .ok_or_else(|| format!("unclosed quote in {t}"))?;
        return Ok(Value::String(inner.replace("''", "'")));
    }
    match t {
        "" | "~" | "null" | "Null" | "NULL" => return Ok(Value::Null),
        "true" | "True" | "TRUE" => return Ok(Value::Bool(true)),
        "false" | "False" | "FALSE" => return Ok(Value::Bool(false)),
        _ => {}
    }
    if let Ok(i) = t.parse::<i64>() {
        return Ok(Value::Number(i.into()));
    }
    let numeric = t
        .chars()
        .next()
        .is_some_and(|c| c.is_ascii_digit() || c == '-' || c == '+' || c == '.')
        && t.chars().all(|c| c.is_ascii_digit() || "+-.eE".contains(c));
    if numeric {
        if let Some(n) = t.parse::<f64>().ok().and_then(Number::from_f64) {
            return Ok(Value::Number(n));
        }
    }
    Ok(Value::String(t.to_string()))
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn a_file_saved_on_windows_reads_the_same() {
        let unix =
            "id: pro\nname: Pro\nquota_def:\n  requests:\n    per_day:\n      limit: 20000\n";
        let want = parse_yaml(unix).unwrap();
        assert_eq!(parse_yaml(&format!("\u{feff}{unix}")).unwrap(), want);
        assert_eq!(parse_yaml(&unix.replace('\n', "\r\n")).unwrap(), want);
        assert_eq!(
            parse_yaml(&format!("\u{feff}{}", unix.replace('\n', "\r\n"))).unwrap(),
            want
        );
    }
    use crate::stack::yaml::to_yaml;
    use serde_json::json;

    #[test]
    fn what_tide_writes_reads_back_identically() {
        let v = json!({
            "alias": "gpt-5",
            "cost_per_1k_input_tokens": 0.00125,
            "cost_per_1k_cache_read_tokens": 3e-05,
            "description": "Paid keys (BYOK or org-paid). Tolerate: 3 fails #1",
            "empty": {},
            "none": [],
            "flag": false,
            "n": 0,
            "neg": -3,
            "tricky": ["true", "123", "", "a: b", "x #y", "line\nbreak", "quote\"d"],
            "routes": [
                {"credential": "openai.backup", "priority": 2, "headers": {"X-A": "1"}},
                {"credential": "openai.production", "priority": 1}
            ],
            "nested": {"requests": {"per_day": {"limit": 20000, "reset": "fixed_daily"}}},
            "url": "${env.openai_base_url}",
            "lists": [[1, 2], []]
        });
        let text = to_yaml(&v);
        assert_eq!(parse_yaml(&text).unwrap(), v, "{text}");
    }

    #[test]
    fn yaml_written_by_hand_is_read() {
        let text = r#"
# a plan written by hand
id: pro   # the plan id
name: 'Pro ''plus'''
is_default: no_such_bool
allowed_categories: [pro, enterprise]
quota_def: {requests: {per_day: {limit: 20000, reset: fixed_daily}}}
description: |
  First line
  second line
tags:
- a
- b
routes:
  -
    credential: openai.backup
  - credential: "openai.production"
    priority: 1
"#;
        assert_eq!(
            parse_yaml(text).unwrap(),
            json!({
                "id": "pro",
                "name": "Pro 'plus'",
                "is_default": "no_such_bool",
                "allowed_categories": ["pro", "enterprise"],
                "quota_def": {"requests": {"per_day": {"limit": 20000, "reset": "fixed_daily"}}},
                "description": "First line\nsecond line\n",
                "tags": ["a", "b"],
                "routes": [{"credential": "openai.backup"}, {"credential": "openai.production", "priority": 1}]
            })
        );
    }

    #[test]
    fn mistakes_name_their_line() {
        assert!(parse_yaml("a: 1\na: 2\n")
            .unwrap_err()
            .contains("line 2: key `a` appears twice"));
        assert!(parse_yaml("a: 1\n    b: 2\n")
            .unwrap_err()
            .contains("line 2"));
        assert!(parse_yaml("a:\n\tb: 1\n").unwrap_err().contains("tabs"));
        assert!(parse_yaml("just text\n").unwrap_err().contains("line 1"));
        assert!(parse_yaml("a: [1, 2\n").unwrap_err().contains("line 1"));
    }
}
