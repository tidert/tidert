use std::collections::BTreeMap;
use std::path::Path;
use std::time::Duration;

use futures_util::StreamExt;
use reqwest::header::{HeaderMap, HeaderValue, ACCEPT, AUTHORIZATION, CONTENT_TYPE, SET_COOKIE};
use serde_json::{json, Value};
use tokio::sync::mpsc;

use crate::config::{local_developer_identity, strip_v1_suffix};
use crate::protocol::{
    extract_skills_from_message, SseDecoder, TideAgentDocEntry, TideAgentInfo, TideAttachment,
    TideBackgroundTaskRecord, TideClientInfo, TideConnector, TideConnectorConnectResponse,
    TideContextInspectResponse, TideConversationMemory, TideConversationSummary,
    TideConversationsPage, TideDaemonAppRecord, TideFileContentResponse, TideFileHistoryEntry,
    TideFocus, TideGitInfo, TideKnowledgeBase, TideKnowledgeDocument, TideKnowledgeHit,
    TideManagedMcpServer, TideMcpProbeResult, TideMeProfile, TideMessagePin, TidePlanCatalogItem,
    TidePromptSnippet, TideQueueItem, TideReplayResponse, TideRichMessagesResponse, TideRunView,
    TideSseEnvelope, TideUserSkill, TideUserUsageResponse, TideWorkspaceDiffFile,
    TideWorkspaceFileEntry, TideWorkspaceGitInitResponse, TideWorkspaceInspectResponse,
};

#[derive(Clone)]
pub struct TideHttpClient {
    http: reqwest::Client,
    base_url: String,
    daemon_root_url: String,
    token: Option<String>,
    project_secret_key: Option<String>,
}

#[derive(Debug, Clone, Default)]
pub struct CreateConversationParams {
    pub agent: String,
    pub model: Option<String>,
    pub title: Option<String>,
    pub workdir: Option<String>,
    pub mode: Option<String>,
    pub message: Option<String>,
    pub client_message_id: Option<String>,
    pub attachments: Vec<TideAttachment>,
    pub client_tools: Vec<String>,
    pub context: Option<Value>,
}

#[derive(Debug, Clone, Default)]
pub struct PostMessageParams {
    pub content: String,
    pub mode: Option<String>,
    pub mid_turn_mode: Option<String>,
    pub supersede_approvals: bool,
    pub client_message_id: Option<String>,
    pub attachments: Vec<TideAttachment>,
    pub client_tools: Vec<String>,
}

#[derive(Debug, Clone)]
pub enum ApprovalDecisionPayload {
    Approve {
        reason: Option<String>,
        answer: Option<Value>,
        mode: Option<String>,
    },
    ApproveAlways {
        reason: Option<String>,
    },
    Deny {
        reason: Option<String>,
    },
    Answer {
        answer: Value,
        mode: Option<String>,
    },
    Secret {
        secret: String,
    },
    ClientToolOutput {
        output: Value,
        error: Option<String>,
    },
}

impl ApprovalDecisionPayload {
    pub fn to_json(&self, stream: bool) -> Value {
        let mut obj = serde_json::Map::new();
        match self {
            Self::Approve {
                reason,
                answer,
                mode,
            } => {
                obj.insert("decision".into(), Value::String("approve".into()));
                if let Some(r) = reason.as_deref().filter(|s| !s.is_empty()) {
                    obj.insert("reason".into(), Value::String(r.to_string()));
                }
                if let Some(a) = answer {
                    obj.insert("answer".into(), a.clone());
                }
                if let Some(m) = mode.as_deref().filter(|s| !s.is_empty()) {
                    obj.insert("mode".into(), Value::String(m.to_string()));
                }
            }
            Self::ApproveAlways { reason } => {
                obj.insert("decision".into(), Value::String("approve_always".into()));
                if let Some(r) = reason.as_deref().filter(|s| !s.is_empty()) {
                    obj.insert("reason".into(), Value::String(r.to_string()));
                }
            }
            Self::Deny { reason } => {
                obj.insert("decision".into(), Value::String("deny".into()));
                if let Some(r) = reason.as_deref().filter(|s| !s.is_empty()) {
                    obj.insert("reason".into(), Value::String(r.to_string()));
                }
            }
            Self::Answer { answer, mode } => {
                obj.insert("answer".into(), answer.clone());
                if let Some(m) = mode.as_deref().filter(|s| !s.is_empty()) {
                    obj.insert("mode".into(), Value::String(m.to_string()));
                }
            }
            Self::Secret { secret } => {
                // CRITICAL (/v1 #429): secret submissions MUST send `{"secret": "..."}` and never `"answer"`!
                obj.insert("secret".into(), Value::String(secret.clone()));
            }
            Self::ClientToolOutput { output, error } => {
                if let Some(err) = error.as_deref().filter(|s| !s.is_empty()) {
                    obj.insert("error".into(), Value::String(err.to_string()));
                } else {
                    obj.insert("output".into(), output.clone());
                }
            }
        }
        if stream {
            obj.insert("stream".into(), Value::Bool(true));
            obj.insert("agents".into(), Value::String("all".into()));
        }
        Value::Object(obj)
    }
}

impl TideHttpClient {
    pub fn new(base_url: String, token: Option<String>) -> Result<Self, String> {
        Self::new_with_secret(base_url, token, None)
    }

    pub fn new_with_secret(
        base_url: String,
        token: Option<String>,
        project_secret_key: Option<String>,
    ) -> Result<Self, String> {
        let http = reqwest::Client::builder()
            .connect_timeout(Duration::from_secs(10))
            .tcp_nodelay(true)
            .build()
            .map_err(|e| format!("HTTP client init failed: {e}"))?;
        let clean_base = base_url.trim_end_matches('/').to_string();
        let daemon_root = strip_v1_suffix(&clean_base);
        Ok(Self {
            http,
            base_url: clean_base,
            daemon_root_url: daemon_root,
            token,
            project_secret_key,
        })
    }

    pub fn base_url(&self) -> &str {
        &self.base_url
    }

    pub fn daemon_root_url(&self) -> &str {
        &self.daemon_root_url
    }

    pub fn token(&self) -> Option<&str> {
        self.token.as_deref()
    }

    pub fn set_auth(&mut self, base_url: String, token: Option<String>) {
        let clean = base_url.trim_end_matches('/').to_string();
        self.daemon_root_url = strip_v1_suffix(&clean);
        self.base_url = clean;
        self.token = token;
    }

    pub fn set_project_secret_key(&mut self, secret: Option<String>) {
        self.project_secret_key = secret;
    }

    fn auth_headers(&self, sse: bool) -> HeaderMap {
        self.headers_with_bearer(self.token.as_deref(), sse)
    }

    fn admin_or_auth_headers(&self) -> HeaderMap {
        let bearer = self
            .project_secret_key
            .as_deref()
            .filter(|s| !s.trim().is_empty())
            .or(self.token.as_deref());
        self.headers_with_bearer(bearer, false)
    }

    /// Headers for `/api/apps*`, `/api/apps/{id}/secrets/*`, and `/api/daemon/stats`,
    /// matching Go `clients/cli/internal/client/client.go` (`X-User-ID` + optional OIDC Bearer token).
    fn daemon_api_headers(&self) -> HeaderMap {
        let oidc_token = self
            .token
            .as_deref()
            .map(str::trim)
            .filter(|t| !t.is_empty() && !t.starts_with("eut_") && !t.starts_with("sk_"));
        let mut headers = self.headers_with_bearer(oidc_token, false);
        let user_id = oidc_token
            .and_then(extract_jwt_user_id)
            .or_else(|| std::env::var("USER").ok().filter(|s| !s.trim().is_empty()))
            .or_else(|| {
                std::env::var("USERNAME")
                    .ok()
                    .filter(|s| !s.trim().is_empty())
            })
            .unwrap_or_else(|| "anonymous".to_string());
        if let Ok(val) = HeaderValue::from_str(&user_id) {
            headers.insert("x-user-id", val);
        }
        headers
    }

    /// Resolves the `eu_<user>` internal identity used by `tided`'s `/api/mcp/*` & tool catalog endpoints
    /// so user-scoped MCP servers match `/v1` conversations and Nzela Code Desktop 1-for-1.
    pub fn resolved_mcp_user_id(&self) -> String {
        if let Some(tok) = self.token.as_deref() {
            if let Some(eu) = decode_eut_internal_user_id(tok) {
                return eu;
            }
        }
        let (local_uid, _, _) = local_developer_identity();
        if local_uid.starts_with("eu_") {
            local_uid
        } else {
            format!("eu_{local_uid}")
        }
    }

    fn mcp_broker_headers(&self) -> HeaderMap {
        let mut headers = self.admin_or_auth_headers();
        let uid = self.resolved_mcp_user_id();
        if let Ok(val) = HeaderValue::from_str(&uid) {
            headers.insert("x-user-id", val);
        }
        headers
    }

    fn headers_with_bearer(&self, bearer: Option<&str>, sse: bool) -> HeaderMap {
        let mut headers = HeaderMap::new();
        if let Some(tok) = bearer.filter(|s| !s.trim().is_empty()) {
            if let Ok(val) = HeaderValue::from_str(&format!("Bearer {}", tok.trim())) {
                headers.insert(AUTHORIZATION, val);
            }
        }
        if sse {
            headers.insert(ACCEPT, HeaderValue::from_static("text/event-stream"));
        }
        headers
    }

    async fn decode_json<T: serde::de::DeserializeOwned>(
        res: reqwest::Response,
    ) -> Result<T, String> {
        let status = res.status();
        let bytes = res
            .bytes()
            .await
            .map_err(|e| format!("HTTP read failed: {e}"))?;
        if !status.is_success() {
            return Err(extract_api_error(status, &bytes));
        }
        if bytes.is_empty() {
            return serde_json::from_slice(b"{}")
                .map_err(|e| format!("Empty response decode error: {e}"));
        }
        serde_json::from_slice(&bytes).map_err(|e| format!("JSON decode error: {e}"))
    }

    async fn decode_text(res: reqwest::Response) -> Result<String, String> {
        let status = res.status();
        let bytes = res
            .bytes()
            .await
            .map_err(|e| format!("HTTP read failed: {e}"))?;
        if !status.is_success() {
            return Err(extract_api_error(status, &bytes));
        }
        Ok(String::from_utf8_lossy(&bytes).to_string())
    }

    async fn check_empty(res: reqwest::Response) -> Result<(), String> {
        let status = res.status();
        if status.is_success() {
            return Ok(());
        }
        let bytes = res.bytes().await.unwrap_or_default();
        Err(extract_api_error(status, &bytes))
    }

    /// Sends an SSE POST request with automatic idempotent transient retry on network error
    /// or `HTTP 502 / 503 / 504` before the stream begins.
    async fn post_sse_with_retry(
        &self,
        url: String,
        body: Value,
        tx: mpsc::UnboundedSender<TideSseEnvelope>,
    ) -> Result<(), String> {
        let backoffs = [Duration::from_millis(350), Duration::from_millis(900)];
        let mut attempt = 0usize;
        loop {
            let send_res = self
                .http
                .post(&url)
                .headers(self.auth_headers(true))
                .header(CONTENT_TYPE, "application/json")
                .json(&body)
                .send()
                .await;

            match send_res {
                Ok(res) => {
                    let status = res.status();
                    if matches!(status.as_u16(), 502 | 503 | 504) && attempt < backoffs.len() {
                        tokio::time::sleep(backoffs[attempt]).await;
                        attempt += 1;
                        continue;
                    }
                    return consume_sse_response(res, tx).await;
                }
                Err(err) => {
                    if attempt < backoffs.len()
                        && (err.is_connect() || err.is_timeout() || err.is_request())
                    {
                        tokio::time::sleep(backoffs[attempt]).await;
                        attempt += 1;
                        continue;
                    }
                    return Err(format!("SSE POST failed: {err}"));
                }
            }
        }
    }

    // ========================================================================
    // Principal, Account Session, Plans & Usage (/v1/me, /v1/users, /v1/plans)
    // ========================================================================

    pub async fn get_me(&self) -> Result<TideMeProfile, String> {
        let res = self
            .http
            .get(format!("{}/me", self.base_url))
            .headers(self.auth_headers(false))
            .send()
            .await
            .map_err(|e| format!("GET /me failed: {e}"))?;
        Self::decode_json(res).await
    }

