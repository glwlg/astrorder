use crate::config::{CustomTerm, SandboxConfig};
use aho_corasick::{AhoCorasick, AhoCorasickBuilder, MatchKind};
use regex::Regex;
use serde::Serialize;
use sha2::{Digest, Sha256};
use std::collections::HashMap;
use std::sync::Mutex;

#[derive(Debug, Clone, Serialize)]
pub struct HitRecord {
    pub placeholder: String,
    pub category: String,
    pub category_group: String,
    pub category_label: String,
    pub rule_name: String,
    pub value_hash: String,
    pub value_preview: String,
    pub count: usize,
}

#[derive(Debug, Clone)]
struct LiteralMeta {
    category: String,
    rule_name: String,
}

#[derive(Debug, Clone)]
struct CustomRegexRule {
    re: Regex,
    category: String,
    rule_name: String,
}

#[derive(Debug, Clone)]
struct SpanMatch {
    start: usize,
    end: usize,
    category: String,
    rule_name: String,
}

struct RegistryState {
    seq_by_key: HashMap<String, usize>,
    counters: HashMap<String, usize>,
}

pub struct RedactionEngine {
    cfg: SandboxConfig,
    ac_ci: Option<(AhoCorasick, Vec<LiteralMeta>)>,
    ac_cs: Option<(AhoCorasick, Vec<LiteralMeta>)>,
    custom_regexes: Vec<CustomRegexRule>,
    token_regexes: Vec<Regex>,
    re_phone: Regex,
    re_id_card: Regex,
    re_bank_card: Regex,
    re_email: Regex,
    re_private_ip: Regex,
    registry: Mutex<RegistryState>,
}

impl RedactionEngine {
    pub fn new(cfg: SandboxConfig) -> Self {
        let mut ci_pats = Vec::new();
        let mut ci_meta = Vec::new();
        let mut cs_pats = Vec::new();
        let mut cs_meta = Vec::new();
        let mut custom_regexes = Vec::new();

        for term in &cfg.custom_terms {
            if !term.enabled {
                continue;
            }
            let pat = term.pattern.trim();
            if pat.is_empty() {
                continue;
            }
            let rule_name = if term.label.trim().is_empty() {
                category_meta(&term.category).1.to_string()
            } else {
                term.label.trim().to_string()
            };
            if term.is_regex {
                let expr = if !term.case_sensitive && !pat.starts_with("(?i)") {
                    format!("(?i){}", pat)
                } else {
                    pat.to_string()
                };
                if let Ok(re) = Regex::new(&expr) {
                    custom_regexes.push(CustomRegexRule {
                        re,
                        category: normalize_category(&term.category),
                        rule_name,
                    });
                }
            } else if term.case_sensitive {
                cs_pats.push(pat.to_string());
                cs_meta.push(LiteralMeta {
                    category: normalize_category(&term.category),
                    rule_name,
                });
            } else {
                ci_pats.push(pat.to_string());
                ci_meta.push(LiteralMeta {
                    category: normalize_category(&term.category),
                    rule_name,
                });
            }
        }

        let ac_ci = if ci_pats.is_empty() {
            None
        } else {
            AhoCorasickBuilder::new()
                .ascii_case_insensitive(true)
                .match_kind(MatchKind::LeftmostLongest)
                .build(&ci_pats)
                .ok()
                .map(|ac| (ac, ci_meta))
        };

        let ac_cs = if cs_pats.is_empty() {
            None
        } else {
            AhoCorasickBuilder::new()
                .match_kind(MatchKind::LeftmostLongest)
                .build(&cs_pats)
                .ok()
                .map(|ac| (ac, cs_meta))
        };

        let token_regexes = vec![
            Regex::new(r"(?s)-----BEGIN [A-Z0-9 ]*PRIVATE KEY-----.*?-----END [A-Z0-9 ]*PRIVATE KEY-----").unwrap(),
            Regex::new(r"\b(?:sk-ant-[A-Za-z0-9_-]{16,}|sk-proj-[A-Za-z0-9_-]{16,}|sk-[A-Za-z0-9_-]{20,})\b").unwrap(),
            Regex::new(r"\b(?:gh[pousr]_[A-Za-z0-9]{20,}|github_pat_[A-Za-z0-9_]{20,})\b").unwrap(),
            Regex::new(r"\bAKIA[0-9A-Z]{16}\b").unwrap(),
            Regex::new(r"\b(?:xox[baprs]-[A-Za-z0-9-]{16,}|AIza[0-9A-Za-z_-]{30,})\b").unwrap(),
            Regex::new(r"\beyJ[A-Za-z0-9_-]{12,}\.eyJ[A-Za-z0-9_-]{12,}\.[A-Za-z0-9_-]{12,}\b").unwrap(),
            Regex::new(r"(?i)\bBearer\s+[A-Za-z0-9._~+/=-]{20,}\b").unwrap(),
            Regex::new(r"://[^\s:/@]{1,64}:[^\s/@]{4,64}@").unwrap(),
        ];

        Self {
            cfg,
            ac_ci,
            ac_cs,
            custom_regexes,
            token_regexes,
            re_phone: Regex::new(r"1[3-9]\d(?:[-\s]?\d{4}){2}").unwrap(),
            re_id_card: Regex::new(
                r"[1-9]\d{5}(?:19|20)\d{2}(?:0[1-9]|1[0-2])(?:0[1-9]|[12]\d|3[01])\d{3}[\dXx]",
            )
            .unwrap(),
            re_bank_card: Regex::new(r"[3456]\d{3}(?:[-\s]?\d{4}){3}(?:[-\s]?\d{1,3})?").unwrap(),
            re_email: Regex::new(r"[A-Za-z0-9._%+\-]+@[A-Za-z0-9.\-]+\.[A-Za-z]{2,12}").unwrap(),
            re_private_ip: Regex::new(
                r"\b(?:10\.(?:\d{1,3}\.){2}\d{1,3}|192\.168\.\d{1,3}\.\d{1,3}|172\.(?:1[6-9]|2\d|3[0-1])\.\d{1,3}\.\d{1,3})\b",
            )
            .unwrap(),
            registry: Mutex::new(RegistryState {
                seq_by_key: HashMap::new(),
                counters: HashMap::new(),
            }),
        }
    }

