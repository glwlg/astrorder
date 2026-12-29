use serde::{Deserialize, Serialize};
use std::collections::HashSet;
use std::fs;
use std::path::Path;

#[derive(Debug, Clone, Serialize, Deserialize)]
pub struct BuiltinRules {
    #[serde(default = "default_true")]
    pub password_inputs: bool,
    #[serde(default = "default_true")]
    pub secrets_and_tokens: bool,
    #[serde(default = "default_true")]
    pub vault_secrets: bool,
    #[serde(default = "default_true")]
    pub phone: bool,
    #[serde(default = "default_true")]
    pub id_card: bool,
    #[serde(default = "default_true")]
    pub bank_card: bool,
    #[serde(default = "default_true")]
    pub email: bool,
    #[serde(default)]
    pub private_ip: bool,
}

impl Default for BuiltinRules {
    fn default() -> Self {
        Self {
            password_inputs: true,
            secrets_and_tokens: true,
            vault_secrets: true,
            phone: true,
            id_card: true,
            bank_card: true,
            email: true,
            private_ip: false,
        }
    }
}

#[derive(Debug, Clone, Serialize, Deserialize)]
pub struct CustomTerm {
    #[serde(default)]
    pub id: String,
    pub pattern: String,
    #[serde(default = "default_company_cat")]
    pub category: String, // company | project | person | domain | custom
    #[serde(default)]
    pub label: String,
    #[serde(default)]
    pub is_regex: bool,
    #[serde(default)]
    pub case_sensitive: bool,
    #[serde(default = "default_true")]
    pub enabled: bool,
    #[serde(default)]
    pub note: String,
}

/// Shared schema compatible with Astrorder's `browser:redaction_config` JSON,
/// extended with optional file-sandbox policy fields.
#[derive(Debug, Clone, Serialize, Deserialize)]
pub struct SandboxConfig {
    #[serde(default = "default_true")]
    pub enabled: bool,
    #[serde(default = "default_render_mode")]
    pub render_mode: String, // "inline" (default) | "label"
    #[serde(default)]
    pub builtin_rules: BuiltinRules,
    #[serde(default)]
    pub custom_terms: Vec<CustomTerm>,
    #[serde(default = "default_extensions")]
    pub extensions: Vec<String>,
    #[serde(default = "default_max_file_bytes")]
    pub max_file_bytes: u64,
    #[serde(default = "default_true")]
    pub readonly_redacted: bool,
    #[serde(default = "default_true")]
    pub redact_filenames: bool,
    #[serde(default = "default_skip_dirs")]
    pub skip_dirs: Vec<String>,
}

fn default_true() -> bool {
    true
}

fn default_company_cat() -> String {
    "company".to_string()
}

fn default_render_mode() -> String {
    "inline".to_string()
}

pub fn default_extensions() -> Vec<String> {
    vec![
        "txt", "md", "markdown", "csv", "tsv", "log", "docx", "xlsx", "pptx",
    ]
    .into_iter()
    .map(String::from)
    .collect()
}

pub fn default_skip_dirs() -> Vec<String> {
    vec![
        ".git",
        "node_modules",
        "target",
        ".venv",
        "__pycache__",
        ".next",
        "dist",
        "build",
    ]
    .into_iter()
    .map(String::from)
    .collect()
}

pub fn default_max_file_bytes() -> u64 {
    30 * 1024 * 1024 // 30 MiB
}

impl Default for SandboxConfig {
    fn default() -> Self {
        Self {
            enabled: true,
            render_mode: default_render_mode(),
            builtin_rules: BuiltinRules::default(),
            custom_terms: Vec::new(),
            extensions: default_extensions(),
            max_file_bytes: default_max_file_bytes(),
            readonly_redacted: true,
            redact_filenames: true,
            skip_dirs: default_skip_dirs(),
        }
    }
}

impl SandboxConfig {
    pub fn load_from_path(path: &Path) -> Result<Self, String> {
        let raw = fs::read_to_string(path)
            .map_err(|e| format!("failed to read config {}: {}", path.display(), e))?;
        let mut cfg: Self = serde_json::from_str(&raw)
            .map_err(|e| format!("failed to parse config JSON {}: {}", path.display(), e))?;
        if cfg.extensions.is_empty() {
            cfg.extensions = default_extensions();
        }
        if cfg.max_file_bytes == 0 {
            cfg.max_file_bytes = default_max_file_bytes();
        }
        if cfg.skip_dirs.is_empty() {
            cfg.skip_dirs = default_skip_dirs();
        }
        Ok(cfg)
    }

    pub fn extension_set(&self) -> HashSet<String> {
        self.extensions
            .iter()
            .map(|e| e.trim().trim_start_matches('.').to_ascii_lowercase())
            .filter(|e| !e.is_empty())
            .collect()
    }

    pub fn skip_dir_set(&self) -> HashSet<String> {
        self.skip_dirs
            .iter()
            .map(|d| d.trim().to_string())
            .filter(|d| !d.is_empty())
            .collect()
    }
}

pub fn is_office_ext(ext: &str) -> bool {
    matches!(ext, "docx" | "xlsx" | "pptx")
}