    pub async fn patch_me(
        &self,
        name: Option<&str>,
        locale: Option<&str>,
        timezone: Option<&str>,
    ) -> Result<TideMeProfile, String> {
        let mut body = serde_json::Map::new();
        if let Some(n) = name.filter(|s| !s.is_empty()) {
            body.insert("name".into(), Value::String(n.to_string()));
        }
        if let Some(loc) = locale.filter(|s| !s.is_empty()) {
            body.insert("locale".into(), Value::String(loc.to_string()));
        }
        if let Some(tz) = timezone.filter(|s| !s.is_empty()) {
            body.insert("timezone".into(), Value::String(tz.to_string()));
        }
        let res = self
            .http
            .patch(format!("{}/me", self.base_url))
            .headers(self.auth_headers(false))
            .header(CONTENT_TYPE, "application/json")
            .json(&Value::Object(body))
            .send()
            .await
            .map_err(|e| format!("PATCH /me failed: {e}"))?;
        Self::decode_json(res).await
    }

    pub async fn get_user_usage(&self, user_id: &str) -> Result<TideUserUsageResponse, String> {
        let res = self
            .http
            .get(format!(
                "{}/users/{}/usage",
                self.base_url,
                url_encode(user_id)
            ))
            .headers(self.admin_or_auth_headers())
            .send()
            .await
            .map_err(|e| format!("GET /users/{user_id}/usage failed: {e}"))?;
        Self::decode_json(res).await
    }

    pub async fn list_plans(&self) -> Result<Vec<TidePlanCatalogItem>, String> {
        #[derive(serde::Deserialize)]
        struct Resp {
            #[serde(default)]
            data: Vec<TidePlanCatalogItem>,
            #[serde(default)]
            plans: Vec<TidePlanCatalogItem>,
        }
        let res = self
            .http
            .get(format!("{}/plans", self.base_url))
            .headers(self.admin_or_auth_headers())
            .send()
            .await
            .map_err(|e| format!("GET /plans failed: {e}"))?;
        let body: Resp = Self::decode_json(res).await?;
        Ok(if !body.data.is_empty() {
            body.data
        } else {
            body.plans
        })
    }

    pub async fn put_account_session(
        &self,
        user_id: &str,
        refresh_token: Option<&str>,
        api_key: Option<&str>,
        access_token: Option<&str>,
        _expires_in: Option<u64>,
    ) -> Result<Value, String> {
        let mut payload = serde_json::Map::new();
        if let Some(rt) = refresh_token.filter(|s| !s.trim().is_empty()) {
            payload.insert("refresh_token".into(), Value::String(rt.trim().to_string()));
        } else if let Some(ak) = api_key
            .filter(|s| !s.trim().is_empty())
            .or_else(|| access_token.filter(|s| !s.trim().is_empty()))
        {
            payload.insert("api_key".into(), Value::String(ak.trim().to_string()));
        } else {
            return Err("Missing refresh_token or api_key for account-session".into());
        }
        let res = self
            .http
            .put(format!(
                "{}/users/{}/account-session",
                self.base_url,
                url_encode(user_id)
            ))
            .headers(self.admin_or_auth_headers())
            .header(CONTENT_TYPE, "application/json")
            .json(&Value::Object(payload))
            .send()
            .await
            .map_err(|e| format!("PUT /account-session failed: {e}"))?;
        Self::decode_json(res).await
    }

    /// Fetches available chat/coding models from an OpenAI-compatible gateway `/v1/models` endpoint
    /// (the `tide dev` gateway in local development) so `/model` (`Alt+M`) presents its models.
    pub async fn fetch_gateway_models(&self, gateway_url: &str) -> Vec<String> {
        #[derive(serde::Deserialize)]
        struct ModelItem {
            id: String,
            #[serde(default)]
            kind: String,
        }
        #[derive(serde::Deserialize)]
        struct ModelsResp {
            #[serde(default)]
            data: Vec<ModelItem>,
        }
        let clean = gateway_url.trim().trim_end_matches('/');
        if clean.is_empty() {
            return Vec::new();
        }
        let url = if clean.ends_with("/v1") {
            format!("{clean}/models")
        } else {
            format!("{clean}/v1/models")
        };
        let mut req = self.http.get(&url).timeout(Duration::from_secs(4));
        let on_tide_dev = crate::config::is_tide_dev_runtime_url(&self.base_url);
        let key = if on_tide_dev {
            crate::config::tide_dev_admin_key()
        } else {
            crate::config::active_gateway_api_key()
        };
        if let Some(gw_key) = key {
            req = req.bearer_auth(gw_key);
        }
        let Ok(res) = req.send().await else {
            return Vec::new();
        };
        let Ok(parsed) = res.json::<ModelsResp>().await else {
            return Vec::new();
        };
        let mut models: Vec<String> = parsed
            .data
            .into_iter()
            .filter(|m| {
                !m.id.trim().is_empty()
                    && (m.kind.is_empty() || m.kind.eq_ignore_ascii_case("chat"))
            })
            .map(|m| m.id)
            .collect();

        if clean.contains("gateway.digitorn.ai") {
            let preferred = ["kimi-k2.7-code", "glm-5.3", "glm-5.3-flash", "qwen3.8-27b"];
            models.sort_by_key(|id| {
                preferred
                    .iter()
                    .position(|p| p == id)
                    .unwrap_or(preferred.len() + 1)
            });
        }
        models
    }

    pub async fn delete_account_session(&self, user_id: &str) -> Result<(), String> {
        let res = self
            .http
            .delete(format!(
                "{}/users/{}/account-session",
                self.base_url,
                url_encode(user_id)
            ))
            .headers(self.admin_or_auth_headers())
            .send()
            .await
            .map_err(|e| format!("DELETE /account-session failed: {e}"))?;
        Self::check_empty(res).await
    }

    pub async fn sign_out_user(&self, user_id: &str) -> Result<(), String> {
        let res = self
            .http
            .post(format!(
                "{}/users/{}/sign-out",
                self.base_url,
                url_encode(user_id)
            ))
            .headers(self.admin_or_auth_headers())
            .header(CONTENT_TYPE, "application/json")
            .body("{}")
            .send()
            .await
            .map_err(|e| format!("POST /users/{user_id}/sign-out failed: {e}"))?;
        Self::check_empty(res).await
    }

    // ========================================================================
    // Agents, Docs, Invoke & Functions (/v1/agents)
    // ========================================================================

    pub async fn list_agents(&self) -> Result<Vec<TideAgentInfo>, String> {
        #[derive(serde::Deserialize)]
        struct Resp {
            #[serde(default)]
            data: Vec<TideAgentInfo>,
        }
        let res = self
            .http
            .get(format!("{}/agents", self.base_url))
            .headers(self.auth_headers(false))
            .send()
            .await
            .map_err(|e| format!("GET /agents failed: {e}"))?;
        let body: Resp = Self::decode_json(res).await?;
        Ok(body.data)
    }

    pub async fn lookup_agent(&self, host_or_slug: &str) -> Result<TideAgentInfo, String> {
        let res = self
            .http
            .get(format!(
                "{}/agents/lookup?host={}",
                self.base_url,
                url_encode(host_or_slug)
            ))
            .headers(self.auth_headers(false))
            .send()
            .await
            .map_err(|e| format!("GET /agents/lookup failed: {e}"))?;
        Self::decode_json(res).await
    }

    pub async fn get_agent(&self, agent_id: &str) -> Result<TideAgentInfo, String> {
        let res = self
            .http
            .get(format!("{}/agents/{}", self.base_url, url_encode(agent_id)))
            .headers(self.auth_headers(false))
            .send()
            .await
            .map_err(|e| format!("GET /agents/{agent_id} failed: {e}"))?;
        Self::decode_json(res).await
    }

    pub async fn list_agent_docs(&self, agent_id: &str) -> Result<Vec<TideAgentDocEntry>, String> {
        #[derive(serde::Deserialize)]
        struct Resp {
            #[serde(default)]
            data: Vec<TideAgentDocEntry>,
            #[serde(default)]
            pages: Vec<TideAgentDocEntry>,
        }
        let res = self
            .http
            .get(format!(
                "{}/agents/{}/docs",
                self.base_url,
                url_encode(agent_id)
            ))
            .headers(self.auth_headers(false))
            .send()
            .await
            .map_err(|e| format!("GET /agents/{agent_id}/docs failed: {e}"))?;
        let body: Resp = Self::decode_json(res).await?;
        Ok(if !body.data.is_empty() {
            body.data
        } else {
            body.pages
        })
    }

    pub async fn get_agent_doc_page(&self, agent_id: &str, page: &str) -> Result<String, String> {
        let res = self
            .http
            .get(format!(
                "{}/agents/{}/docs/{}",
                self.base_url,
                url_encode(agent_id),
                url_encode(page)
            ))
            .headers(self.auth_headers(false))
            .send()
            .await
            .map_err(|e| format!("GET /docs/{page} failed: {e}"))?;
        let raw = Self::decode_text(res).await?;
        if let Ok(val) = serde_json::from_str::<Value>(&raw) {
            if let Some(md) = val
                .get("content")
                .or_else(|| val.get("markdown"))
                .and_then(Value::as_str)
            {
                return Ok(md.to_string());
            }
        }
        Ok(raw)
    }

    pub async fn get_agent_llms_txt(&self, agent_id: &str) -> Result<String, String> {
        let res = self
            .http
            .get(format!(
                "{}/agents/{}/llms.txt",
                self.base_url,
                url_encode(agent_id)
            ))
            .headers(self.auth_headers(false))
            .send()
            .await
            .map_err(|e| format!("GET /agents/{agent_id}/llms.txt failed: {e}"))?;
        Self::decode_text(res).await
    }

    pub async fn invoke_agent(&self, agent_id: &str, input: Value) -> Result<Value, String> {
        let res = self
            .http
            .post(format!(
                "{}/agents/{}/invoke",
                self.base_url,
                url_encode(agent_id)
            ))
            .headers(self.auth_headers(false))
            .header(CONTENT_TYPE, "application/json")
            .json(&input)
            .send()
            .await
            .map_err(|e| format!("POST /agents/{agent_id}/invoke failed: {e}"))?;
        Self::decode_json(res).await
    }

    pub async fn call_agent_function(
        &self,
        agent_id: &str,
        function_name: &str,
        input: Value,
    ) -> Result<Value, String> {
        let res = self
            .http
            .post(format!(
                "{}/agents/{}/functions/{}",
                self.base_url,
                url_encode(agent_id),
                url_encode(function_name)
            ))
            .headers(self.auth_headers(false))
            .header(CONTENT_TYPE, "application/json")
            .json(&input)
            .send()
            .await
            .map_err(|e| format!("POST /functions/{function_name} failed: {e}"))?;
        Self::decode_json(res).await
    }

    // ========================================================================
    // Connectors (/v1/agents/{agent}/connectors)
    // ========================================================================

    pub async fn list_connectors(&self, agent_id: &str) -> Result<Vec<TideConnector>, String> {
        #[derive(serde::Deserialize)]
        struct Resp {
            #[serde(default)]
            data: Vec<TideConnector>,
            #[serde(default)]
            connectors: Vec<TideConnector>,
        }
        let res = self
            .http
            .get(format!(
                "{}/agents/{}/connectors",
                self.base_url,
                url_encode(agent_id)
            ))
            .headers(self.auth_headers(false))
            .send()
            .await
            .map_err(|e| format!("GET /connectors failed: {e}"))?;
        let body: Resp = Self::decode_json(res).await?;
        Ok(if !body.data.is_empty() {
            body.data
        } else {
            body.connectors
        })
    }

    pub async fn connect_connector_oauth(
        &self,
        agent_id: &str,
        connector_id: &str,
        return_url: Option<&str>,
    ) -> Result<TideConnectorConnectResponse, String> {
        let (resp, _) = self
            .connect_connector_oauth_with_cookie(agent_id, connector_id, return_url)
            .await?;
        Ok(resp)
    }