    pub fn config(&self) -> &SandboxConfig {
        &self.cfg
    }

    /// Scans `text` and returns `(redacted_text, hit_records)`.
    /// Fast path: if nothing matches, returns a clone/empty hits with minimal allocations.
    pub fn redact_text(&self, text: &str) -> (String, Vec<HitRecord>) {
        if !self.cfg.enabled || text.len() < 2 {
            return (text.to_string(), Vec::new());
        }

        let spans = self.find_spans(text);
        if spans.is_empty() {
            return (text.to_string(), Vec::new());
        }

        let mut out = String::with_capacity(text.len() + 32);
        let mut hits_map: HashMap<String, HitRecord> = HashMap::new();
        let mut cursor = 0usize;

        for sp in spans {
            if sp.start > cursor {
                out.push_str(&text[cursor..sp.start]);
            }
            let raw = &text[sp.start..sp.end];
            let (placeholder, hash) = self.allocate(&sp.category, raw);
            out.push_str(&placeholder);
            cursor = sp.end;

            let (group, cat_label) = category_meta(&sp.category);
            let key = format!("{}|{}", placeholder, hash);
            hits_map
                .entry(key)
                .and_modify(|e| e.count += 1)
                .or_insert_with(|| HitRecord {
                    placeholder,
                    category: sp.category.clone(),
                    category_group: group.to_string(),
                    category_label: cat_label.to_string(),
                    rule_name: sp.rule_name.clone(),
                    value_hash: hash,
                    value_preview: mask_value_preview(&sp.category, raw),
                    count: 1,
                });
        }

        if cursor < text.len() {
            out.push_str(&text[cursor..]);
        }

        let mut hits: Vec<HitRecord> = hits_map.into_values().collect();
        hits.sort_by(|a, b| b.count.cmp(&a.count).then_with(|| a.placeholder.cmp(&b.placeholder)));
        (out, hits)
    }

