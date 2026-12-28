use std::collections::{BTreeMap, BTreeSet};
use std::path::{Path, PathBuf};

use serde_json::Value;

use super::parse::parse_yaml;
use super::{parse_flat_yaml, KIND_DIRS};

#[derive(Debug, Default)]
pub struct Project {
    pub manifest: Value,
    pub objects: BTreeMap<(String, String), Value>,
    pub sources: BTreeMap<(String, String), PathBuf>,
    pub env: BTreeMap<String, String>,
}

pub fn key_of(kind: &str, body: &Value) -> Option<String> {
    let text = |k: &str| {
        body.get(k)
            .and_then(Value::as_str)
            .map(str::to_string)
            .filter(|s| !s.is_empty())
    };
    match kind {
        "providers" | "tiers" => text("slug"),
        "models" => text("alias"),
        "plans" => text("id"),
        "credentials" => Some(format!("{}.{}", text("provider_slug")?, text("label")?)),
        _ => None,
    }
}

pub fn load(dir: &Path, environment: &str) -> Result<Project, String> {
    let mut project = Project::default();
    let manifest_path = dir.join("tide.yaml");
    if let Ok(raw) = std::fs::read_to_string(&manifest_path) {
        project.manifest =
            parse_yaml(&raw).map_err(|e| format!("{}: {e}", manifest_path.display()))?;
    }
    let stack_dir = dir.join("stack");
    if !stack_dir.is_dir() {
        return Err(format!(
            "No stack/ folder in {}: run `tide export` first",
            dir.display()
        ));
    }
    let mut errors = Vec::new();
    for kind in KIND_DIRS {
        let Ok(entries) = std::fs::read_dir(stack_dir.join(kind)) else {
            continue;
        };
        let mut paths: Vec<PathBuf> = entries
            .filter_map(Result::ok)
            .map(|e| e.path())
            .filter(|p| p.extension().is_some_and(|x| x == "yaml" || x == "yml"))
            .collect();
        paths.sort();
        for path in paths {
            let rel = path.strip_prefix(dir).unwrap_or(&path).to_path_buf();
            let body = match std::fs::read_to_string(&path)
                .map_err(|e| e.to_string())
                .and_then(|raw| parse_yaml(&raw))
            {
                Ok(b) => b,
                Err(e) => {
                    errors.push(format!("{}: {e}", rel.display()));
                    continue;
                }
            };
            let Some(name) = key_of(kind, &body) else {
                errors.push(format!(
                    "{}: missing its name ({})",
                    rel.display(),
                    name_fields(kind)
                ));
                continue;
            };
            let key = (kind.to_string(), name.clone());
            if let Some(other) = project.sources.get(&key) {
                errors.push(format!(
                    "{} and {} both describe {kind} `{name}`",
                    other.display(),
                    rel.display()
                ));
                continue;
            }
            project.sources.insert(key.clone(), rel);
            project.objects.insert(key, body);
        }
    }
    let gateway = stack_dir.join("gateway.yaml");
    if let Ok(raw) = std::fs::read_to_string(&gateway) {
        match parse_yaml(&raw) {
            Ok(body) => {
                project.sources.insert(
                    ("gateway".into(), String::new()),
                    PathBuf::from("stack/gateway.yaml"),
                );
                project
                    .objects
                    .insert(("gateway".into(), String::new()), body);
            }
            Err(e) => errors.push(format!("stack/gateway.yaml: {e}")),
        }
    }
    let env_path = dir
        .join("env")
        .join(format!("{}.yaml", super::file_name(environment)));
    if let Ok(raw) = std::fs::read_to_string(&env_path) {
        project.env = parse_flat_yaml(&raw).map_err(|e| format!("{}: {e}", env_path.display()))?;
    }
    if errors.is_empty() {
        Ok(project)
    } else {
        Err(format!(
            "The project has {} problem(s):\n  {}",
            errors.len(),
            errors.join("\n  ")
        ))
    }
}

fn name_fields(kind: &str) -> &'static str {
    match kind {
        "providers" | "tiers" => "slug",
        "models" => "alias",
        "plans" => "id",
        "credentials" => "provider_slug and label",
        _ => "name",
    }
}