    pub async fn connect_connector_oauth_with_cookie(
        &self,
        agent_id: &str,
        connector_id: &str,
        return_url: Option<&str>,
    ) -> Result<(TideConnectorConnectResponse, Option<String>), String> {
        let mut payload = serde_json::Map::new();
        if let Some(ru) = return_url.filter(|s| !s.is_empty()) {
            payload.insert("return_url".into(), Value::String(ru.to_string()));
        }
        let res = self
            .http
            .post(format!(
                "{}/agents/{}/connectors/{}/connect",
                self.base_url,
                url_encode(agent_id),
                url_encode(connector_id)
            ))
            .headers(self.auth_headers(false))
            .header(CONTENT_TYPE, "application/json")
            .json(&Value::Object(payload))
            .send()
            .await
            .map_err(|e| format!("POST /connectors/{connector_id}/connect failed: {e}"))?;
        let cookie = extract_mcp_oauth_cookie(res.headers());
        let body: TideConnectorConnectResponse = Self::decode_json(res).await?;
        Ok((body, cookie))
    }

    pub async fn deposit_connector_token(
        &self,
        agent_id: &str,
        connector_id: &str,
        access_token: &str,
    ) -> Result<Value, String> {
        let res = self
            .http
            .post(format!(
                "{}/agents/{}/connectors/{}/connect",
                self.base_url,
                url_encode(agent_id),
                url_encode(connector_id)
            ))
            .headers(self.auth_headers(false))
            .header(CONTENT_TYPE, "application/json")
            .json(&json!({ "access_token": access_token }))
            .send()
            .await
            .map_err(|e| format!("POST /connectors/{connector_id}/connect token failed: {e}"))?;
        Self::decode_json(res).await
    }

    pub async fn complete_connector_oauth(
        &self,
        agent_id: &str,
        connector_id: &str,
        state: &str,
        code: &str,
    ) -> Result<Value, String> {
        let res = self
            .http
            .post(format!(
                "{}/agents/{}/connectors/{}/complete",
                self.base_url,
                url_encode(agent_id),
                url_encode(connector_id)
            ))
            .headers(self.auth_headers(false))
            .header(CONTENT_TYPE, "application/json")
            .json(&json!({
                "state": state,
                "code": code,
            }))
            .send()
            .await
            .map_err(|e| format!("POST /connectors/{connector_id}/complete failed: {e}"))?;
        Self::decode_json(res).await
    }

    pub async fn disconnect_connector(
        &self,
        agent_id: &str,
        connector_id: &str,
    ) -> Result<(), String> {
        let res = self
            .http
            .delete(format!(
                "{}/agents/{}/connectors/{}",
                self.base_url,
                url_encode(agent_id),
                url_encode(connector_id)
            ))
            .headers(self.auth_headers(false))
            .send()
            .await
            .map_err(|e| format!("DELETE /connectors/{connector_id} failed: {e}"))?;
        Self::check_empty(res).await
    }

    // ========================================================================
    // Skills & Snippets (/v1/agents/{agent}/skills & /snippets)
    // ========================================================================

    pub async fn list_skills(&self, agent_id: &str) -> Result<Vec<TideUserSkill>, String> {
        #[derive(serde::Deserialize)]
        struct Resp {
            #[serde(default)]
            data: Vec<TideUserSkill>,
        }
        let res = self
            .http
            .get(format!(
                "{}/agents/{}/skills",
                self.base_url,
                url_encode(agent_id)
            ))
            .headers(self.auth_headers(false))
            .send()
            .await
            .map_err(|e| format!("GET /skills failed: {e}"))?;
        let body: Resp = Self::decode_json(res).await?;
        Ok(body.data)
    }

    pub async fn get_skill(
        &self,
        agent_id: &str,
        skill_name: &str,
    ) -> Result<TideUserSkill, String> {
        let res = self
            .http
            .get(format!(
                "{}/agents/{}/skills/{}",
                self.base_url,
                url_encode(agent_id),
                url_encode(skill_name)
            ))
            .headers(self.auth_headers(false))
            .send()
            .await
            .map_err(|e| format!("GET /skills/{skill_name} failed: {e}"))?;
        Self::decode_json(res).await
    }

    pub async fn put_skill(
        &self,
        agent_id: &str,
        skill_name: &str,
        description: &str,
        instructions: &str,
    ) -> Result<TideUserSkill, String> {
        let res = self
            .http
            .put(format!(
                "{}/agents/{}/skills/{}",
                self.base_url,
                url_encode(agent_id),
                url_encode(skill_name)
            ))
            .headers(self.auth_headers(false))
            .header(CONTENT_TYPE, "application/json")
            .json(&json!({
                "description": description,
                "instructions": instructions,
            }))
            .send()
            .await
            .map_err(|e| format!("PUT /skills/{skill_name} failed: {e}"))?;
        Self::decode_json(res).await
    }

    pub async fn delete_skill(&self, agent_id: &str, skill_name: &str) -> Result<(), String> {
        let res = self
            .http
            .delete(format!(
                "{}/agents/{}/skills/{}",
                self.base_url,
                url_encode(agent_id),
                url_encode(skill_name)
            ))
            .headers(self.auth_headers(false))
            .send()
            .await
            .map_err(|e| format!("DELETE /skills/{skill_name} failed: {e}"))?;
        Self::check_empty(res).await
    }

    pub async fn list_snippets(&self, agent_id: &str) -> Result<Vec<TidePromptSnippet>, String> {
        #[derive(serde::Deserialize)]
        struct Resp {
            #[serde(default)]
            data: Vec<TidePromptSnippet>,
        }
        let res = self
            .http
            .get(format!(
                "{}/agents/{}/snippets",
                self.base_url,
                url_encode(agent_id)
            ))
            .headers(self.auth_headers(false))
            .send()
            .await
            .map_err(|e| format!("GET /snippets failed: {e}"))?;
        let body: Resp = Self::decode_json(res).await?;
        Ok(body.data)
    }

    pub async fn put_snippet(
        &self,
        agent_id: &str,
        snippet_id: &str,
        title: &str,
        body_text: &str,
    ) -> Result<TidePromptSnippet, String> {
        let res = self
            .http
            .put(format!(
                "{}/agents/{}/snippets/{}",
                self.base_url,
                url_encode(agent_id),
                url_encode(snippet_id)
            ))
            .headers(self.auth_headers(false))
            .header(CONTENT_TYPE, "application/json")
            .json(&json!({
                "title": title,
                "body": body_text,
            }))
            .send()
            .await
            .map_err(|e| format!("PUT /snippets/{snippet_id} failed: {e}"))?;
        Self::decode_json(res).await
    }

    pub async fn delete_snippet(&self, agent_id: &str, snippet_id: &str) -> Result<(), String> {
        let res = self
            .http
            .delete(format!(
                "{}/agents/{}/snippets/{}",
                self.base_url,
                url_encode(agent_id),
                url_encode(snippet_id)
            ))
            .headers(self.auth_headers(false))
            .send()
            .await
            .map_err(|e| format!("DELETE /snippets/{snippet_id} failed: {e}"))?;
        Self::check_empty(res).await
    }

    // ========================================================================
    // Workspace & Files (/v1/workspace & /v1/conversations/{id}/files)
    // ========================================================================

    pub async fn inspect_local_workspace(
        &self,
        workdir: &str,
    ) -> Result<TideWorkspaceInspectResponse, String> {
        let res = self
            .http
            .get(format!(
                "{}/workspace?workdir={}",
                self.base_url,
                url_encode(workdir)
            ))
            .headers(self.auth_headers(false))
            .send()
            .await
            .map_err(|e| format!("GET /workspace failed: {e}"))?;
        Self::decode_json(res).await
    }

    pub async fn init_workspace_git(
        &self,
        workdir: &str,
    ) -> Result<TideWorkspaceGitInitResponse, String> {
        let res = self
            .http
            .post(format!("{}/workspace/git-init", self.base_url))
            .headers(self.auth_headers(false))
            .header(CONTENT_TYPE, "application/json")
            .json(&json!({ "workdir": workdir }))
            .send()
            .await
            .map_err(|e| format!("POST /workspace/git-init failed: {e}"))?;
        Self::decode_json(res).await
    }

    pub async fn list_local_workspace_files(
        &self,
        workdir: &str,
        query: Option<&str>,
    ) -> Result<(Vec<TideWorkspaceFileEntry>, Option<TideGitInfo>), String> {
        #[derive(serde::Deserialize)]
        struct Resp {
            #[serde(default)]
            data: Vec<TideWorkspaceFileEntry>,
            #[serde(default)]
            files: Vec<TideWorkspaceFileEntry>,
            git: Option<TideGitInfo>,
        }
        let mut url = format!(
            "{}/workspace/files?workdir={}",
            self.base_url,
            url_encode(workdir)
        );
        if let Some(q) = query.filter(|s| !s.is_empty()) {
            url.push_str(&format!("&q={}", url_encode(q)));
        }
        let res = self
            .http
            .get(url)
            .headers(self.auth_headers(false))
            .send()
            .await
            .map_err(|e| format!("GET /workspace/files failed: {e}"))?;
        let body: Resp = Self::decode_json(res).await?;
        let items = if !body.data.is_empty() {
            body.data
        } else {
            body.files
        };
        Ok((items, body.git))
    }

    pub async fn list_session_files(
        &self,
        conversation_id: &str,
    ) -> Result<Vec<TideWorkspaceFileEntry>, String> {
        #[derive(serde::Deserialize)]
        struct Resp {
            #[serde(default)]
            data: Vec<TideWorkspaceFileEntry>,
            #[serde(default)]
            files: Vec<TideWorkspaceFileEntry>,
        }
        let res = self
            .http
            .get(format!(
                "{}/conversations/{}/files",
                self.base_url,
                url_encode(conversation_id)
            ))
            .headers(self.auth_headers(false))
            .send()
            .await
            .map_err(|e| format!("GET /files failed: {e}"))?;
        let body: Resp = Self::decode_json(res).await?;
        Ok(if !body.data.is_empty() {
            body.data
        } else {
            body.files
        })
    }

    pub async fn read_local_workspace_file(
        &self,
        workdir: &str,
        path: &str,
    ) -> Result<TideFileContentResponse, String> {
        let res = self
            .http
            .get(format!(
                "{}/workspace/files/content?workdir={}&path={}",
                self.base_url,
                url_encode(workdir),
                url_encode(path)
            ))
            .headers(self.auth_headers(false))
            .send()
            .await
            .map_err(|e| format!("GET /workspace/files/content failed: {e}"))?;
        Self::decode_json(res).await
    }

    pub async fn read_session_file(
        &self,
        conversation_id: &str,
        path: &str,
    ) -> Result<TideFileContentResponse, String> {
        let res = self
            .http
            .get(format!(
                "{}/conversations/{}/files/content?path={}",
                self.base_url,
                url_encode(conversation_id),
                url_encode(path)
            ))
            .headers(self.auth_headers(false))
            .send()
            .await
            .map_err(|e| format!("GET /files/content failed: {e}"))?;
        Self::decode_json(res).await
    }

    pub async fn write_session_file(
        &self,
        conversation_id: &str,
        path: &str,
        content: &str,
    ) -> Result<(), String> {
        let res = self
            .http
            .put(format!(
                "{}/conversations/{}/files/content?path={}",
                self.base_url,
                url_encode(conversation_id),
                url_encode(path)
            ))
            .headers(self.auth_headers(false))
            .header(CONTENT_TYPE, "application/json")
            .json(&json!({ "content": content }))
            .send()
            .await
            .map_err(|e| format!("PUT /files/content failed: {e}"))?;
        Self::check_empty(res).await
    }

    pub async fn get_session_file_history(
        &self,
        conversation_id: &str,
        path: Option<&str>,
    ) -> Result<Vec<TideFileHistoryEntry>, String> {
        #[derive(serde::Deserialize)]
        struct Resp {
            #[serde(default)]
            data: Vec<TideFileHistoryEntry>,
            #[serde(default)]
            history: Vec<TideFileHistoryEntry>,
        }
        let mut url = format!(
            "{}/conversations/{}/files/history",
            self.base_url,
            url_encode(conversation_id)
        );
        if let Some(p) = path.filter(|s| !s.is_empty()) {
            url.push_str(&format!("?path={}", url_encode(p)));
        }
        let res = self
            .http
            .get(url)
            .headers(self.auth_headers(false))
            .send()
            .await
            .map_err(|e| format!("GET /files/history failed: {e}"))?;
        let body: Resp = Self::decode_json(res).await?;
        Ok(if !body.data.is_empty() {
            body.data
        } else {
            body.history
        })
    }