    fn find_spans(&self, text: &str) -> Vec<SpanMatch> {
        let mut raw_matches: Vec<SpanMatch> = Vec::new();
        let bytes = text.as_bytes();

        // 1. Fast SIMD Aho-Corasick custom company terms ("你的词")
        if let Some((ac, metas)) = &self.ac_ci {
            for m in ac.find_iter(text) {
                let meta = &metas[m.pattern().as_usize()];
                raw_matches.push(SpanMatch {
                    start: m.start(),
                    end: m.end(),
                    category: meta.category.clone(),
                    rule_name: meta.rule_name.clone(),
                });
            }
        }
        if let Some((ac, metas)) = &self.ac_cs {
            for m in ac.find_iter(text) {
                let meta = &metas[m.pattern().as_usize()];
                raw_matches.push(SpanMatch {
                    start: m.start(),
                    end: m.end(),
                    category: meta.category.clone(),
                    rule_name: meta.rule_name.clone(),
                });
            }
        }
        for cr in &self.custom_regexes {
            for m in cr.re.find_iter(text) {
                if m.start() < m.end() {
                    raw_matches.push(SpanMatch {
                        start: m.start(),
                        end: m.end(),
                        category: cr.category.clone(),
                        rule_name: cr.rule_name.clone(),
                    });
                }
            }
        }

        // 2. Built-in secrets & tokens
        if self.cfg.builtin_rules.secrets_and_tokens {
            for re in &self.token_regexes {
                for m in re.find_iter(text) {
                    raw_matches.push(SpanMatch {
                        start: m.start(),
                        end: m.end(),
                        category: "token".to_string(),
                        rule_name: "机密凭据".to_string(),
                    });
                }
            }
        }

        // 3. Built-in PII rules (strict numeric boundary & checksum verification)
        if self.cfg.builtin_rules.id_card {
            for m in self.re_id_card.find_iter(text) {
                if has_adjacent_digit(bytes, m.start(), m.end()) {
                    continue;
                }
                if is_valid_cn_id_card(m.as_str()) {
                    raw_matches.push(SpanMatch {
                        start: m.start(),
                        end: m.end(),
                        category: "id_card".to_string(),
                        rule_name: "身份证号".to_string(),
                    });
                }
            }
        }
        if self.cfg.builtin_rules.bank_card {
            for m in self.re_bank_card.find_iter(text) {
                if has_adjacent_digit(bytes, m.start(), m.end()) {
                    continue;
                }
                if is_valid_luhn_card(m.as_str()) {
                    raw_matches.push(SpanMatch {
                        start: m.start(),
                        end: m.end(),
                        category: "bank_card".to_string(),
                        rule_name: "银行卡号".to_string(),
                    });
                }
            }
        }
        if self.cfg.builtin_rules.phone {
            for m in self.re_phone.find_iter(text) {
                if has_adjacent_digit(bytes, m.start(), m.end()) {
                    continue;
                }
                raw_matches.push(SpanMatch {
                    start: m.start(),
                    end: m.end(),
                    category: "phone".to_string(),
                    rule_name: "手机号".to_string(),
                });
            }
        }
        if self.cfg.builtin_rules.email && text.contains('@') {
            for m in self.re_email.find_iter(text) {
                raw_matches.push(SpanMatch {
                    start: m.start(),
                    end: m.end(),
                    category: "email".to_string(),
                    rule_name: "邮箱".to_string(),
                });
            }
        }
        if self.cfg.builtin_rules.private_ip {
            for m in self.re_private_ip.find_iter(text) {
                raw_matches.push(SpanMatch {
                    start: m.start(),
                    end: m.end(),
                    category: "private_ip".to_string(),
                    rule_name: "内网IP".to_string(),
                });
            }
        }

        if raw_matches.len() <= 1 {
            return raw_matches;
        }

        raw_matches.sort_by(|a, b| {
            a.start
                .cmp(&b.start)
                .then_with(|| (b.end - b.start).cmp(&(a.end - a.start)))
        });

        let mut resolved = Vec::with_capacity(raw_matches.len());
        let mut last_end = 0usize;
        for m in raw_matches {
            if m.start < last_end {
                continue;
            }
            last_end = m.end;
            resolved.push(m);
        }
        resolved
    }