pub fn manifest_gateway(project: &Project, environment: &str) -> Option<String> {
    project
        .manifest
        .get("environments")?
        .get(environment)?
        .get("gateway")?
        .as_str()
        .map(str::to_string)
}

pub fn read_dotenv(path: &Path) -> BTreeMap<String, String> {
    let mut out = BTreeMap::new();
    let Ok(raw) = std::fs::read_to_string(path) else {
        return out;
    };
    for line in raw.lines() {
        let line = line.trim();
        if line.is_empty() || line.starts_with('#') {
            continue;
        }
        let line = line.strip_prefix("export ").unwrap_or(line);
        let Some((k, v)) = line.split_once('=') else {
            continue;
        };
        let v = v.trim();
        let v = if v.len() >= 2
            && ((v.starts_with('"') && v.ends_with('"'))
                || (v.starts_with('\'') && v.ends_with('\'')))
        {
            &v[1..v.len() - 1]
        } else {
            v
        };
        if !v.is_empty() {
            out.insert(k.trim().to_string(), v.to_string());
        }
    }
    out
}

pub struct Secrets {
    values: BTreeMap<String, String>,
}

impl Secrets {
    pub fn load(dir: &Path, environment: &str) -> Self {
        let mut values = BTreeMap::new();
        let files = if environment == "local" {
            vec![".env".to_string(), ".env.local".to_string()]
        } else {
            vec![format!(".env.{environment}")]
        };
        for file in files {
            values.extend(read_dotenv(&dir.join(file)));
        }
        Self { values }
    }

    pub fn get(&self, name: &str) -> Option<String> {
        std::env::var(name)
            .ok()
            .filter(|v| !v.is_empty())
            .or_else(|| self.values.get(name).cloned())
    }
}

pub fn placeholders(value: &Value, kind: &str, out: &mut BTreeSet<String>) {
    match value {
        Value::String(s) => {
            let prefix = format!("${{{kind}.");
            let mut rest = s.as_str();
            while let Some(start) = rest.find(&prefix) {
                let after = &rest[start + prefix.len()..];
                let Some(end) = after.find('}') else { break };
                out.insert(after[..end].to_string());
                rest = &after[end + 1..];
            }
        }
        Value::Array(items) => items.iter().for_each(|v| placeholders(v, kind, out)),
        Value::Object(map) => map.values().for_each(|v| placeholders(v, kind, out)),
        _ => {}
    }
}

pub fn substitute(value: &Value, kind: &str, lookup: &dyn Fn(&str) -> Option<String>) -> Value {
    match value {
        Value::String(s) => {
            let prefix = format!("${{{kind}.");
            if !s.contains(&prefix) {
                return value.clone();
            }
            let mut out = String::new();
            let mut rest = s.as_str();
            while let Some(start) = rest.find(&prefix) {
                out.push_str(&rest[..start]);
                let after = &rest[start + prefix.len()..];
                let Some(end) = after.find('}') else {
                    out.push_str(&rest[start..]);
                    rest = "";
                    break;
                };
                let name = &after[..end];
                match lookup(name) {
                    Some(v) => out.push_str(&v),
                    None => out.push_str(&rest[start..start + prefix.len() + end + 1]),
                }
                rest = &after[end + 1..];
            }
            out.push_str(rest);
            Value::String(out)
        }
        Value::Array(items) => {
            Value::Array(items.iter().map(|v| substitute(v, kind, lookup)).collect())
        }
        Value::Object(map) => Value::Object(
            map.iter()
                .map(|(k, v)| (k.clone(), substitute(v, kind, lookup)))
                .collect(),
        ),
        other => other.clone(),
    }
}

#[cfg(test)]
mod tests {
    use super::*;
    use serde_json::json;

    #[test]
    fn placeholders_are_found_and_replaced_inside_strings() {
        let v = json!({"a": "${env.host}/v1", "b": ["${secret.KEY}", "x ${env.host} ${env.port}"]});
        let mut env = BTreeSet::new();
        placeholders(&v, "env", &mut env);
        assert_eq!(
            env,
            BTreeSet::from(["host".to_string(), "port".to_string()])
        );
        let out = substitute(&v, "env", &|n| {
            (n == "host").then(|| "http://h".to_string())
        });
        assert_eq!(
            out,
            json!({"a": "http://h/v1", "b": ["${secret.KEY}", "x http://h ${env.port}"]})
        );
    }