    pub async fn session_file_op(
        &self,
        conversation_id: &str,
        op: &str,
        path: &str,
        target: Option<&str>,
    ) -> Result<(), String> {
        let mut payload = serde_json::Map::new();
        payload.insert("op".into(), Value::String(op.to_string()));
        payload.insert("path".into(), Value::String(path.to_string()));
        if let Some(t) = target.filter(|s| !s.is_empty()) {
            payload.insert("target".into(), Value::String(t.to_string()));
        }
        let res = self
            .http
            .post(format!(
                "{}/conversations/{}/files/ops",
                self.base_url,
                url_encode(conversation_id)
            ))
            .headers(self.auth_headers(false))
            .header(CONTENT_TYPE, "application/json")
            .json(&Value::Object(payload))
            .send()
            .await
            .map_err(|e| format!("POST /files/ops failed: {e}"))?;
        Self::check_empty(res).await
    }

    pub async fn link_session_file(
        &self,
        conversation_id: &str,
        path: &str,
    ) -> Result<Value, String> {
        let res = self
            .http
            .post(format!(
                "{}/conversations/{}/files/link",
                self.base_url,
                url_encode(conversation_id)
            ))
            .headers(self.auth_headers(false))
            .header(CONTENT_TYPE, "application/json")
            .json(&json!({ "path": path }))
            .send()
            .await
            .map_err(|e| format!("POST /files/link failed: {e}"))?;
        Self::decode_json(res).await
    }

    pub async fn get_workspace_diff(
        &self,
        conversation_id: &str,
    ) -> Result<(Vec<TideWorkspaceDiffFile>, Option<String>), String> {
        #[derive(serde::Deserialize)]
        struct Resp {
            #[serde(default)]
            files: Vec<TideWorkspaceDiffFile>,
            #[serde(default)]
            data: Vec<TideWorkspaceDiffFile>,
            diff: Option<String>,
        }
        let res = self
            .http
            .get(format!(
                "{}/conversations/{}/files/diff",
                self.base_url,
                url_encode(conversation_id)
            ))
            .headers(self.auth_headers(false))
            .send()
            .await
            .map_err(|e| format!("GET /files/diff failed: {e}"))?;
        let body: Resp = Self::decode_json(res).await?;
        let items = if !body.files.is_empty() {
            body.files
        } else {
            body.data
        };
        Ok((items, body.diff))
    }

    pub async fn review_workspace_files(
        &self,
        conversation_id: &str,
        action: &str,
        paths: Option<&[String]>,
        message: Option<&str>,
    ) -> Result<(), String> {
        let mut payload = serde_json::Map::new();
        payload.insert("action".into(), Value::String(action.to_string()));
        if let Some(p) = paths.filter(|list| !list.is_empty()) {
            payload.insert(
                "paths".into(),
                Value::Array(p.iter().cloned().map(Value::String).collect()),
            );
        }
        if let Some(m) = message.filter(|s| !s.is_empty()) {
            payload.insert("message".into(), Value::String(m.to_string()));
        }
        let res = self
            .http
            .post(format!(
                "{}/conversations/{}/files/review",
                self.base_url,
                url_encode(conversation_id)
            ))
            .headers(self.auth_headers(false))
            .header(CONTENT_TYPE, "application/json")
            .json(&Value::Object(payload))
            .send()
            .await
            .map_err(|e| format!("POST /files/review failed: {e}"))?;
        Self::check_empty(res).await
    }

    // ========================================================================
    // Conversations, Turns, Approvals, Sub-Agents, Screens & Replay
    // ========================================================================

    pub async fn list_conversations(
        &self,
        agent: Option<&str>,
        query: Option<&str>,
        limit: usize,
        cursor: Option<&str>,
    ) -> Result<TideConversationsPage, String> {
        let mut params = vec![format!("limit={limit}")];
        if let Some(a) = agent.filter(|s| !s.is_empty()) {
            params.push(format!("agent={}", url_encode(a)));
        }
        if let Some(q) = query.filter(|s| !s.is_empty()) {
            params.push(format!("q={}", url_encode(q)));
        }
        if let Some(c) = cursor.filter(|s| !s.is_empty()) {
            params.push(format!("cursor={}", url_encode(c)));
        }
        let url = format!("{}/conversations?{}", self.base_url, params.join("&"));
        let res = self
            .http
            .get(url)
            .headers(self.auth_headers(false))
            .send()
            .await
            .map_err(|e| format!("GET /conversations failed: {e}"))?;
        Self::decode_json(res).await
    }

    pub async fn resolve_continue_session(&self, agent: &str, workdir: &str) -> Option<String> {
        let page = self
            .list_conversations(Some(agent), None, 15, None)
            .await
            .ok()?;
        let fallback = page.data.first().map(|c| c.id.clone());
        for item in page.data.iter().take(8) {
            if let Ok(conv) = self.get_conversation(&item.id).await {
                if conv.workdir.as_deref() == Some(workdir) {
                    return Some(item.id.clone());
                }
            }
        }
        fallback
    }

    pub async fn get_conversation(
        &self,
        conversation_id: &str,
    ) -> Result<TideConversationSummary, String> {
        let res = self
            .http
            .get(format!(
                "{}/conversations/{}",
                self.base_url,
                url_encode(conversation_id)
            ))
            .headers(self.auth_headers(false))
            .send()
            .await
            .map_err(|e| format!("GET /conversations/{conversation_id} failed: {e}"))?;
        Self::decode_json(res).await
    }

    pub async fn patch_conversation(
        &self,
        conversation_id: &str,
        title: Option<&str>,
        model: Option<&str>,
        reasoning_effort: Option<&str>,
    ) -> Result<TideConversationSummary, String> {
        let mut body = serde_json::Map::new();
        if let Some(t) = title {
            body.insert("title".into(), Value::String(t.to_string()));
        }
        if let Some(m) = model {
            body.insert("model".into(), Value::String(m.to_string()));
        }
        if let Some(e) = reasoning_effort {
            body.insert("reasoning_effort".into(), Value::String(e.to_string()));
        }
        let res = self
            .http
            .patch(format!(
                "{}/conversations/{}",
                self.base_url,
                url_encode(conversation_id)
            ))
            .headers(self.auth_headers(false))
            .header(CONTENT_TYPE, "application/json")
            .json(&Value::Object(body))
            .send()
            .await
            .map_err(|e| format!("PATCH /conversations failed: {e}"))?;
        match Self::decode_json(res).await {
            Ok(summary) => Ok(summary),
            Err(err)
                if err.contains("model_not_allowed")
                    && model.is_some_and(|m| !m.trim().is_empty()) =>
            {
                let cur = self.get_conversation(conversation_id).await?;
                let app_id = if cur.agent.is_empty() {
                    crate::config::DEFAULT_AGENT_ID.to_string()
                } else {
                    cur.agent.clone()
                };
                self.put_daemon_session_model(
                    &app_id,
                    conversation_id,
                    model.unwrap_or_default(),
                    reasoning_effort,
                )
                .await?;
                if let Some(t) = title {
                    let _ = Box::pin(self.patch_conversation(conversation_id, Some(t), None, None))
                        .await;
                }
                self.get_conversation(conversation_id).await
            }
            Err(err) => Err(err),
        }
    }

    pub async fn put_daemon_session_model(
        &self,
        app_id: &str,
        conversation_id: &str,
        model: &str,
        reasoning_effort: Option<&str>,
    ) -> Result<(), String> {
        let mut headers = HeaderMap::new();
        let uid = self.resolved_mcp_user_id();
        if let Ok(val) = HeaderValue::from_str(&uid) {
            headers.insert("x-user-id", val);
        }
        if let Some(gw_key) = crate::config::active_gateway_api_key() {
            if let Ok(val) = HeaderValue::from_str(&format!("Bearer {}", gw_key.trim())) {
                headers.insert(AUTHORIZATION, val);
            }
        }
        let mut payload = serde_json::Map::new();
        payload.insert("model".into(), Value::String(model.trim().to_string()));
        if let Some(eff) = reasoning_effort.filter(|s| !s.trim().is_empty()) {
            payload.insert(
                "reasoning_effort".into(),
                Value::String(eff.trim().to_string()),
            );
        }
        let res = self
            .http
            .put(format!(
                "{}/api/apps/{}/sessions/{}/model",
                self.daemon_root_url,
                url_encode(app_id),
                url_encode(conversation_id)
            ))
            .headers(headers)
            .header(CONTENT_TYPE, "application/json")
            .json(&Value::Object(payload))
            .send()
            .await
            .map_err(|e| format!("PUT /api/apps/{app_id}/sessions/model failed: {e}"))?;
        let _: Value = Self::decode_json(res).await?;
        Ok(())
    }

    pub async fn delete_conversation(&self, conversation_id: &str) -> Result<(), String> {
        let res = self
            .http
            .delete(format!(
                "{}/conversations/{}",
                self.base_url,
                url_encode(conversation_id)
            ))
            .headers(self.auth_headers(false))
            .send()
            .await
            .map_err(|e| format!("DELETE /conversations failed: {e}"))?;
        Self::check_empty(res).await
    }

    pub async fn list_rich_messages(
        &self,
        conversation_id: &str,
    ) -> Result<TideRichMessagesResponse, String> {
        let encoded_id = url_encode(conversation_id);
        let mut combined: Option<TideRichMessagesResponse> = None;
        let mut after_cursor: Option<String> = None;

        for _ in 0..25 {
            let url = match after_cursor.as_deref() {
                Some(cur) => format!(
                    "{}/conversations/{}/messages?include=parts&limit=100&after={}",
                    self.base_url,
                    encoded_id,
                    url_encode(cur)
                ),
                None => format!(
                    "{}/conversations/{}/messages?include=parts&limit=100",
                    self.base_url, encoded_id
                ),
            };
            let res = self
                .http
                .get(url)
                .headers(self.auth_headers(false))
                .send()
                .await
                .map_err(|e| format!("GET /messages?include=parts failed: {e}"))?;
            let page: TideRichMessagesResponse = Self::decode_json(res).await?;
            let next = page
                .next_cursor
                .clone()
                .filter(|c| !c.trim().is_empty() && Some(c.as_str()) != after_cursor.as_deref());

            match combined.as_mut() {
                None => combined = Some(page),
                Some(acc) => {
                    acc.data.extend(page.data);
                    if page.last_seq.is_some() {
                        acc.last_seq = page.last_seq;
                    }
                    if page.status.is_some() {
                        acc.status = page.status;
                    }
                    acc.next_cursor = next.clone();
                }
            }

            if next.is_none() {
                break;
            }
            after_cursor = next;
        }

        Ok(combined.unwrap_or_default())
    }

    pub async fn list_conversation_agents(
        &self,
        conversation_id: &str,
    ) -> Result<Vec<TideRunView>, String> {
        #[derive(serde::Deserialize)]
        struct Resp {
            #[serde(default)]
            data: Vec<TideRunView>,
            #[serde(default)]
            agents: Vec<TideRunView>,
        }
        let res = self
            .http
            .get(format!(
                "{}/conversations/{}/agents",
                self.base_url,
                url_encode(conversation_id)
            ))
            .headers(self.auth_headers(false))
            .send()
            .await
            .map_err(|e| format!("GET /conversations/{conversation_id}/agents failed: {e}"))?;
        let body: Resp = Self::decode_json(res).await?;
        Ok(if !body.data.is_empty() {
            body.data
        } else {
            body.agents
        })
    }