    fn allocate(&self, category: &str, raw_value: &str) -> (String, String) {
        let norm = if matches!(category, "token" | "vault" | "password") {
            raw_value.trim().to_string()
        } else {
            raw_value.trim().to_lowercase()
        };
        let mut hasher = Sha256::new();
        hasher.update(category.as_bytes());
        hasher.update([0u8]);
        hasher.update(norm.as_bytes());
        let digest = hasher.finalize();
        let hash = hex_prefix_8(&digest);

        let tag = placeholder_tag(category);
        let lookup_key = format!("{}:{}", tag, hash);

        let seq_num = {
            let mut st = self.registry.lock().unwrap();
            if let Some(&existing) = st.seq_by_key.get(&lookup_key) {
                existing
            } else {
                let next = st.counters.entry(tag.to_string()).or_insert(0);
                *next += 1;
                let n = *next;
                st.seq_by_key.insert(lookup_key, n);
                n
            }
        };

        if self.cfg.render_mode.eq_ignore_ascii_case("label") {
            return (format!("[REDACTED:{}#{}]", tag, seq_num), hash);
        }
        (generate_in_place_replacement(category, raw_value, seq_num), hash)
    }
}

/// Exact-character-count in-place replacement mirroring Astrorder's Go engine 1:1.
pub fn generate_in_place_replacement(category: &str, raw_value: &str, seq_num: usize) -> String {
    let seq = seq_num.max(1);
    match category.trim().to_ascii_lowercase().as_str() {
        "phone" => replace_phone_preserve_format(raw_value, seq),
        "id_card" => format!("11000019000101{:04}", seq % 10000),
        "bank_card" => replace_bank_card_preserve_format(raw_value, seq),
        "email" => replace_email_preserve_len(raw_value, seq),
        "private_ip" => replace_private_ip_preserve_len(raw_value, seq),
        "token" | "vault" => replace_token_preserve_len(raw_value, seq),
        "password" => "•".repeat(raw_value.chars().count().clamp(6, 16)),
        _ => replace_mixed_segments(raw_value, seq),
    }
}

fn replace_chinese_len(n: usize) -> String {
    match n {
        0 => String::new(),
        1 => "敏".to_string(),
        2 => "脱敏".to_string(),
        3 => "脱敏词".to_string(),
        4 => "脱敏脱敏".to_string(),
        _ => {
            let mut s = "脱敏".repeat(n / 2);
            if n % 2 == 1 {
                s.push('词');
            }
            s
        }
    }
}

fn english_word_for_len(n: usize) -> Option<&'static str> {
    match n {
        1 => Some("x"),
        2 => Some("rx"),
        3 => Some("red"),
        4 => Some("mask"),
        5 => Some("masks"),
        6 => Some("masked"),
        7 => Some("masking"),
        8 => Some("redacted"),
        9 => Some("redacting"),
        10 => Some("maskedword"),
        11 => Some("maskedvalue"),
        12 => Some("redactedword"),
        13 => Some("redactedvalue"),
        14 => Some("redactedstring"),
        _ => None,
    }
}

fn apply_english_case(word: &str, style: u8) -> String {
    match style {
        2 => word.to_ascii_uppercase(),
        1 => {
            let mut chars = word.chars();
            match chars.next() {
                None => String::new(),
                Some(first) => first.to_ascii_uppercase().to_string() + chars.as_str(),
            }
        }
        _ => word.to_string(),
    }
}

fn replace_english_len(n: usize, style: u8) -> String {
    if n == 0 {
        return String::new();
    }
    if let Some(w) = english_word_for_len(n) {
        return apply_english_case(w, style);
    }
    let mut out = String::with_capacity(n);
    let mut rem = n;
    while rem > 14 {
        out.push_str("redacted");
        rem -= 8;
    }
    if rem > 0 {
        if let Some(w) = english_word_for_len(rem) {
            out.push_str(w);
        } else {
            out.push_str(&"x".repeat(rem));
        }
    }
    apply_english_case(&out, style)
}

fn replace_digits_len(n: usize, seq_num: usize) -> String {
    if n == 0 {
        return String::new();
    }
    if n == 1 {
        let d = char::from(b'0' + (((seq_num - 1) % 9 + 1) as u8));
        return d.to_string();
    }
    let tail = seq_num.to_string();
    if tail.len() >= n {
        tail[tail.len() - n..].to_string()
    } else {
        format!("{}{}", "0".repeat(n - tail.len()), tail)
    }
}

fn is_cjk(c: char) -> bool {
    matches!(c as u32,
        0x4E00..=0x9FFF | 0x3400..=0x4DBF | 0xF900..=0xFAFF | 0x20000..=0x2A6DF
    )
}

