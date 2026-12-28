use serde_json::Value;

pub fn to_yaml(value: &Value) -> String {
    let mut out = String::new();
    match value {
        Value::Object(map) if !map.is_empty() => write_map(&mut out, map, 0),
        Value::Array(items) if !items.is_empty() => write_list(&mut out, items, 0),
        other => {
            out.push_str(&scalar(other));
            out.push('\n');
        }
    }
    out
}

fn write_map(out: &mut String, map: &serde_json::Map<String, Value>, indent: usize) {
    for (key, value) in map {
        out.push_str(&" ".repeat(indent));
        out.push_str(&string(key));
        out.push(':');
        write_value_after_key(out, value, indent);
    }
}

fn write_list(out: &mut String, items: &[Value], indent: usize) {
    for item in items {
        out.push_str(&" ".repeat(indent));
        out.push('-');
        match item {
            Value::Object(map) if !map.is_empty() => {
                let mut first = true;
                for (key, value) in map {
                    if first {
                        out.push(' ');
                        first = false;
                    } else {
                        out.push_str(&" ".repeat(indent + 2));
                    }
                    out.push_str(&string(key));
                    out.push(':');
                    write_value_after_key(out, value, indent + 2);
                }
            }
            Value::Array(inner) if !inner.is_empty() => {
                out.push('\n');
                write_list(out, inner, indent + 2);
            }
            other => {
                out.push(' ');
                out.push_str(&scalar(other));
                out.push('\n');
            }
        }
    }
}

fn write_value_after_key(out: &mut String, value: &Value, indent: usize) {
    match value {
        Value::Object(map) if !map.is_empty() => {
            out.push('\n');
            write_map(out, map, indent + 2);
        }
        Value::Array(items) if !items.is_empty() => {
            out.push('\n');
            write_list(out, items, indent + 2);
        }
        other => {
            out.push(' ');
            out.push_str(&scalar(other));
            out.push('\n');
        }
    }
}

fn scalar(value: &Value) -> String {
    match value {
        Value::Null => "null".into(),
        Value::Bool(b) => b.to_string(),
        Value::Number(n) => n.to_string(),
        Value::String(s) => string(s),
        Value::Object(_) => "{}".into(),
        Value::Array(_) => "[]".into(),
    }
}

pub fn string(s: &str) -> String {
    if is_plain(s) {
        s.to_string()
    } else {
        serde_json::to_string(s).unwrap_or_else(|_| "\"\"".into())
    }
}

fn is_plain(s: &str) -> bool {
    let Some(first) = s.chars().next() else {
        return false;
    };
    if !(first.is_ascii_alphabetic() || first == '_' || first == '/' || first == '$') {
        return false;
    }
    if s.ends_with(' ') || s.contains(": ") || s.contains(" #") || s.ends_with(':') {
        return false;
    }
    if !s
        .chars()
        .all(|c| c.is_ascii_alphanumeric() || " _./${}@+-:".contains(c))
    {
        return false;
    }
    let lower = s.to_ascii_lowercase();
    !matches!(
        lower.as_str(),
        "true" | "false" | "null" | "yes" | "no" | "on" | "off" | "y" | "n" | "nan" | "inf"
    )
}

#[cfg(test)]
mod tests {
    use super::*;
    use serde_json::json;

    #[test]
    fn nested_maps_and_lists_are_written_in_block_style_with_sorted_keys() {
        let v = json!({
            "name": "Pro",
            "id": "pro",
            "limits": { "requests": { "per_day": 20000 } },
            "routes": [ { "priority": 2, "credential": "openai.backup" }, "plain" ],
            "empty_map": {},
            "empty_list": []
        });
        assert_eq!(
            to_yaml(&v),
            "empty_list: []\nempty_map: {}\nid: pro\nlimits:\n  requests:\n    per_day: 20000\nname: Pro\nroutes:\n  - credential: openai.backup\n    priority: 2\n  - plain\n"
        );
    }

    #[test]
    fn strings_that_would_change_meaning_are_quoted() {
        for s in [
            "true",
            "No",
            "null",
            "123",
            "1.5",
            "",
            " lead",
            "a: b",
            "x #c",
            "-dash",
            "*star",
            "line\nbreak",
            "quote\"d",
            "trail ",
        ] {
            let out = string(s);
            assert!(out.starts_with('"'), "{s:?} must be quoted, got {out}");
            assert_eq!(serde_json::from_str::<String>(&out).unwrap(), s);
        }
        for s in [
            "gpt-5",
            "openai.backup",
            "${secret.OPENAI_KEY}",
            "https://api.openai.com/v1",
            "Free tier",
        ] {
            assert_eq!(string(s), s);
        }
    }

    #[test]
    fn the_same_value_always_gives_the_same_text() {
        let a = json!({"b": 1, "a": [ {"y": 2, "x": 1} ]});
        let b = json!({"a": [ {"x": 1, "y": 2} ], "b": 1});
        assert_eq!(to_yaml(&a), to_yaml(&b));
    }
}