    pub async fn stream_create_conversation(
        &self,
        input: CreateConversationParams,
        tx: mpsc::UnboundedSender<TideSseEnvelope>,
    ) -> Result<(), String> {
        let agent_id = input.agent.clone();
        let requested_model = input.model.clone().filter(|s| !s.is_empty());
        let first_message = input.message.clone().filter(|s| !s.is_empty());
        let first_mode = input.mode.clone().filter(|s| !s.is_empty());
        let first_cid = input.client_message_id.clone().filter(|s| !s.is_empty());
        let first_attachments = input.attachments.clone();
        let first_client_tools = input.client_tools.clone();

        let mut payload = serde_json::Map::new();
        payload.insert("agent".into(), Value::String(input.agent));
        payload.insert("stream".into(), Value::Bool(true));
        payload.insert("agents".into(), Value::String("all".into()));
        payload.insert(
            "client".into(),
            serde_json::to_value(TideClientInfo {
                surface: "terminal".to_string(),
                tools: input.client_tools,
            })
            .unwrap_or_else(|_| json!({"surface": "terminal"})),
        );

        if let Some(ref m) = requested_model {
            payload.insert("model".into(), Value::String(m.clone()));
        }
        if let Some(t) = input.title.filter(|s| !s.is_empty()) {
            payload.insert("title".into(), Value::String(t));
        }
        if let Some(w) = input.workdir.filter(|s| !s.is_empty()) {
            payload.insert("workdir".into(), Value::String(w));
        }
        if let Some(mode) = input.mode.filter(|s| !s.is_empty()) {
            payload.insert("mode".into(), Value::String(mode));
        }
        if let Some(cid) = input.client_message_id.filter(|s| !s.is_empty()) {
            payload.insert("client_message_id".into(), Value::String(cid));
        }
        if let Some(ctx) = input.context {
            payload.insert("context".into(), ctx);
        }
        if !input.attachments.is_empty() {
            if let Ok(att_val) = serde_json::to_value(&input.attachments) {
                payload.insert("attachments".into(), att_val);
            }
        }
        if let Some(msg) = input.message.filter(|s| !s.is_empty()) {
            let skills = extract_skills_from_message(&msg);
            if let Some(first) = skills.first() {
                payload.insert("skill".into(), Value::String(first.clone()));
                if let Ok(focus_val) = serde_json::to_value(TideFocus { skills }) {
                    payload.insert("focus".into(), focus_val);
                }
            }
            payload.insert("message".into(), Value::String(msg));
        }

        let url = format!("{}/conversations", self.base_url);
        match self
            .post_sse_with_retry(url.clone(), Value::Object(payload.clone()), tx.clone())
            .await
        {
            Ok(()) => Ok(()),
            Err(err) if err.contains("model_not_allowed") && requested_model.is_some() => {
                let target_model = requested_model.unwrap_or_default();
                let mut create_only = payload;
                create_only.remove("model");
                create_only.remove("message");
                create_only.remove("attachments");
                create_only.remove("skill");
                create_only.remove("focus");
                create_only.insert("stream".into(), Value::Bool(false));

                let res = self
                    .http
                    .post(&url)
                    .headers(self.auth_headers(false))
                    .header(CONTENT_TYPE, "application/json")
                    .json(&Value::Object(create_only))
                    .send()
                    .await
                    .map_err(|e| format!("POST /conversations fallback failed: {e}"))?;
                let created: TideConversationSummary = Self::decode_json(res).await?;
                self.put_daemon_session_model(&agent_id, &created.id, &target_model, None)
                    .await?;
                let _ = tx.send(TideSseEnvelope {
                    sse_id: None,
                    event_type: "conversation_created".to_string(),
                    data: json!({
                        "conversation_id": created.id,
                        "id": created.id,
                        "model": target_model,
                    }),
                });
                if let Some(msg) = first_message {
                    self.stream_message(
                        &created.id,
                        PostMessageParams {
                            content: msg,
                            mode: first_mode,
                            mid_turn_mode: None,
                            supersede_approvals: false,
                            client_message_id: first_cid,
                            attachments: first_attachments,
                            client_tools: first_client_tools,
                        },
                        tx,
                    )
                    .await
                } else {
                    Ok(())
                }
            }
            Err(err) => Err(err),
        }
    }

    pub async fn post_message_queued(
        &self,
        conversation_id: &str,
        input: PostMessageParams,
    ) -> Result<(), String> {
        let mut payload = build_message_json(&input, false);
        if let Value::Object(ref mut map) = payload {
            map.insert("wait".into(), Value::Number(0.into()));
        }
        let res = self
            .http
            .post(format!(
                "{}/conversations/{}/messages",
                self.base_url,
                url_encode(conversation_id)
            ))
            .headers(self.auth_headers(false))
            .header(CONTENT_TYPE, "application/json")
            .json(&payload)
            .send()
            .await
            .map_err(|e| format!("POST /messages queue failed: {e}"))?;
        Self::check_empty(res).await
    }

    /// Sends a direct steering message to a running sub-agent conversation (`{conversation}~{run}`).
    pub async fn steer_subagent_conversation(
        &self,
        child_conversation_id: &str,
        message: &str,
    ) -> Result<(), String> {
        let res = self
            .http
            .post(format!(
                "{}/conversations/{}/messages",
                self.base_url,
                url_encode(child_conversation_id)
            ))
            .headers(self.auth_headers(false))
            .header(CONTENT_TYPE, "application/json")
            .json(&json!({
                "message": message,
                "mid_turn_mode": "inject",
                "wait": 0,
            }))
            .send()
            .await
            .map_err(|e| format!("POST subagent /messages failed: {e}"))?;
        Self::check_empty(res).await
    }

    pub async fn stream_message(
        &self,
        conversation_id: &str,
        input: PostMessageParams,
        tx: mpsc::UnboundedSender<TideSseEnvelope>,
    ) -> Result<(), String> {
        let payload = build_message_json(&input, true);
        let url = format!(
            "{}/conversations/{}/messages",
            self.base_url,
            url_encode(conversation_id)
        );
        self.post_sse_with_retry(url, payload, tx).await
    }

    pub async fn follow_conversation_events(
        &self,
        conversation_id: &str,
        since: u64,
        until: &str,
        tx: mpsc::UnboundedSender<TideSseEnvelope>,
    ) -> Result<(), String> {
        let mut url = format!(
            "{}/conversations/{}/events?since={since}&agents=all",
            self.base_url,
            url_encode(conversation_id)
        );
        if !until.is_empty() {
            url.push_str(&format!("&until={}", url_encode(until)));
        }
        let res = self
            .http
            .get(url)
            .headers(self.auth_headers(true))
            .send()
            .await
            .map_err(|e| format!("GET /events follow failed: {e}"))?;
        consume_sse_response(res, tx).await
    }

    pub async fn follow_global_events(
        &self,
        agent: Option<&str>,
        tx: mpsc::UnboundedSender<TideSseEnvelope>,
    ) -> Result<(), String> {
        let url = match agent.filter(|s| !s.is_empty()) {
            Some(a) => format!("{}/events?agent={}", self.base_url, url_encode(a)),
            None => format!("{}/events", self.base_url),
        };
        let res = self
            .http
            .get(url)
            .headers(self.auth_headers(true))
            .send()
            .await
            .map_err(|e| format!("GET /v1/events failed: {e}"))?;
        consume_sse_response(res, tx).await
    }

    pub async fn stream_approval(
        &self,
        conversation_id: &str,
        approval_id: &str,
        decision: ApprovalDecisionPayload,
        tx: mpsc::UnboundedSender<TideSseEnvelope>,
    ) -> Result<(), String> {
        let body = decision.to_json(true);
        let url = format!(
            "{}/conversations/{}/approvals/{}",
            self.base_url,
            url_encode(conversation_id),
            url_encode(approval_id)
        );
        self.post_sse_with_retry(url, body, tx).await
    }

    pub async fn decide_approval_non_streaming(
        &self,
        conversation_id: &str,
        approval_id: &str,
        decision: ApprovalDecisionPayload,
    ) -> Result<(), String> {
        let body = decision.to_json(false);
        let res = self
            .http
            .post(format!(
                "{}/conversations/{}/approvals/{}",
                self.base_url,
                url_encode(conversation_id),
                url_encode(approval_id)
            ))
            .headers(self.auth_headers(false))
            .header(CONTENT_TYPE, "application/json")
            .json(&body)
            .send()
            .await
            .map_err(|e| format!("POST /approvals failed: {e}"))?;
        Self::check_empty(res).await
    }

    pub async fn cancel_conversation(
        &self,
        conversation_id: &str,
    ) -> Result<TideConversationSummary, String> {
        let res = self
            .http
            .post(format!(
                "{}/conversations/{}/cancel",
                self.base_url,
                url_encode(conversation_id)
            ))
            .headers(self.auth_headers(false))
            .header(CONTENT_TYPE, "application/json")
            .body("{}")
            .send()
            .await
            .map_err(|e| format!("POST /cancel failed: {e}"))?;
        Self::decode_json(res).await
    }

    pub async fn get_context(
        &self,
        conversation_id: &str,
    ) -> Result<TideContextInspectResponse, String> {
        let res = self
            .http
            .get(format!(
                "{}/conversations/{}/context",
                self.base_url,
                url_encode(conversation_id)
            ))
            .headers(self.auth_headers(false))
            .send()
            .await
            .map_err(|e| format!("GET /context failed: {e}"))?;
        Self::decode_json(res).await
    }

    pub async fn compact_conversation(&self, conversation_id: &str) -> Result<Value, String> {
        let res = self
            .http
            .post(format!(
                "{}/conversations/{}/compact",
                self.base_url,
                url_encode(conversation_id)
            ))
            .headers(self.auth_headers(false))
            .header(CONTENT_TYPE, "application/json")
            .body("{}")
            .send()
            .await
            .map_err(|e| format!("POST /compact failed: {e}"))?;
        Self::decode_json(res).await
    }

    pub async fn fork_conversation(
        &self,
        conversation_id: &str,
        before_seq: Option<u64>,
        title: Option<&str>,
    ) -> Result<TideConversationSummary, String> {
        let mut payload = serde_json::Map::new();
        if let Some(seq) = before_seq.filter(|s| *s > 0) {
            payload.insert("before_seq".into(), Value::Number(seq.into()));
        }
        if let Some(t) = title.filter(|s| !s.is_empty()) {
            payload.insert("title".into(), Value::String(t.to_string()));
        }
        let res = self
            .http
            .post(format!(
                "{}/conversations/{}/fork",
                self.base_url,
                url_encode(conversation_id)
            ))
            .headers(self.auth_headers(false))
            .header(CONTENT_TYPE, "application/json")
            .json(&Value::Object(payload))
            .send()
            .await
            .map_err(|e| format!("POST /fork failed: {e}"))?;
        Self::decode_json(res).await
    }

    pub async fn export_conversation(
        &self,
        conversation_id: &str,
        format: &str,
    ) -> Result<String, String> {
        let res = self
            .http
            .get(format!(
                "{}/conversations/{}/export?format={}",
                self.base_url,
                url_encode(conversation_id),
                url_encode(format)
            ))
            .headers(self.auth_headers(false))
            .send()
            .await
            .map_err(|e| format!("GET /export failed: {e}"))?;
        let raw = Self::decode_text(res).await?;
        if let Ok(val) = serde_json::from_str::<Value>(&raw) {
            if let Some(md) = val
                .get("content")
                .or_else(|| val.get("markdown"))
                .and_then(Value::as_str)
            {
                return Ok(md.to_string());
            }
        }
        Ok(raw)
    }

    pub async fn list_queue(&self, conversation_id: &str) -> Result<Vec<TideQueueItem>, String> {
        #[derive(serde::Deserialize)]
        struct Resp {
            #[serde(default)]
            data: Vec<TideQueueItem>,
        }
        let res = self
            .http
            .get(format!(
                "{}/conversations/{}/queue",
                self.base_url,
                url_encode(conversation_id)
            ))
            .headers(self.auth_headers(false))
            .send()
            .await
            .map_err(|e| format!("GET /queue failed: {e}"))?;
        let body: Resp = Self::decode_json(res).await?;
        Ok(body.data)
    }

    pub async fn delete_queue_entry(
        &self,
        conversation_id: &str,
        entry_id: &str,
    ) -> Result<(), String> {
        let res = self
            .http
            .delete(format!(
                "{}/conversations/{}/queue/{}",
                self.base_url,
                url_encode(conversation_id),
                url_encode(entry_id)
            ))
            .headers(self.auth_headers(false))
            .send()
            .await
            .map_err(|e| format!("DELETE /queue/{entry_id} failed: {e}"))?;
        Self::check_empty(res).await
    }