fn replace_mixed_segments(raw: &str, seq_num: usize) -> String {
    let chars: Vec<char> = raw.chars().collect();
    if chars.is_empty() {
        return "脱敏词".to_string();
    }
    let classify = |c: char| -> u8 {
        if is_cjk(c) {
            1
        } else if c.is_ascii_alphabetic() {
            2
        } else if c.is_ascii_digit() {
            3
        } else {
            0
        }
    };

    let mut out = String::with_capacity(raw.len());
    let mut i = 0;
    while i < chars.len() {
        let kind = classify(chars[i]);
        let mut j = i + 1;
        while j < chars.len() && classify(chars[j]) == kind {
            j += 1;
        }
        let seg = &chars[i..j];
        match kind {
            1 => out.push_str(&replace_chinese_len(seg.len())),
            2 => {
                let all_upper = seg.len() > 1 && seg.iter().all(|c| c.is_ascii_uppercase());
                let first_upper = seg[0].is_ascii_uppercase();
                let style = if all_upper {
                    2
                } else if first_upper {
                    1
                } else {
                    0
                };
                out.push_str(&replace_english_len(seg.len(), style));
            }
            3 => out.push_str(&replace_digits_len(seg.len(), seq_num)),
            _ => {
                for &c in seg {
                    out.push(c);
                }
            }
        }
        i = j;
    }
    out
}

fn replace_phone_preserve_format(raw: &str, seq_num: usize) -> String {
    let synth = if (1..=9).contains(&seq_num) {
        let d = char::from(b'0' + (seq_num as u8));
        format!("1300000{}{}{}{}", d, d, d, d)
    } else {
        format!("1300000{:04}", seq_num % 10000)
    };
    inject_digits_preserve_format(raw, &synth)
}

fn replace_bank_card_preserve_format(raw: &str, seq_num: usize) -> String {
    let digit_count = raw.chars().filter(|c| c.is_ascii_digit()).count().max(8);
    let suffix = format!("{:04}", seq_num % 10000);
    let prefix = "6200";
    let synth = if digit_count <= prefix.len() + suffix.len() {
        "0".repeat(digit_count)
    } else {
        format!(
            "{}{}{}",
            prefix,
            "0".repeat(digit_count - prefix.len() - suffix.len()),
            suffix
        )
    };
    inject_digits_preserve_format(raw, &synth)
}

fn inject_digits_preserve_format(raw: &str, synth_digits: &str) -> String {
    if raw.is_empty() {
        return synth_digits.to_string();
    }
    let digits = synth_digits.as_bytes();
    let mut di = 0usize;
    let mut out = String::with_capacity(raw.len());
    for c in raw.chars() {
        if c.is_ascii_digit() {
            if di < digits.len() {
                out.push(digits[di] as char);
                di += 1;
            } else {
                out.push('0');
            }
        } else {
            out.push(c);
        }
    }
    if di == 0 {
        synth_digits.to_string()
    } else {
        out
    }
}

fn replace_email_preserve_len(raw: &str, seq_num: usize) -> String {
    let Some((local, domain)) = raw.split_once('@') else {
        return replace_mixed_segments(raw, seq_num);
    };
    let local_len = local.chars().count();
    let new_local = if local_len == 0 {
        "mask".to_string()
    } else {
        replace_english_len(local_len, 0)
    };
    let mut dom_parts: Vec<String> = domain.split('.').map(String::from).collect();
    if dom_parts.len() >= 2 {
        let last_idx = dom_parts.len() - 1;
        for part in &mut dom_parts[..last_idx] {
            *part = replace_english_len(part.chars().count(), 0);
        }
        let tld = dom_parts[last_idx].to_ascii_lowercase();
        dom_parts[last_idx] = match tld.as_str() {
            "com" | "cn" | "net" | "org" | "io" | "dev" | "gov" | "edu" => tld,
            _ => replace_english_len(tld.chars().count(), 0),
        };
        format!("{}@{}", new_local, dom_parts.join("."))
    } else {
        format!(
            "{}@{}",
            new_local,
            replace_english_len(domain.chars().count(), 0)
        )
    }
}

fn replace_private_ip_preserve_len(raw: &str, seq_num: usize) -> String {
    let parts: Vec<&str> = raw.split('.').collect();
    if parts.len() != 4 {
        return replace_mixed_segments(raw, seq_num);
    }
    let mut out = Vec::with_capacity(4);
    for (i, p) in parts.iter().enumerate() {
        let n = p.len();
        let seg = match i {
            0 => {
                if n == 2 {
                    "10".to_string()
                } else if n == 3 {
                    "192".to_string()
                } else {
                    replace_digits_len(n, 1)
                }
            }
            3 => replace_digits_len(n, seq_num),
            _ => "0".repeat(n),
        };
        out.push(seg);
    }
    out.join(".")
}