    #[test]
    fn dotenv_files_are_read_and_the_process_wins() {
        let dir = std::env::temp_dir().join(format!("tide-dotenv-{}", std::process::id()));
        std::fs::create_dir_all(&dir).unwrap();
        std::fs::write(dir.join(".env"), "# c\nA=1\nexport B=\"two\"\nEMPTY=\n").unwrap();
        std::fs::write(dir.join(".env.local"), "A=3\n").unwrap();
        let s = Secrets::load(&dir, "local");
        assert_eq!(s.get("A").as_deref(), Some("3"));
        assert_eq!(s.get("B").as_deref(), Some("two"));
        assert_eq!(s.get("EMPTY"), None);
        let _ = std::fs::remove_dir_all(&dir);
    }

    #[test]
    fn a_project_reads_its_objects_and_refuses_two_files_for_one_name() {
        let dir = std::env::temp_dir().join(format!("tide-project-{}", std::process::id()));
        let _ = std::fs::remove_dir_all(&dir);
        std::fs::create_dir_all(dir.join("stack/plans")).unwrap();
        std::fs::create_dir_all(dir.join("env")).unwrap();
        std::fs::write(dir.join("stack/plans/pro.yaml"), "id: pro\nname: Pro\n").unwrap();
        std::fs::write(
            dir.join("stack/gateway.yaml"),
            "settings:\n  cache_enabled: true\n",
        )
        .unwrap();
        std::fs::write(dir.join("env/prod.yaml"), "openai_base_url: https://x\n").unwrap();
        std::fs::write(
            dir.join("tide.yaml"),
            "format: 1\nenvironments:\n  prod:\n    gateway: https://gw.example.com\n",
        )
        .unwrap();
        let p = load(&dir, "prod").unwrap();
        assert_eq!(
            p.objects[&("plans".to_string(), "pro".to_string())]["name"],
            json!("Pro")
        );
        assert_eq!(p.env["openai_base_url"], "https://x");
        assert_eq!(
            manifest_gateway(&p, "prod").as_deref(),
            Some("https://gw.example.com")
        );
        std::fs::write(dir.join("stack/plans/copy.yaml"), "id: pro\nname: Copy\n").unwrap();
        std::fs::write(dir.join("stack/plans/bad.yaml"), "name: No id\n").unwrap();
        let err = load(&dir, "prod").unwrap_err();
        assert!(err.contains("both describe plans `pro`"), "{err}");
        assert!(
            err.contains("stack/plans/bad.yaml: missing its name (id)"),
            "{err}"
        );
        let _ = std::fs::remove_dir_all(&dir);
    }
}

#[cfg(test)]
mod secrets_tests {
    use super::*;

    #[test]
    fn a_key_for_another_environment_never_comes_from_the_local_files() {
        let dir = std::env::temp_dir().join(format!("tide-secrets-{}", std::process::id()));
        std::fs::create_dir_all(&dir).unwrap();
        std::fs::write(dir.join(".env"), "TIDE_TEST_ONLY_LOCAL_KEY=local\n").unwrap();
        std::fs::write(dir.join(".env.local"), "TIDE_TEST_ONLY_LOCAL_KEY=local2\n").unwrap();
        std::fs::write(dir.join(".env.staging"), "TIDE_TEST_STAGING_KEY=staging\n").unwrap();
        let staging = Secrets::load(&dir, "staging");
        assert_eq!(staging.get("TIDE_TEST_ONLY_LOCAL_KEY"), None);
        assert_eq!(
            staging.get("TIDE_TEST_STAGING_KEY").as_deref(),
            Some("staging")
        );
        let local = Secrets::load(&dir, "local");
        assert_eq!(
            local.get("TIDE_TEST_ONLY_LOCAL_KEY").as_deref(),
            Some("local2")
        );
        std::fs::remove_dir_all(&dir).unwrap();
    }
}