    pub async fn post_tool_screen_action(
        &self,
        conversation_id: &str,
        call_id: &str,
        action_payload: Value,
    ) -> Result<Value, String> {
        let res = self
            .http
            .post(format!(
                "{}/conversations/{}/screens/{}",
                self.base_url,
                url_encode(conversation_id),
                url_encode(call_id)
            ))
            .headers(self.auth_headers(false))
            .header(CONTENT_TYPE, "application/json")
            .json(&action_payload)
            .send()
            .await
            .map_err(|e| format!("POST /screens/{call_id} failed: {e}"))?;
        Self::decode_json(res).await
    }

    pub async fn get_replay(&self, conversation_id: &str) -> Result<TideReplayResponse, String> {
        let res = self
            .http
            .get(format!(
                "{}/conversations/{}/replay",
                self.base_url,
                url_encode(conversation_id)
            ))
            .headers(self.auth_headers(false))
            .send()
            .await
            .map_err(|e| format!("GET /replay failed: {e}"))?;
        Self::decode_json(res).await
    }

    pub async fn run_replay(
        &self,
        conversation_id: &str,
        live_llm: bool,
    ) -> Result<TideReplayResponse, String> {
        let mode = if live_llm { "live" } else { "deterministic" };
        let res = self
            .http
            .post(format!(
                "{}/conversations/{}/replay",
                self.base_url,
                url_encode(conversation_id)
            ))
            .headers(self.auth_headers(false))
            .header(CONTENT_TYPE, "application/json")
            .json(&json!({ "mode": mode }))
            .send()
            .await
            .map_err(|e| format!("POST /replay failed: {e}"))?;
        Self::decode_json(res).await
    }

    pub async fn run_replay_history(
        &self,
        conversation_id: &str,
    ) -> Result<TideReplayResponse, String> {
        let res = self
            .http
            .post(format!(
                "{}/conversations/{}/replay/history",
                self.base_url,
                url_encode(conversation_id)
            ))
            .headers(self.auth_headers(false))
            .header(CONTENT_TYPE, "application/json")
            .body("{}")
            .send()
            .await
            .map_err(|e| format!("POST /replay/history failed: {e}"))?;
        Self::decode_json(res).await
    }

    pub async fn delete_replay(&self, conversation_id: &str) -> Result<(), String> {
        let res = self
            .http
            .delete(format!(
                "{}/conversations/{}/replay",
                self.base_url,
                url_encode(conversation_id)
            ))
            .headers(self.auth_headers(false))
            .send()
            .await
            .map_err(|e| format!("DELETE /replay failed: {e}"))?;
        Self::check_empty(res).await
    }

    pub async fn list_tasks(
        &self,
        conversation_id: &str,
    ) -> Result<Vec<TideBackgroundTaskRecord>, String> {
        #[derive(serde::Deserialize)]
        struct Resp {
            #[serde(default)]
            data: Vec<TideBackgroundTaskRecord>,
        }
        let res = self
            .http
            .get(format!(
                "{}/conversations/{}/tasks",
                self.base_url,
                url_encode(conversation_id)
            ))
            .headers(self.auth_headers(false))
            .send()
            .await
            .map_err(|e| format!("GET /tasks failed: {e}"))?;
        let body: Resp = Self::decode_json(res).await?;
        Ok(body
            .data
            .into_iter()
            .map(|mut r| {
                if r.task_id.is_empty() {
                    if let Some(ref id) = r.id {
                        r.task_id = id.clone();
                    }
                }
                r
            })
            .filter(|r| !r.task_id.is_empty())
            .collect())
    }

    pub async fn cancel_task(&self, conversation_id: &str, task_id: &str) -> Result<(), String> {
        let res = self
            .http
            .post(format!(
                "{}/conversations/{}/tasks/{}/cancel",
                self.base_url,
                url_encode(conversation_id),
                url_encode(task_id)
            ))
            .headers(self.auth_headers(false))
            .header(CONTENT_TYPE, "application/json")
            .body("{}")
            .send()
            .await
            .map_err(|e| format!("POST /tasks/cancel failed: {e}"))?;
        Self::check_empty(res).await
    }

    pub async fn get_memory(
        &self,
        conversation_id: &str,
    ) -> Result<TideConversationMemory, String> {
        let res = self
            .http
            .get(format!(
                "{}/conversations/{}/memory",
                self.base_url,
                url_encode(conversation_id)
            ))
            .headers(self.auth_headers(false))
            .send()
            .await
            .map_err(|e| format!("GET /memory failed: {e}"))?;
        Self::decode_json(res).await
    }

    pub async fn list_pins(&self, conversation_id: &str) -> Result<Vec<TideMessagePin>, String> {
        #[derive(serde::Deserialize)]
        struct Resp {
            #[serde(default)]
            data: Vec<TideMessagePin>,
        }
        let res = self
            .http
            .get(format!(
                "{}/conversations/{}/pins",
                self.base_url,
                url_encode(conversation_id)
            ))
            .headers(self.auth_headers(false))
            .send()
            .await
            .map_err(|e| format!("GET /pins failed: {e}"))?;
        let body: Resp = Self::decode_json(res).await?;
        Ok(body.data)
    }

    pub async fn post_pin(
        &self,
        conversation_id: &str,
        message_id: &str,
        text: Option<&str>,
    ) -> Result<(), String> {
        let mut payload = serde_json::Map::new();
        payload.insert("message_id".into(), Value::String(message_id.to_string()));
        if let Some(t) = text.filter(|s| !s.is_empty()) {
            payload.insert("text".into(), Value::String(t.to_string()));
        }
        let res = self
            .http
            .post(format!(
                "{}/conversations/{}/pins",
                self.base_url,
                url_encode(conversation_id)
            ))
            .headers(self.auth_headers(false))
            .header(CONTENT_TYPE, "application/json")
            .json(&Value::Object(payload))
            .send()
            .await
            .map_err(|e| format!("POST /pins failed: {e}"))?;
        Self::check_empty(res).await
    }

    pub async fn delete_pin(&self, conversation_id: &str, message_id: &str) -> Result<(), String> {
        let res = self
            .http
            .delete(format!(
                "{}/conversations/{}/pins/{}",
                self.base_url,
                url_encode(conversation_id),
                url_encode(message_id)
            ))
            .headers(self.auth_headers(false))
            .send()
            .await
            .map_err(|e| format!("DELETE /pins/{message_id} failed: {e}"))?;
        Self::check_empty(res).await
    }

    pub async fn post_feedback(
        &self,
        conversation_id: &str,
        message_id: &str,
        rating: &str,
    ) -> Result<(), String> {
        let res = self
            .http
            .post(format!(
                "{}/conversations/{}/feedback",
                self.base_url,
                url_encode(conversation_id)
            ))
            .headers(self.auth_headers(false))
            .header(CONTENT_TYPE, "application/json")
            .json(&json!({
                "message_id": message_id,
                "rating": rating,
            }))
            .send()
            .await
            .map_err(|e| format!("POST /feedback failed: {e}"))?;
        Self::check_empty(res).await
    }

    // ========================================================================
    // Files Upload / Download & Audio Transcription (/v1/files, /v1/audio)
    // ========================================================================

    pub async fn upload_file(&self, file_path: &Path) -> Result<TideAttachment, String> {
        let file_name = file_path
            .file_name()
            .and_then(|n| n.to_str())
            .filter(|s| !s.is_empty())
            .unwrap_or("attachment.bin");
        let bytes = tokio::fs::read(file_path)
            .await
            .map_err(|e| format!("Cannot read {}: {e}", file_path.display()))?;
        let mime = guess_mime_type(file_path);
        let res = self
            .http
            .post(format!(
                "{}/files?name={}",
                self.base_url,
                url_encode(file_name)
            ))
            .headers(self.auth_headers(false))
            .header(CONTENT_TYPE, mime)
            .body(bytes)
            .send()
            .await
            .map_err(|e| format!("POST /files failed: {e}"))?;
        Self::decode_json(res).await
    }

    pub async fn download_file(&self, hash: &str) -> Result<Vec<u8>, String> {
        let res = self
            .http
            .get(format!("{}/files/{}", self.base_url, url_encode(hash)))
            .headers(self.auth_headers(false))
            .send()
            .await
            .map_err(|e| format!("GET /files/{hash} failed: {e}"))?;
        let status = res.status();
        let bytes = res
            .bytes()
            .await
            .map_err(|e| format!("Download read error: {e}"))?;
        if !status.is_success() {
            return Err(extract_api_error(status, &bytes));
        }
        Ok(bytes.to_vec())
    }

    pub async fn transcribe_audio(&self, audio_path: &Path) -> Result<String, String> {
        let bytes = tokio::fs::read(audio_path)
            .await
            .map_err(|e| format!("Cannot read {}: {e}", audio_path.display()))?;
        let mime = guess_audio_mime_type(audio_path);
        let res = self
            .http
            .post(format!("{}/audio/transcriptions", self.base_url))
            .headers(self.auth_headers(false))
            .header(CONTENT_TYPE, mime)
            .body(bytes)
            .send()
            .await
            .map_err(|e| format!("POST /audio/transcriptions failed: {e}"))?;
        let val: Value = Self::decode_json(res).await?;
        Ok(val
            .get("text")
            .and_then(Value::as_str)
            .unwrap_or_default()
            .trim()
            .to_string())
    }

    // ========================================================================
    // Knowledge Bases (/v1/knowledge)
    // ========================================================================

    pub async fn list_knowledge_bases(&self) -> Result<Vec<TideKnowledgeBase>, String> {
        #[derive(serde::Deserialize)]
        struct Resp {
            #[serde(default)]
            data: Vec<TideKnowledgeBase>,
        }
        let res = self
            .http
            .get(format!("{}/knowledge", self.base_url))
            .headers(self.admin_or_auth_headers())
            .send()
            .await
            .map_err(|e| format!("GET /knowledge failed: {e}"))?;
        if matches!(res.status().as_u16(), 403 | 404) {
            return Ok(Vec::new());
        }
        let body: Resp = Self::decode_json(res).await?;
        Ok(body.data)
    }

    pub async fn list_kb_documents(&self, kb: &str) -> Result<Vec<TideKnowledgeDocument>, String> {
        #[derive(serde::Deserialize)]
        struct Resp {
            #[serde(default)]
            data: Vec<TideKnowledgeDocument>,
        }
        let res = self
            .http
            .get(format!(
                "{}/knowledge/{}/documents",
                self.base_url,
                url_encode(kb)
            ))
            .headers(self.auth_headers(false))
            .send()
            .await
            .map_err(|e| format!("GET /knowledge/{kb}/documents failed: {e}"))?;
        let body: Resp = Self::decode_json(res).await?;
        Ok(body.data)
    }

    pub async fn ingest_kb_document(
        &self,
        kb: &str,
        name: &str,
        text_or_url: &str,
        is_url: bool,
    ) -> Result<TideKnowledgeDocument, String> {
        let payload = if is_url {
            json!({ "name": name, "url": text_or_url })
        } else {
            json!({ "name": name, "content": text_or_url })
        };
        let res = self
            .http
            .post(format!(
                "{}/knowledge/{}/documents",
                self.base_url,
                url_encode(kb)
            ))
            .headers(self.auth_headers(false))
            .header(CONTENT_TYPE, "application/json")
            .json(&payload)
            .send()
            .await
            .map_err(|e| format!("POST /knowledge/{kb}/documents failed: {e}"))?;
        Self::decode_json(res).await
    }

    pub async fn search_kb(
        &self,
        kb: &str,
        query: &str,
        limit: usize,
    ) -> Result<Vec<TideKnowledgeHit>, String> {
        #[derive(serde::Deserialize)]
        struct Resp {
            #[serde(default)]
            data: Vec<TideKnowledgeHit>,
            #[serde(default)]
            hits: Vec<TideKnowledgeHit>,
        }
        let res = self
            .http
            .post(format!(
                "{}/knowledge/{}/search",
                self.base_url,
                url_encode(kb)
            ))
            .headers(self.auth_headers(false))
            .header(CONTENT_TYPE, "application/json")
            .json(&json!({ "query": query, "limit": limit }))
            .send()
            .await
            .map_err(|e| format!("POST /knowledge/{kb}/search failed: {e}"))?;
        let body: Resp = Self::decode_json(res).await?;
        Ok(if !body.data.is_empty() {
            body.data
        } else {
            body.hits
        })
    }