fn replace_token_preserve_len(raw: &str, seq_num: usize) -> String {
    if raw.contains("PRIVATE KEY-----") {
        return "-----REDACTED PRIVATE KEY-----".to_string();
    }
    let n = raw.chars().count();
    if n == 0 {
        return "REDACTED".to_string();
    }
    let prefix = "REDACTED_KEY_";
    if n >= prefix.len() + 1 {
        let tail = seq_num.to_string();
        let rem = n - prefix.len();
        if tail.len() >= rem {
            format!("{}{}", prefix, &tail[tail.len() - rem..])
        } else {
            format!("{}{}{}", prefix, "0".repeat(rem - tail.len()), tail)
        }
    } else {
        replace_english_len(n, 2)
    }
}

fn has_adjacent_digit(bytes: &[u8], start: usize, end: usize) -> bool {
    (start > 0 && bytes[start - 1].is_ascii_digit())
        || (end < bytes.len() && bytes[end].is_ascii_digit())
}

fn is_valid_cn_id_card(s: &str) -> bool {
    let b = s.as_bytes();
    if b.len() != 18 {
        return false;
    }
    const WEIGHTS: [u32; 17] = [7, 9, 10, 5, 8, 4, 2, 1, 6, 3, 7, 9, 10, 5, 8, 4, 2];
    const CHECK: &[u8; 11] = b"10X98765432";
    let mut sum = 0u32;
    for i in 0..17 {
        if !b[i].is_ascii_digit() {
            return false;
        }
        sum += (b[i] - b'0') as u32 * WEIGHTS[i];
    }
    b[17].to_ascii_uppercase() == CHECK[(sum % 11) as usize]
}

fn is_valid_luhn_card(s: &str) -> bool {
    let digits: Vec<u32> = s
        .bytes()
        .filter(|b| b.is_ascii_digit())
        .map(|b| (b - b'0') as u32)
        .collect();
    if !(16..=19).contains(&digits.len()) {
        return false;
    }
    let mut sum = 0u32;
    let mut alt = false;
    for &d in digits.iter().rev() {
        let mut v = d;
        if alt {
            v *= 2;
            if v > 9 {
                v -= 9;
            }
        }
        sum += v;
        alt = !alt;
    }
    sum % 10 == 0
}

fn normalize_category(cat: &str) -> String {
    match cat.trim().to_ascii_lowercase().as_str() {
        "company" | "project" | "person" | "domain" | "custom" => {
            cat.trim().to_ascii_lowercase()
        }
        _ => "company".to_string(),
    }
}

fn placeholder_tag(category: &str) -> &'static str {
    match category {
        "company" => "CORP",
        "project" => "PROJ",
        "person" => "PERSON",
        "domain" => "DOMAIN",
        "custom" => "WORD",
        "password" => "PASSWORD",
        "vault" => "SECRET",
        "token" => "TOKEN",
        "phone" => "PHONE",
        "id_card" => "IDCARD",
        "bank_card" => "BANK",
        "email" => "EMAIL",
        "private_ip" => "IP",
        _ => "SENSITIVE",
    }
}

pub fn category_meta(category: &str) -> (&'static str, &'static str) {
    match category {
        "company" => ("custom", "公司数据"),
        "project" => ("custom", "项目信息"),
        "person" => ("custom", "人员姓名"),
        "domain" => ("custom", "内部域名"),
        "custom" => ("custom", "你的词"),
        "password" => ("secret", "密码"),
        "vault" => ("secret", "密钥库"),
        "token" => ("secret", "机密凭据"),
        "phone" => ("pii", "手机号"),
        "id_card" => ("pii", "身份证"),
        "bank_card" => ("pii", "银行卡"),
        "email" => ("pii", "邮箱"),
        "private_ip" => ("pii", "内网IP"),
        _ => ("custom", "敏感内容"),
    }
}