    pub async fn delete_kb_document(&self, kb: &str, doc_id: &str) -> Result<(), String> {
        let res = self
            .http
            .delete(format!(
                "{}/knowledge/{}/documents/{}",
                self.base_url,
                url_encode(kb),
                url_encode(doc_id)
            ))
            .headers(self.auth_headers(false))
            .send()
            .await
            .map_err(|e| format!("DELETE /knowledge/{kb}/documents/{doc_id} failed: {e}"))?;
        Self::check_empty(res).await
    }

    // ========================================================================
    // Local Daemon Lifecycle, Apps, Secrets & Managed MCP (/api/*)
    // ========================================================================

    pub async fn ping_daemon(&self) -> Result<(), String> {
        let res = self
            .http
            .get(format!("{}/health", self.daemon_root_url))
            .timeout(Duration::from_secs(3))
            .send()
            .await
            .map_err(|e| format!("Daemon unreachable at {}: {e}", self.daemon_root_url))?;
        if res.status().is_success() || res.status().as_u16() == 401 {
            Ok(())
        } else {
            Err(format!(
                "Daemon health returned HTTP {}",
                res.status().as_u16()
            ))
        }
    }

    pub async fn daemon_stats(&self) -> Result<Value, String> {
        let res = self
            .http
            .get(format!("{}/api/daemon/stats", self.daemon_root_url))
            .headers(self.daemon_api_headers())
            .send()
            .await
            .map_err(|e| format!("GET /api/daemon/stats failed: {e}"))?;
        Self::decode_json(res).await
    }

    pub async fn list_daemon_apps(
        &self,
        include_disabled: bool,
    ) -> Result<Vec<TideDaemonAppRecord>, String> {
        #[derive(serde::Deserialize)]
        struct Resp {
            #[serde(default)]
            apps: Vec<TideDaemonAppRecord>,
            #[serde(default)]
            data: Vec<TideDaemonAppRecord>,
        }
        let suffix = if include_disabled {
            "?include_disabled=true"
        } else {
            ""
        };
        let res = self
            .http
            .get(format!("{}/api/apps{suffix}", self.daemon_root_url))
            .headers(self.daemon_api_headers())
            .send()
            .await
            .map_err(|e| format!("GET /api/apps failed: {e}"))?;
        let body: Resp = Self::decode_json(res).await?;
        Ok(if !body.apps.is_empty() {
            body.apps
        } else {
            body.data
        })
    }

    pub async fn get_daemon_app(&self, app_id: &str) -> Result<TideDaemonAppRecord, String> {
        let res = self
            .http
            .get(format!(
                "{}/api/apps/{}",
                self.daemon_root_url,
                url_encode(app_id)
            ))
            .headers(self.daemon_api_headers())
            .send()
            .await
            .map_err(|e| format!("GET /api/apps/{app_id} failed: {e}"))?;
        Self::decode_json(res).await
    }

    pub async fn install_daemon_app(&self, source: &str) -> Result<TideDaemonAppRecord, String> {
        let res = self
            .http
            .post(format!("{}/api/apps/install", self.daemon_root_url))
            .headers(self.daemon_api_headers())
            .header(CONTENT_TYPE, "application/json")
            .json(&json!({ "source": source }))
            .send()
            .await
            .map_err(|e| format!("POST /api/apps/install failed: {e}"))?;
        Self::decode_json(res).await
    }

    pub async fn uninstall_daemon_app(&self, app_id: &str, purge: bool) -> Result<(), String> {
        let q = if purge { "?purge=true" } else { "" };
        let res = self
            .http
            .post(format!(
                "{}/api/apps/{}/uninstall{q}",
                self.daemon_root_url,
                url_encode(app_id)
            ))
            .headers(self.daemon_api_headers())
            .header(CONTENT_TYPE, "application/json")
            .body("{}")
            .send()
            .await
            .map_err(|e| format!("POST /api/apps/{app_id}/uninstall failed: {e}"))?;
        Self::check_empty(res).await
    }

    pub async fn set_daemon_app_enabled(&self, app_id: &str, enabled: bool) -> Result<(), String> {
        let verb = if enabled { "enable" } else { "disable" };
        let res = self
            .http
            .post(format!(
                "{}/api/apps/{}/{verb}",
                self.daemon_root_url,
                url_encode(app_id)
            ))
            .headers(self.daemon_api_headers())
            .header(CONTENT_TYPE, "application/json")
            .body("{}")
            .send()
            .await
            .map_err(|e| format!("POST /api/apps/{app_id}/{verb} failed: {e}"))?;
        Self::check_empty(res).await
    }

    pub async fn set_daemon_app_byok(&self, app_id: &str, enabled: bool) -> Result<(), String> {
        let res = self
            .http
            .put(format!(
                "{}/api/apps/{}/byok",
                self.daemon_root_url,
                url_encode(app_id)
            ))
            .headers(self.daemon_api_headers())
            .header(CONTENT_TYPE, "application/json")
            .json(&json!({ "enabled": enabled }))
            .send()
            .await
            .map_err(|e| format!("PUT /api/apps/{app_id}/byok failed: {e}"))?;
        Self::check_empty(res).await
    }

    pub async fn reload_daemon_app(&self, app_id: &str) -> Result<TideDaemonAppRecord, String> {
        let res = self
            .http
            .post(format!(
                "{}/api/apps/{}/reload",
                self.daemon_root_url,
                url_encode(app_id)
            ))
            .headers(self.daemon_api_headers())
            .header(CONTENT_TYPE, "application/json")
            .body("{}")
            .send()
            .await
            .map_err(|e| format!("POST /api/apps/{app_id}/reload failed: {e}"))?;
        Self::decode_json(res).await
    }

    pub async fn daemon_app_status(&self, app_id: &str) -> Result<Value, String> {
        let res = self
            .http
            .get(format!(
                "{}/api/apps/{}/status",
                self.daemon_root_url,
                url_encode(app_id)
            ))
            .headers(self.daemon_api_headers())
            .send()
            .await
            .map_err(|e| format!("GET /api/apps/{app_id}/status failed: {e}"))?;
        Self::decode_json(res).await
    }

    pub async fn list_app_secrets(
        &self,
        app_id: &str,
    ) -> Result<std::collections::BTreeMap<String, String>, String> {
        #[derive(serde::Deserialize)]
        struct Resp {
            #[serde(default)]
            secrets: std::collections::BTreeMap<String, String>,
        }
        let res = self
            .http
            .get(format!(
                "{}/api/apps/{}/secrets",
                self.daemon_root_url,
                url_encode(app_id)
            ))
            .headers(self.daemon_api_headers())
            .send()
            .await
            .map_err(|e| format!("GET /secrets failed: {e}"))?;
        let body: Resp = Self::decode_json(res).await?;
        Ok(body.secrets)
    }

    pub async fn get_app_secret(&self, app_id: &str, key: &str) -> Result<String, String> {
        #[derive(serde::Deserialize)]
        struct Resp {
            #[serde(default)]
            value: String,
        }
        let res = self
            .http
            .get(format!(
                "{}/api/apps/{}/secrets/{}",
                self.daemon_root_url,
                url_encode(app_id),
                url_encode(key)
            ))
            .headers(self.daemon_api_headers())
            .send()
            .await
            .map_err(|e| format!("GET /secrets/{key} failed: {e}"))?;
        let body: Resp = Self::decode_json(res).await?;
        Ok(body.value)
    }

    pub async fn set_app_secret(&self, app_id: &str, key: &str, value: &str) -> Result<(), String> {
        let res = self
            .http
            .put(format!(
                "{}/api/apps/{}/secrets/{}",
                self.daemon_root_url,
                url_encode(app_id),
                url_encode(key)
            ))
            .headers(self.daemon_api_headers())
            .header(CONTENT_TYPE, "application/json")
            .json(&json!({ "value": value }))
            .send()
            .await
            .map_err(|e| format!("PUT /secrets/{key} failed: {e}"))?;
        Self::check_empty(res).await
    }

    pub async fn delete_app_secret(&self, app_id: &str, key: &str) -> Result<(), String> {
        let res = self
            .http
            .delete(format!(
                "{}/api/apps/{}/secrets/{}",
                self.daemon_root_url,
                url_encode(app_id),
                url_encode(key)
            ))
            .headers(self.daemon_api_headers())
            .send()
            .await
            .map_err(|e| format!("DELETE /secrets/{key} failed: {e}"))?;
        Self::check_empty(res).await
    }

    pub async fn list_mcp_servers(&self) -> Result<Vec<TideManagedMcpServer>, String> {
        #[derive(serde::Deserialize)]
        struct Resp {
            #[serde(default)]
            servers: Vec<TideManagedMcpServer>,
            #[serde(default)]
            data: Vec<TideManagedMcpServer>,
        }
        let res = self
            .http
            .get(format!("{}/api/mcp/servers", self.daemon_root_url))
            .headers(self.mcp_broker_headers())
            .send()
            .await
            .map_err(|e| format!("GET /api/mcp/servers failed: {e}"))?;
        let body: Resp = Self::decode_json(res).await?;
        Ok(if !body.servers.is_empty() {
            body.servers
        } else {
            body.data
        })
    }

    pub async fn upsert_mcp_server(&self, spec: Value) -> Result<Value, String> {
        let server_id = spec
            .get("server_id")
            .or_else(|| spec.get("id"))
            .and_then(Value::as_str)
            .unwrap_or_default()
            .to_string();
        let res = self
            .http
            .post(format!("{}/api/mcp/servers", self.daemon_root_url))
            .headers(self.mcp_broker_headers())
            .header(CONTENT_TYPE, "application/json")
            .json(&spec)
            .send()
            .await
            .map_err(|e| format!("POST /api/mcp/servers failed: {e}"))?;
        if res.status().as_u16() == 409 && !server_id.is_empty() {
            let update_res = self
                .http
                .put(format!(
                    "{}/api/mcp/servers/{}",
                    self.daemon_root_url,
                    url_encode(&server_id)
                ))
                .headers(self.mcp_broker_headers())
                .header(CONTENT_TYPE, "application/json")
                .json(&spec)
                .send()
                .await
                .map_err(|e| format!("PUT /api/mcp/servers/{server_id} failed: {e}"))?;
            return Self::decode_json(update_res).await;
        }
        Self::decode_json(res).await
    }

    pub async fn delete_mcp_server(&self, server_id: &str) -> Result<(), String> {
        let res = self
            .http
            .delete(format!(
                "{}/api/mcp/servers/{}",
                self.daemon_root_url,
                url_encode(server_id)
            ))
            .headers(self.mcp_broker_headers())
            .send()
            .await
            .map_err(|e| format!("DELETE /api/mcp/servers/{server_id} failed: {e}"))?;
        Self::check_empty(res).await
    }

    pub async fn test_mcp_server(&self, server_id: &str) -> Result<Value, String> {
        let res = self
            .http
            .post(format!(
                "{}/api/mcp/servers/{}/test",
                self.daemon_root_url,
                url_encode(server_id)
            ))
            .headers(self.mcp_broker_headers())
            .header(CONTENT_TYPE, "application/json")
            .body("{}")
            .send()
            .await
            .map_err(|e| format!("POST /api/mcp/servers/{server_id}/test failed: {e}"))?;
        Self::decode_json(res).await
    }

    pub async fn test_mcp_server_typed(
        &self,
        server_id: &str,
    ) -> Result<TideMcpProbeResult, String> {
        let val = self.test_mcp_server(server_id).await?;
        Ok(parse_mcp_probe_value(&val))
    }

    pub async fn probe_mcp_draft(&self, draft: Value) -> Result<TideMcpProbeResult, String> {
        let res = self
            .http
            .post(format!("{}/api/mcp/probe", self.daemon_root_url))
            .headers(self.mcp_broker_headers())
            .header(CONTENT_TYPE, "application/json")
            .json(&draft)
            .send()
            .await
            .map_err(|e| format!("POST /api/mcp/probe failed: {e}"))?;
        let val: Value = Self::decode_json(res).await?;
        Ok(parse_mcp_probe_value(&val))
    }

    pub async fn fetch_agent_mcp_tools(
        &self,
        app_id: &str,
    ) -> Result<BTreeMap<String, TideMcpProbeResult>, String> {
        let res = self
            .http
            .get(format!(
                "{}/api/apps/{}/tools/catalog",
                self.daemon_root_url,
                url_encode(app_id)
            ))
            .headers(self.mcp_broker_headers())
            .send()
            .await
            .map_err(|e| format!("GET /tools/catalog failed: {e}"))?;
        if !res.status().is_success() {
            return Ok(BTreeMap::new());
        }
        let val: Value = Self::decode_json(res).await?;
        let mut out = BTreeMap::new();
        if let Some(mods) = val.get("modules").and_then(Value::as_array) {
            for m in mods {
                let Some(mid) = m.get("id").and_then(Value::as_str) else {
                    continue;
                };
                let Some(server_id) = mid.strip_prefix("mcp_") else {
                    continue;
                };
                let names: Vec<String> = m
                    .get("actions")
                    .and_then(Value::as_array)
                    .map(|arr| {
                        arr.iter()
                            .filter_map(|a| a.get("name").and_then(Value::as_str))
                            .map(str::to_string)
                            .collect()
                    })
                    .unwrap_or_default();
                if !names.is_empty() {
                    out.insert(
                        server_id.to_string(),
                        TideMcpProbeResult {
                            ok: true,
                            tool_count: names.len(),
                            tool_names: names,
                            error: None,
                        },
                    );
                }
            }
        }
        Ok(out)
    }

    pub async fn start_mcp_server_oauth(
        &self,
        server_id: &str,
    ) -> Result<(String, String, Option<String>), String> {
        let connect_url = format!(
            "{}/api/mcp/servers/{}/connect",
            self.daemon_root_url,
            url_encode(server_id)
        );
        let mut res = self
            .http
            .post(connect_url)
            .headers(self.mcp_broker_headers())
            .header(CONTENT_TYPE, "application/json")
            .body("{}")
            .send()
            .await
            .map_err(|e| format!("POST /api/mcp/servers/{server_id}/connect failed: {e}"))?;
        if res.status().as_u16() == 404 {
            res = self
                .http
                .post(format!(
                    "{}/api/mcp/servers/{}/oauth/start",
                    self.daemon_root_url,
                    url_encode(server_id)
                ))
                .headers(self.mcp_broker_headers())
                .header(CONTENT_TYPE, "application/json")
                .body("{}")
                .send()
                .await
                .map_err(|e| {
                    format!("POST /api/mcp/servers/{server_id}/oauth/start failed: {e}")
                })?;
        }
        let cookie = extract_mcp_oauth_cookie(res.headers());
        let val: Value = Self::decode_json(res).await?;
        let auth_url = val
            .get("authorize_url")
            .or_else(|| val.get("auth_url"))
            .or_else(|| val.get("url"))
            .and_then(Value::as_str)
            .filter(|s| !s.is_empty())
            .ok_or_else(|| "OAuth start did not return an authorize_url".to_string())?
            .to_string();
        let state = val
            .get("state")
            .and_then(Value::as_str)
            .unwrap_or_default()
            .to_string();
        Ok((auth_url, state, cookie))
    }
}

fn build_message_json(input: &PostMessageParams, stream: bool) -> Value {
    let mut payload = serde_json::Map::new();
    payload.insert("message".into(), Value::String(input.content.clone()));
    if stream {
        payload.insert("stream".into(), Value::Bool(true));
        payload.insert("agents".into(), Value::String("all".into()));
    }
    payload.insert(
        "client".into(),
        serde_json::to_value(TideClientInfo {
            surface: "terminal".to_string(),
            tools: input.client_tools.clone(),
        })
        .unwrap_or_else(|_| json!({ "surface": "terminal" })),
    );
    if let Some(ref mode) = input.mode.as_deref().filter(|s| !s.is_empty()) {
        payload.insert("mode".into(), Value::String((*mode).to_string()));
    }
    if let Some(ref mid) = input.mid_turn_mode.as_deref().filter(|s| !s.is_empty()) {
        payload.insert("mid_turn_mode".into(), Value::String((*mid).to_string()));
    }
    if input.supersede_approvals {
        payload.insert("supersede_approvals".into(), Value::Bool(true));
    }
    if let Some(ref cid) = input.client_message_id.as_deref().filter(|s| !s.is_empty()) {
        payload.insert(
            "client_message_id".into(),
            Value::String((*cid).to_string()),
        );
    }
    if !input.attachments.is_empty() {
        if let Ok(att_val) = serde_json::to_value(&input.attachments) {
            payload.insert("attachments".into(), att_val);
        }
    }
    let skills = extract_skills_from_message(&input.content);
    if let Some(first) = skills.first() {
        payload.insert("skill".into(), Value::String(first.clone()));
        if let Ok(focus_val) = serde_json::to_value(TideFocus { skills }) {
            payload.insert("focus".into(), focus_val);
        }
    }
    Value::Object(payload)
}

async fn consume_sse_response(
    res: reqwest::Response,
    tx: mpsc::UnboundedSender<TideSseEnvelope>,
) -> Result<(), String> {
    let status = res.status();
    if !status.is_success() {
        let bytes = res.bytes().await.unwrap_or_default();
        return Err(extract_api_error(status, &bytes));
    }
    let mut decoder = SseDecoder::new();
    let mut stream = res.bytes_stream();
    while let Some(item) = stream.next().await {
        let chunk = item.map_err(|e| format!("SSE stream read error: {e}"))?;
        for env in decoder.push_bytes(&chunk) {
            if tx.send(env).is_err() {
                return Ok(());
            }
        }
    }
    for env in decoder.finish() {
        let _ = tx.send(env);
    }
    Ok(())
}

fn extract_api_error(status: reqwest::StatusCode, bytes: &[u8]) -> String {
    if let Ok(val) = serde_json::from_slice::<Value>(bytes) {
        let err_obj = val.get("error").unwrap_or(&val);
        if let Some(msg) = err_obj
            .get("message")
            .and_then(Value::as_str)
            .or_else(|| val.get("message").and_then(Value::as_str))
        {
            let mut details = Vec::new();
            if let Some(code) = err_obj.get("code").and_then(Value::as_str) {
                if !code.is_empty() {
                    details.push(format!("code={code}"));
                }
            }
            if let Some(cands) = err_obj.get("candidates").and_then(Value::as_array) {
                let list: Vec<&str> = cands.iter().filter_map(Value::as_str).collect();
                if !list.is_empty() {
                    details.push(format!("available: {}", list.join(", ")));
                }
            }
            if details.is_empty() {
                return format!("HTTP {}: {msg}", status.as_u16());
            } else {
                return format!("HTTP {}: {msg} ({})", status.as_u16(), details.join("; "));
            }
        }
    }
    let text = String::from_utf8_lossy(bytes).trim().to_string();
    if text.is_empty() {
        format!("HTTP {}", status.as_u16())
    } else {
        format!("HTTP {}: {text}", status.as_u16())
    }
}

pub fn guess_mime_type(path: &Path) -> &'static str {
    match path
        .extension()
        .and_then(|e| e.to_str())
        .map(str::to_ascii_lowercase)
        .as_deref()
    {
        Some("png") => "image/png",
        Some("jpg" | "jpeg") => "image/jpeg",
        Some("webp") => "image/webp",
        Some("gif") => "image/gif",
        Some("svg") => "image/svg+xml",
        Some("pdf") => "application/pdf",
        Some("json") => "application/json",
        Some("md" | "markdown") => "text/markdown; charset=utf-8",
        Some(
            "rs" | "ts" | "tsx" | "js" | "jsx" | "mjs" | "go" | "py" | "toml" | "yaml" | "yml"
            | "txt" | "sh" | "css" | "html",
        ) => "text/plain; charset=utf-8",
        _ => "application/octet-stream",
    }
}

pub fn guess_audio_mime_type(path: &Path) -> &'static str {
    match path
        .extension()
        .and_then(|e| e.to_str())
        .map(str::to_ascii_lowercase)
        .as_deref()
    {
        Some("wav") => "audio/wav",
        Some("mp3") => "audio/mpeg",
        Some("ogg") => "audio/ogg",
        Some("m4a") => "audio/mp4",
        Some("flac") => "audio/flac",
        Some("webm") => "audio/webm",
        _ => "audio/webm",
    }
}

pub fn url_encode(input: &str) -> String {
    let mut out = String::with_capacity(input.len() + 8);
    for b in input.bytes() {
        match b {
            b'A'..=b'Z' | b'a'..=b'z' | b'0'..=b'9' | b'-' | b'_' | b'.' | b'~' => {
                out.push(b as char);
            }
            _ => {
                out.push_str(&format!("%{b:02X}"));
            }
        }
    }
    out
}

fn decode_eut_internal_user_id(token: &str) -> Option<String> {
    let clean = token.trim().trim_start_matches("Bearer ").trim();
    let rest = clean.strip_prefix("eut_")?;
    let body_b64 = rest.split('.').next()?;
    let bytes = crate::crypto::base64_decode(body_b64)?;
    let json: Value = serde_json::from_slice(&bytes).ok()?;
    let u = json.get("u")?.as_str()?.trim();
    if u.is_empty() {
        None
    } else if u.starts_with("eu_") {
        Some(u.to_string())
    } else {
        Some(format!("eu_{u}"))
    }
}

fn extract_mcp_oauth_cookie(headers: &HeaderMap) -> Option<String> {
    for val in headers.get_all(SET_COOKIE) {
        if let Ok(s) = val.to_str() {
            let trimmed = s.trim();
            if trimmed.starts_with("tide_mcp_oauth") {
                return Some(trimmed.to_string());
            }
        }
    }
    None
}

fn parse_mcp_probe_value(val: &Value) -> TideMcpProbeResult {
    let ok = val.get("ok").and_then(Value::as_bool).unwrap_or(false);
    let mut tool_names: Vec<String> = val
        .get("tool_names")
        .and_then(Value::as_array)
        .map(|arr| {
            arr.iter()
                .filter_map(Value::as_str)
                .map(str::to_string)
                .collect()
        })
        .unwrap_or_default();
    if tool_names.is_empty() {
        if let Some(tools) = val.get("tools").and_then(Value::as_array) {
            for t in tools {
                if let Some(n) = t.get("name").and_then(Value::as_str) {
                    tool_names.push(n.to_string());
                }
            }
        }
    }
    let tool_count = val
        .get("tool_count")
        .and_then(Value::as_u64)
        .map(|n| n as usize)
        .unwrap_or(tool_names.len());
    let error = match val.get("error") {
        Some(Value::String(s)) if !s.is_empty() => Some(s.clone()),
        Some(Value::Object(obj)) => obj
            .get("message")
            .and_then(Value::as_str)
            .filter(|s| !s.is_empty())
            .map(str::to_string),
        _ => None,
    };
    TideMcpProbeResult {
        ok,
        tool_count,
        tool_names,
        error,
    }
}

fn extract_jwt_user_id(token: &str) -> Option<String> {
    let mut parts = token.split('.');
    let _hdr = parts.next()?;
    let payload_b64 = parts.next()?;
    let decoded = crate::crypto::base64_decode(payload_b64)?;
    let parsed: Value = serde_json::from_slice(&decoded).ok()?;
    parsed
        .get("user_id")
        .or_else(|| parsed.get("sub"))
        .and_then(Value::as_str)
        .map(str::trim)
        .filter(|s| !s.is_empty())
        .map(str::to_string)
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn serializes_typed_approval_answers_and_masked_secrets_correctly() {
        let multi = ApprovalDecisionPayload::Answer {
            answer: json!(["typescript", "rust"]),
            mode: None,
        }
        .to_json(true);
        assert_eq!(multi["answer"], json!(["typescript", "rust"]));
        assert_eq!(multi["stream"], json!(true));

        let form = ApprovalDecisionPayload::Answer {
            answer: json!({"project": "nzela", "port": 8080, "tls": true}),
            mode: None,
        }
        .to_json(false);
        assert_eq!(form["answer"]["port"], json!(8080));

        let sec = ApprovalDecisionPayload::Secret {
            secret: "sk_test_123".into(),
        }
        .to_json(true);
        assert_eq!(sec["secret"], json!("sk_test_123"));
        assert!(sec.get("answer").is_none());
    }
}