fn mask_value_preview(category: &str, raw: &str) -> String {
    let s = raw.trim();
    if s.is_empty() {
        return "••••".to_string();
    }
    match category {
        "phone" => {
            let d: String = s.chars().filter(|c| c.is_ascii_digit()).collect();
            if d.len() == 11 {
                format!("{}****{}", &d[..3], &d[7..])
            } else {
                "1** **** ****".to_string()
            }
        }
        "email" => {
            if let Some((local, _)) = s.split_once('@') {
                let first: String = local.chars().take(1).collect();
                format!("{}***@***", first)
            } else {
                "***@***".to_string()
            }
        }
        "token" | "vault" => {
            let chars: Vec<char> = s.chars().collect();
            if chars.len() <= 6 {
                "••••••".to_string()
            } else {
                let head: String = chars[..3].iter().collect();
                let tail: String = chars[chars.len() - 2..].iter().collect();
                format!("{}••••{}", head, tail)
            }
        }
        _ => {
            let chars: Vec<char> = s.chars().collect();
            match chars.len() {
                0 | 1 => "*".to_string(),
                2 => format!("{}*", chars[0]),
                3..=5 => format!(
                    "{}{}{}",
                    chars[0],
                    "*".repeat(chars.len() - 2),
                    chars[chars.len() - 1]
                ),
                _ => {
                    let head: String = chars[..2].iter().collect();
                    format!("{}***{}", head, chars[chars.len() - 1])
                }
            }
        }
    }
}

fn hex_prefix_8(bytes: &[u8]) -> String {
    let mut s = String::with_capacity(16);
    for &b in bytes.iter().take(8) {
        s.push_str(&format!("{:02x}", b));
    }
    s
}

/// Helper for tests & CLI overrides.
pub fn term(pattern: &str, category: &str) -> CustomTerm {
    CustomTerm {
        id: String::new(),
        pattern: pattern.to_string(),
        category: category.to_string(),
        label: String::new(),
        is_regex: false,
        case_sensitive: false,
        enabled: true,
        note: String::new(),
    }
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn exact_length_replacements_match_go_engine() {
        let cases = [
            ("person", "郭路伟", 1, "脱敏词"),
            ("company", "星辰科技", 1, "脱敏脱敏"),
            ("company", "星辰科技团", 1, "脱敏脱敏词"),
            (
                "company",
                "江苏太湖云计算信息技术股份有限公司",
                1,
                "脱敏脱敏脱敏脱敏脱敏脱敏脱敏脱敏词",
            ),
            ("phone", "13812345678", 1, "13000001111"),
            ("phone", "13987654321", 2, "13000002222"),
            ("phone", "138-1234-5678", 1, "130-0000-1111"),
            ("project", "Project-Apollo", 1, "Masking-Masked"),
            ("company", "ACME", 1, "MASK"),
            ("company", "Google", 1, "Masked"),
            ("email", "alice@acme.com", 1, "masks@mask.com"),
            ("email", "dev@corp.cn", 1, "red@mask.cn"),
            ("private_ip", "192.168.10.25", 1, "192.000.00.01"),
            ("custom", "星辰Cloud", 1, "脱敏Masks"),
            ("bank_card", "6222 0212 3456 7890", 1, "6200 0000 0000 0001"),
            ("id_card", "11010519491231002X", 1, "110000190001010001"),
        ];
        for (cat, inp, seq, want) in cases {
            let got = generate_in_place_replacement(cat, inp, seq);
            assert_eq!(got, want, "category={} input={}", cat, inp);
            assert_eq!(got.chars().count(), inp.chars().count());
        }
    }

    #[test]
    fn redact_text_end_to_end() {
        let mut cfg = SandboxConfig::default();
        cfg.custom_terms = vec![
            term("郭路伟", "person"),
            term("星辰科技", "company"),
            term("Project-Apollo", "project"),
        ];
        let eng = RedactionEngine::new(cfg);
        let input = "负责人：郭路伟，公司：星辰科技，项目 Project-Apollo，手机 13812345678 / 13987654321，邮箱 alice@acme.com，非法身份证 110105194912310020，真实身份证 11010519491231002X";
        let (out, hits) = eng.redact_text(input);
        assert_eq!(
            out,
            "负责人：脱敏词，公司：脱敏脱敏，项目 Masking-Masked，手机 13000001111 / 13000002222，邮箱 masks@mask.com，非法身份证 110105194912310020，真实身份证 110000190001010001"
        );
        assert_eq!(hits.len(), 7);
    }
}
