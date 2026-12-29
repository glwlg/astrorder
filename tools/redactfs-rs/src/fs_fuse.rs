use crate::config::{is_office_ext, SandboxConfig};
use crate::office::redact_office_bytes;
use crate::redactor::{term, HitRecord, RedactionEngine};
use crate::telemetry::{TelemetryEvent, TelemetryReporter};
use fuser::{
    FileAttr, FileType, Filesystem, ReplyAttr, ReplyCreate, ReplyData, ReplyDirectory, ReplyEmpty,
    ReplyEntry, ReplyOpen, ReplyStatfs, ReplyWrite, Request, TimeOrNow,
};
use lru::LruCache;
use serde::Serialize;
use std::collections::{HashMap, HashSet};
use std::ffi::{OsStr, OsString};
use std::fs::{self, File, OpenOptions};
use std::num::NonZeroUsize;
use std::os::unix::ffi::OsStrExt;
use std::os::unix::fs::{FileExt, MetadataExt, OpenOptionsExt, PermissionsExt};
use std::path::{Component, Path, PathBuf};
use std::sync::atomic::{AtomicU64, Ordering};
use std::sync::{Arc, Mutex, RwLock};
use std::time::{Duration, Instant, SystemTime, UNIX_EPOCH};

const TTL: Duration = Duration::from_secs(1);
const CONFIG_POLL_INTERVAL: Duration = Duration::from_millis(1500);

#[derive(Debug, Clone, Serialize)]
pub struct FileRedactionRecord {
    pub rel_path: String,
    pub ext: String,
    pub hit_count: usize,
    pub duration_us: u64,
    pub hits: Vec<HitRecord>,
}

#[derive(Debug, Default, Clone, Serialize)]
pub struct SandboxStats {
    pub files_checked: u64,
    pub files_redacted: u64,
    pub passthrough_opens: u64,
    pub write_blocks: u64,
    pub total_hits: u64,
    pub records: Vec<FileRedactionRecord>,
}

#[derive(Debug, Clone, Hash, PartialEq, Eq)]
struct CacheKey {
    ino: u64,
    mtime_sec: i64,
    mtime_nsec: i64,
    orig_size: u64,
    rules_version: u64,
}

struct CachedFile {
    bytes: Arc<Vec<u8>>,
}

enum OpenHandle {
    Redacted(Arc<Vec<u8>>),
    Passthrough(File),
}

struct EngineSnapshot {
    version: u64,
    config_mtime: Option<SystemTime>,
    engine: Arc<RedactionEngine>,
    extensions: HashSet<String>,
    skip_dirs: HashSet<String>,
    max_file_bytes: u64,
    readonly_redacted: bool,
    redact_filenames: bool,
}

impl EngineSnapshot {
    fn from_config(cfg: SandboxConfig, version: u64, config_mtime: Option<SystemTime>) -> Self {
        let extensions = cfg.extension_set();
        let skip_dirs = cfg.skip_dir_set();
        let max_file_bytes = cfg.max_file_bytes;
        let readonly_redacted = cfg.readonly_redacted;
        let redact_filenames = cfg.redact_filenames;
        Self {
            version,
            config_mtime,
            engine: Arc::new(RedactionEngine::new(cfg)),
            extensions,
            skip_dirs,
            max_file_bytes,
            readonly_redacted,
            redact_filenames,
        }
    }
}

#[derive(Debug, Clone)]
struct CachedDirMap {
    rules_version: u64,
    mtime_sec: i64,
    mtime_nsec: i64,
    real_to_virtual: HashMap<OsString, OsString>,
    virtual_to_real: HashMap<OsString, OsString>,
}

pub struct RedactFsOptions {
    pub config_path: Option<PathBuf>,
    pub extra_terms: Vec<String>,
    pub max_mb_override: Option<u64>,
    pub workspace_label: String,
    pub agent_name: String,
    pub telemetry: Arc<TelemetryReporter>,
}

struct InodeTable {
    next_ino: u64,
    ino_to_rel: HashMap<u64, PathBuf>,
    rel_to_ino: HashMap<PathBuf, u64>,
}

impl InodeTable {
    fn new() -> Self {
        let mut ino_to_rel = HashMap::new();
        let mut rel_to_ino = HashMap::new();
        ino_to_rel.insert(1, PathBuf::new());
        rel_to_ino.insert(PathBuf::new(), 1);
        Self {
            next_ino: 2,
            ino_to_rel,
            rel_to_ino,
        }
    }

    fn get_path(&self, ino: u64) -> Option<PathBuf> {
        self.ino_to_rel.get(&ino).cloned()
    }

    fn get_or_insert(&mut self, rel: PathBuf) -> u64 {
        if let Some(&ino) = self.rel_to_ino.get(&rel) {
            return ino;
        }
        let ino = self.next_ino;
        self.next_ino += 1;
        self.ino_to_rel.insert(ino, rel.clone());
        self.rel_to_ino.insert(rel, ino);
        ino
    }

    fn rename_prefix(&mut self, old_rel: &Path, new_rel: &Path) {
        let mut updates = Vec::new();
        for (rel, &ino) in &self.rel_to_ino {
            if let Ok(suffix) = rel.strip_prefix(old_rel) {
                let updated = if suffix.as_os_str().is_empty() {
                    new_rel.to_path_buf()
                } else {
                    new_rel.join(suffix)
                };
                updates.push((rel.clone(), updated, ino));
            }
        }
        for (old, new_p, ino) in updates {
            self.rel_to_ino.remove(&old);
            self.ino_to_rel.insert(ino, new_p.clone());
            self.rel_to_ino.insert(new_p, ino);
        }
    }
}

pub struct RedactFs {
    source_root: PathBuf,
    config_path: Option<PathBuf>,
    extra_terms: Vec<String>,
    max_mb_override: Option<u64>,
    workspace_label: String,
    agent_name: String,
    telemetry: Arc<TelemetryReporter>,
    state: RwLock<Arc<EngineSnapshot>>,
    last_reload_check: Mutex<Instant>,
    inodes: Mutex<InodeTable>,
    dir_maps: Mutex<HashMap<u64, CachedDirMap>>,
    cache: Mutex<LruCache<CacheKey, CachedFile>>,
    handles: Mutex<HashMap<u64, OpenHandle>>,
    next_fh: AtomicU64,
    stats: Arc<Mutex<SandboxStats>>,
}

impl RedactFs {
    pub fn new(source_root: PathBuf, initial_cfg: SandboxConfig, opts: RedactFsOptions) -> Self {
        let init_mtime = opts
            .config_path
            .as_ref()
            .and_then(|p| fs::metadata(p).ok())
            .and_then(|m| m.modified().ok());
        let snap = Arc::new(EngineSnapshot::from_config(initial_cfg, 1, init_mtime));
        let ws_label = if opts.workspace_label.trim().is_empty() {
            source_root
                .file_name()
                .and_then(|s| s.to_str())
                .unwrap_or("local-docs")
                .to_string()
        } else {
            opts.workspace_label.trim().to_string()
        };
        let agent = if opts.agent_name.trim().is_empty() {
            "文档沙箱".to_string()
        } else {
            opts.agent_name.trim().to_string()
        };

        Self {
            source_root,
            config_path: opts.config_path,
            extra_terms: opts.extra_terms,
            max_mb_override: opts.max_mb_override,
            workspace_label: ws_label,
            agent_name: agent,
            telemetry: opts.telemetry,
            state: RwLock::new(snap),
            last_reload_check: Mutex::new(Instant::now()),
            inodes: Mutex::new(InodeTable::new()),
            dir_maps: Mutex::new(HashMap::new()),
            cache: Mutex::new(LruCache::new(NonZeroUsize::new(256).unwrap())),
            handles: Mutex::new(HashMap::new()),
            next_fh: AtomicU64::new(1),
            stats: Arc::new(Mutex::new(SandboxStats::default())),
        }
    }

    pub fn stats_handle(&self) -> Arc<Mutex<SandboxStats>> {
        Arc::clone(&self.stats)
    }

    fn current_snapshot(&self) -> Arc<EngineSnapshot> {
        if let Some(cfg_path) = &self.config_path {
            let should_check = {
                let mut last = self.last_reload_check.lock().unwrap();
                if last.elapsed() >= CONFIG_POLL_INTERVAL {
                    *last = Instant::now();
                    true
                } else {
                    false
                }
            };
            if should_check {
                if let Ok(meta) = fs::metadata(cfg_path) {
                    if let Ok(mtime) = meta.modified() {
                        let cur_mtime = self.state.read().unwrap().config_mtime;
                        if cur_mtime != Some(mtime) {
                            if let Ok(mut cfg) = SandboxConfig::load_from_path(cfg_path) {
                                for t in &self.extra_terms {
                                    let trimmed = t.trim();
                                    if !trimmed.is_empty() {
                                        cfg.custom_terms.push(term(trimmed, "custom"));
                                    }
                                }
                                if let Some(mb) = self.max_mb_override {
                                    if mb > 0 {
                                        cfg.max_file_bytes = mb * 1024 * 1024;
                                    }
                                }
                                let mut w = self.state.write().unwrap();
                                let next_ver = w.version + 1;
                                *w = Arc::new(EngineSnapshot::from_config(
                                    cfg,
                                    next_ver,
                                    Some(mtime),
                                ));
                                self.dir_maps.lock().unwrap().clear();
                            }
                        }
                    }
                }
            }
        }
        Arc::clone(&self.state.read().unwrap())
    }

    fn full_path(&self, rel: &Path) -> PathBuf {
        if rel.as_os_str().is_empty() {
            self.source_root.clone()
        } else {
            self.source_root.join(rel)
        }
    }

    fn is_under_skip_dir(snap: &EngineSnapshot, rel: &Path) -> bool {
        for comp in rel.components() {
            if let Component::Normal(part) = comp {
                if let Some(s) = part.to_str() {
                    if snap.skip_dirs.contains(s) {
                        return true;
                    }
                }
            }
        }
        false
    }

    fn invalidate_dir_map(&self, parent_ino: u64) {
        self.dir_maps.lock().unwrap().remove(&parent_ino);
    }

    fn get_dir_map(
        &self,
        snap: &EngineSnapshot,
        parent_ino: u64,
        parent_rel: &Path,
    ) -> Option<CachedDirMap> {
        if !snap.redact_filenames
            || !snap.engine.config().enabled
            || Self::is_under_skip_dir(snap, parent_rel)
        {
            return None;
        }
        let full_dir = self.full_path(parent_rel);
        let meta = fs::metadata(&full_dir).ok()?;
        let mtime_sec = meta.mtime();
        let mtime_nsec = meta.mtime_nsec();

        {
            let maps = self.dir_maps.lock().unwrap();
            if let Some(cached) = maps.get(&parent_ino) {
                if cached.rules_version == snap.version
                    && cached.mtime_sec == mtime_sec
                    && cached.mtime_nsec == mtime_nsec
                {
                    return Some(cached.clone());
                }
            }
        }

        let read_dir = fs::read_dir(&full_dir).ok()?;
        let mut raw_entries: Vec<(OsString, bool)> = Vec::new();
        for item in read_dir.flatten() {
            let is_dir = item.file_type().map(|t| t.is_dir()).unwrap_or(false);
            raw_entries.push((item.file_name(), is_dir));
        }
        let (real_to_virtual, virtual_to_real) = compute_dir_map(snap, &raw_entries);
        let built = CachedDirMap {
            rules_version: snap.version,
            mtime_sec,
            mtime_nsec,
            real_to_virtual,
            virtual_to_real,
        };
        self.dir_maps
            .lock()
            .unwrap()
            .insert(parent_ino, built.clone());
        Some(built)
    }

    /// Resolves a caller-supplied virtual child name inside `parent_ino` back to the host's real filename.
    /// When filename redaction is enabled, raw sensitive names that were renamed to virtual placeholders
    /// are NOT resolvable (returns `None` -> ENOENT), preventing raw-name probing.
    fn resolve_existing_child_name(
        &self,
        snap: &EngineSnapshot,
        parent_ino: u64,
        parent_rel: &Path,
        requested: &OsStr,
    ) -> Option<OsString> {
        if let Some(map) = self.get_dir_map(snap, parent_ino, parent_rel) {
            return map.virtual_to_real.get(requested).cloned();
        }
        Some(requested.to_os_string())
    }

    fn target_ext(snap: &EngineSnapshot, rel: &Path) -> Option<String> {
        if !snap.engine.config().enabled {
            return None;
        }
        if Self::is_under_skip_dir(snap, rel) {
            return None;
        }
        let ext = rel.extension()?.to_str()?.to_ascii_lowercase();
        if snap.extensions.contains(&ext) {
            Some(ext)
        } else {
            None
        }
    }

    fn should_redact(snap: &EngineSnapshot, rel: &Path, meta: &fs::Metadata) -> Option<String> {
        if !meta.is_file() || meta.len() == 0 || meta.len() > snap.max_file_bytes {
            return None;
        }
        Self::target_ext(snap, rel)
    }

    fn load_redacted(
        &self,
        snap: &EngineSnapshot,
        ino: u64,
        rel: &Path,
        ext: &str,
        meta: &fs::Metadata,
        emit_telemetry: bool,
    ) -> Result<Arc<Vec<u8>>, i32> {
        let key = CacheKey {
            ino,
            mtime_sec: meta.mtime(),
            mtime_nsec: meta.mtime_nsec(),
            orig_size: meta.len(),
            rules_version: snap.version,
        };

        {
            let mut cache = self.cache.lock().unwrap();
            if let Some(entry) = cache.get(&key) {
                return Ok(Arc::clone(&entry.bytes));
            }
        }

        let started = Instant::now();
        let full = self.full_path(rel);
        let raw = fs::read(&full).map_err(io_to_errno)?;

        let (out_bytes, hits) = redact_document_bytes(ext, &raw, &snap.engine);
        let duration_us = started.elapsed().as_micros() as u64;
        let hit_total: usize = hits.iter().map(|h| h.count).sum();
        let redacted = hit_total > 0;

        {
            let mut st = self.stats.lock().unwrap();
            st.files_checked += 1;
            if redacted {
                st.files_redacted += 1;
                st.total_hits += hit_total as u64;
                if st.records.len() < 500 {
                    st.records.push(FileRedactionRecord {
                        rel_path: rel.to_string_lossy().to_string(),
                        ext: ext.to_string(),
                        hit_count: hit_total,
                        duration_us,
                        hits: hits.clone(),
                    });
                }
            }
        }

        if emit_telemetry {
            let mut categories: HashMap<String, usize> = HashMap::new();
            for h in &hits {
                *categories.entry(h.category_label.clone()).or_insert(0) += h.count;
            }
            self.telemetry.report(TelemetryEvent {
                agent_id: "redactfs".to_string(),
                agent_name: self.agent_name.clone(),
                channel: "file.sandbox".to_string(),
                kind: if is_office_ext(ext) {
                    "office".to_string()
                } else {
                    "file".to_string()
                },
                url: format!("file://{}", full.to_string_lossy()),
                domain: self.workspace_label.clone(),
                title: rel.to_string_lossy().to_string(),
                hit_count: hit_total,
                unique_values: hits.len(),
                categories,
                items: hits,
            });
        }

        let arc_bytes = Arc::new(out_bytes);
        {
            let mut cache = self.cache.lock().unwrap();
            cache.put(
                key,
                CachedFile {
                    bytes: Arc::clone(&arc_bytes),
                },
            );
        }
        Ok(arc_bytes)
    }

    fn make_attr(&self, snap: &EngineSnapshot, ino: u64, rel: &Path, meta: &fs::Metadata) -> FileAttr {
        let mut size = meta.len();
        let mut perm = (meta.mode() & 0o7777) as u16;
        if let Some(ext) = Self::should_redact(snap, rel, meta) {
            if let Ok(buf) = self.load_redacted(snap, ino, rel, &ext, meta, false) {
                size = buf.len() as u64;
            }
            if snap.readonly_redacted {
                perm &= !0o222;
            }
        }

        let kind = match meta.mode() & libc::S_IFMT {
            libc::S_IFDIR => FileType::Directory,
            libc::S_IFLNK => FileType::Symlink,
            libc::S_IFBLK => FileType::BlockDevice,
            libc::S_IFCHR => FileType::CharDevice,
            libc::S_IFIFO => FileType::NamedPipe,
            libc::S_IFSOCK => FileType::Socket,
            _ => FileType::RegularFile,
        };

        FileAttr {
            ino,
            size,
            blocks: (size + 511) / 512,
            atime: unix_time(meta.atime(), meta.atime_nsec()),
            mtime: unix_time(meta.mtime(), meta.mtime_nsec()),
            ctime: unix_time(meta.ctime(), meta.ctime_nsec()),
            crtime: unix_time(meta.ctime(), meta.ctime_nsec()),
            kind,
            perm,
            nlink: meta.nlink() as u32,
            uid: meta.uid(),
            gid: meta.gid(),
            rdev: meta.rdev() as u32,
            blksize: meta.blksize() as u32,
            flags: 0,
        }
    }
}

/// Redacts a single target document (plain UTF-8 text or Office OpenXML archive).
pub fn redact_document_bytes(
    ext: &str,
    raw: &[u8],
    engine: &RedactionEngine,
) -> (Vec<u8>, Vec<HitRecord>) {
    let ext_low = ext.trim().trim_start_matches('.').to_ascii_lowercase();
    if is_office_ext(&ext_low) {
        match redact_office_bytes(&ext_low, raw, engine) {
            Ok((bytes, hits)) => return (bytes, hits),
            Err(_) => return (raw.to_vec(), Vec::new()),
        }
    }
    if let Ok(text) = std::str::from_utf8(raw) {
        let (out, hits) = engine.redact_text(text);
        if hits.is_empty() {
            return (raw.to_vec(), Vec::new());
        }
        return (out.into_bytes(), hits);
    }
    if raw.contains(&0) {
        return (raw.to_vec(), Vec::new());
    }
    let text = String::from_utf8_lossy(raw);
    let (out, hits) = engine.redact_text(&text);
    if hits.is_empty() {
        (raw.to_vec(), Vec::new())
    } else {
        (out.into_bytes(), hits)
    }
}

impl Filesystem for RedactFs {
    fn lookup(&mut self, _req: &Request<'_>, parent: u64, name: &OsStr, reply: ReplyEntry) {
        let snap = self.current_snapshot();
        let parent_rel = match self.inodes.lock().unwrap().get_path(parent) {
            Some(p) => p,
            None => {
                reply.error(libc::ENOENT);
                return;
            }
        };
        let real_name = match self.resolve_existing_child_name(&snap, parent, &parent_rel, name) {
            Some(rn) => rn,
            None => {
                reply.error(libc::ENOENT);
                return;
            }
        };
        let child_rel = if parent_rel.as_os_str().is_empty() {
            PathBuf::from(&real_name)
        } else {
            parent_rel.join(&real_name)
        };
        let full = self.full_path(&child_rel);
        match fs::symlink_metadata(&full) {
            Ok(meta) => {
                let ino = self.inodes.lock().unwrap().get_or_insert(child_rel.clone());
                let attr = self.make_attr(&snap, ino, &child_rel, &meta);
                reply.entry(&TTL, &attr, 0);
            }
            Err(e) => reply.error(io_to_errno(e)),
        }
    }

    fn getattr(&mut self, _req: &Request<'_>, ino: u64, _fh: Option<u64>, reply: ReplyAttr) {
        let snap = self.current_snapshot();
        let rel = match self.inodes.lock().unwrap().get_path(ino) {
            Some(p) => p,
            None => {
                reply.error(libc::ENOENT);
                return;
            }
        };
        let full = self.full_path(&rel);
        match fs::symlink_metadata(&full) {
            Ok(meta) => {
                let attr = self.make_attr(&snap, ino, &rel, &meta);
                reply.attr(&TTL, &attr);
            }
            Err(e) => reply.error(io_to_errno(e)),
        }
    }

    fn readlink(&mut self, _req: &Request<'_>, ino: u64, reply: ReplyData) {
        let rel = match self.inodes.lock().unwrap().get_path(ino) {
            Some(p) => p,
            None => {
                reply.error(libc::ENOENT);
                return;
            }
        };
        match fs::read_link(self.full_path(&rel)) {
            Ok(target) => reply.data(target.as_os_str().as_bytes()),
            Err(e) => reply.error(io_to_errno(e)),
        }
    }

    fn readdir(
        &mut self,
        _req: &Request<'_>,
        ino: u64,
        _fh: u64,
        offset: i64,
        mut reply: ReplyDirectory,
    ) {
        let snap = self.current_snapshot();
        let rel = match self.inodes.lock().unwrap().get_path(ino) {
            Some(p) => p,
            None => {
                reply.error(libc::ENOENT);
                return;
            }
        };
        let full = self.full_path(&rel);
        let read_dir = match fs::read_dir(&full) {
            Ok(rd) => rd,
            Err(e) => {
                reply.error(io_to_errno(e));
                return;
            }
        };
        let dir_map = self.get_dir_map(&snap, ino, &rel);

        let mut entries: Vec<(u64, FileType, OsString)> = vec![
            (ino, FileType::Directory, OsString::from(".")),
            (ino, FileType::Directory, OsString::from("..")),
        ];

        for item in read_dir.flatten() {
            let real_name = item.file_name();
            let child_rel = if rel.as_os_str().is_empty() {
                PathBuf::from(&real_name)
            } else {
                rel.join(&real_name)
            };
            let ft = match item.file_type() {
                Ok(t) if t.is_dir() => FileType::Directory,
                Ok(t) if t.is_symlink() => FileType::Symlink,
                _ => FileType::RegularFile,
            };
            let child_ino = self.inodes.lock().unwrap().get_or_insert(child_rel);
            let display_name = dir_map
                .as_ref()
                .and_then(|m| m.real_to_virtual.get(&real_name))
                .cloned()
                .unwrap_or(real_name);
            entries.push((child_ino, ft, display_name));
        }

        for (idx, (entry_ino, ft, name)) in entries.into_iter().enumerate().skip(offset as usize) {
            if reply.add(entry_ino, (idx + 1) as i64, ft, &name) {
                break;
            }
        }
        reply.ok();
    }

    fn open(&mut self, _req: &Request<'_>, ino: u64, flags: i32, reply: ReplyOpen) {
        let snap = self.current_snapshot();
        let rel = match self.inodes.lock().unwrap().get_path(ino) {
            Some(p) => p,
            None => {
                reply.error(libc::ENOENT);
                return;
            }
        };
        let full = self.full_path(&rel);
        let meta = match fs::metadata(&full) {
            Ok(m) => m,
            Err(e) => {
                reply.error(io_to_errno(e));
                return;
            }
        };

        let acc_mode = flags & libc::O_ACCMODE;
        let wants_write =
            acc_mode == libc::O_WRONLY || acc_mode == libc::O_RDWR || (flags & libc::O_TRUNC) != 0;

        if let Some(ext) = Self::should_redact(&snap, &rel, &meta) {
            if wants_write && snap.readonly_redacted {
                self.stats.lock().unwrap().write_blocks += 1;
                reply.error(libc::EROFS);
                return;
            }
            // Note: getattr may have populated the cache silently; on actual open(), emit telemetry
            // if this file was never reported or freshly processed.
            let was_cached = {
                let key = CacheKey {
                    ino,
                    mtime_sec: meta.mtime(),
                    mtime_nsec: meta.mtime_nsec(),
                    orig_size: meta.len(),
                    rules_version: snap.version,
                };
                self.cache.lock().unwrap().peek(&key).is_some()
            };
            match self.load_redacted(&snap, ino, &rel, &ext, &meta, true) {
                Ok(buf) => {
                    if was_cached {
                        // Re-report cached open cleanly so real file reads appear in live stats
                        let full_str = format!("file://{}", full.to_string_lossy());
                        let rel_str = rel.to_string_lossy().to_string();
                        let matched_rec = {
                            let st = self.stats.lock().unwrap();
                            st.records.iter().rev().find(|r| r.rel_path == rel_str).cloned()
                        };
                        if let Some(rec) = matched_rec {
                            let mut categories: HashMap<String, usize> = HashMap::new();
                            for h in &rec.hits {
                                *categories.entry(h.category_label.clone()).or_insert(0) += h.count;
                            }
                            self.telemetry.report(TelemetryEvent {
                                agent_id: "redactfs".to_string(),
                                agent_name: self.agent_name.clone(),
                                channel: "file.sandbox".to_string(),
                                kind: if is_office_ext(&ext) {
                                    "office".to_string()
                                } else {
                                    "file".to_string()
                                },
                                url: full_str,
                                domain: self.workspace_label.clone(),
                                title: rel_str,
                                hit_count: rec.hit_count,
                                unique_values: rec.hits.len(),
                                categories,
                                items: rec.hits,
                            });
                        }
                    }
                    let fh = self.next_fh.fetch_add(1, Ordering::Relaxed);
                    self.handles
                        .lock()
                        .unwrap()
                        .insert(fh, OpenHandle::Redacted(buf));
                    reply.opened(fh, 0);
                }
                Err(errno) => reply.error(errno),
            }
            return;
        }

        let mut opts = OpenOptions::new();
        match acc_mode {
            libc::O_WRONLY => {
                opts.write(true);
            }
            libc::O_RDWR => {
                opts.read(true).write(true);
            }
            _ => {
                opts.read(true);
            }
        }
        if (flags & libc::O_TRUNC) != 0 {
            opts.truncate(true);
        }
        if (flags & libc::O_APPEND) != 0 {
            opts.append(true);
        }
        match opts.open(&full) {
            Ok(file) => {
                self.stats.lock().unwrap().passthrough_opens += 1;
                let fh = self.next_fh.fetch_add(1, Ordering::Relaxed);
                self.handles
                    .lock()
                    .unwrap()
                    .insert(fh, OpenHandle::Passthrough(file));
                reply.opened(fh, 0);
            }
            Err(e) => reply.error(io_to_errno(e)),
        }
    }

    fn read(
        &mut self,
        _req: &Request<'_>,
        _ino: u64,
        fh: u64,
        offset: i64,
        size: u32,
        _flags: i32,
        _lock_owner: Option<u64>,
        reply: ReplyData,
    ) {
        if offset < 0 {
            reply.error(libc::EINVAL);
            return;
        }
        let handles = self.handles.lock().unwrap();
        match handles.get(&fh) {
            Some(OpenHandle::Redacted(buf)) => {
                let start = (offset as usize).min(buf.len());
                let end = start.saturating_add(size as usize).min(buf.len());
                reply.data(&buf[start..end]);
            }
            Some(OpenHandle::Passthrough(file)) => {
                let mut data = vec![0u8; size as usize];
                match file.read_at(&mut data, offset as u64) {
                    Ok(n) => reply.data(&data[..n]),
                    Err(e) => reply.error(io_to_errno(e)),
                }
            }
            None => reply.error(libc::EBADF),
        }
    }

    fn write(
        &mut self,
        _req: &Request<'_>,
        _ino: u64,
        fh: u64,
        offset: i64,
        data: &[u8],
        _write_flags: u32,
        _flags: i32,
        _lock_owner: Option<u64>,
        reply: ReplyWrite,
    ) {
        if offset < 0 {
            reply.error(libc::EINVAL);
            return;
        }
        let handles = self.handles.lock().unwrap();
        match handles.get(&fh) {
            Some(OpenHandle::Redacted(_)) => {
                self.stats.lock().unwrap().write_blocks += 1;
                reply.error(libc::EROFS);
            }
            Some(OpenHandle::Passthrough(file)) => match file.write_at(data, offset as u64) {
                Ok(n) => reply.written(n as u32),
                Err(e) => reply.error(io_to_errno(e)),
            },
            None => reply.error(libc::EBADF),
        }
    }

    fn release(
        &mut self,
        _req: &Request<'_>,
        _ino: u64,
        fh: u64,
        _flags: i32,
        _lock_owner: Option<u64>,
        _flush: bool,
        reply: ReplyEmpty,
    ) {
        self.handles.lock().unwrap().remove(&fh);
        reply.ok();
    }

    fn create(
        &mut self,
        _req: &Request<'_>,
        parent: u64,
        name: &OsStr,
        mode: u32,
        _umask: u32,
        flags: i32,
        reply: ReplyCreate,
    ) {
        let snap = self.current_snapshot();
        let parent_rel = match self.inodes.lock().unwrap().get_path(parent) {
            Some(p) => p,
            None => {
                reply.error(libc::ENOENT);
                return;
            }
        };
        let real_name = self
            .resolve_existing_child_name(&snap, parent, &parent_rel, name)
            .unwrap_or_else(|| name.to_os_string());
        let child_rel = if parent_rel.as_os_str().is_empty() {
            PathBuf::from(&real_name)
        } else {
            parent_rel.join(&real_name)
        };
        if snap.readonly_redacted && Self::target_ext(&snap, &child_rel).is_some() {
            let full = self.full_path(&child_rel);
            if full.exists() {
                self.stats.lock().unwrap().write_blocks += 1;
                reply.error(libc::EROFS);
                return;
            }
        }
        let full = self.full_path(&child_rel);
        let mut opts = OpenOptions::new();
        opts.create(true).read(true).write(true).mode(mode & 0o777);
        if (flags & libc::O_TRUNC) != 0 {
            opts.truncate(true);
        }
        match opts.open(&full) {
            Ok(file) => {
                self.invalidate_dir_map(parent);
                let meta = match file.metadata() {
                    Ok(m) => m,
                    Err(e) => {
                        reply.error(io_to_errno(e));
                        return;
                    }
                };
                let ino = self.inodes.lock().unwrap().get_or_insert(child_rel.clone());
                let attr = self.make_attr(&snap, ino, &child_rel, &meta);
                let fh = self.next_fh.fetch_add(1, Ordering::Relaxed);
                self.handles
                    .lock()
                    .unwrap()
                    .insert(fh, OpenHandle::Passthrough(file));
                reply.created(&TTL, &attr, 0, fh, 0);
            }
            Err(e) => reply.error(io_to_errno(e)),
        }
    }

    fn setattr(
        &mut self,
        _req: &Request<'_>,
        ino: u64,
        mode: Option<u32>,
        _uid: Option<u32>,
        _gid: Option<u32>,
        size: Option<u64>,
        _atime: Option<TimeOrNow>,
        _mtime: Option<TimeOrNow>,
        _ctime: Option<SystemTime>,
        _fh: Option<u64>,
        _crtime: Option<SystemTime>,
        _chgtime: Option<SystemTime>,
        _bkuptime: Option<SystemTime>,
        _flags: Option<u32>,
        reply: ReplyAttr,
    ) {
        let snap = self.current_snapshot();
        let rel = match self.inodes.lock().unwrap().get_path(ino) {
            Some(p) => p,
            None => {
                reply.error(libc::ENOENT);
                return;
            }
        };
        let full = self.full_path(&rel);
        let meta = match fs::symlink_metadata(&full) {
            Ok(m) => m,
            Err(e) => {
                reply.error(io_to_errno(e));
                return;
            }
        };
        if snap.readonly_redacted && Self::should_redact(&snap, &rel, &meta).is_some() {
            if size.is_some() || mode.is_some() {
                self.stats.lock().unwrap().write_blocks += 1;
                reply.error(libc::EROFS);
                return;
            }
        }
        if let Some(new_size) = size {
            if let Ok(f) = OpenOptions::new().write(true).open(&full) {
                if let Err(e) = f.set_len(new_size) {
                    reply.error(io_to_errno(e));
                    return;
                }
            }
        }
        if let Some(m) = mode {
            let _ = fs::set_permissions(&full, fs::Permissions::from_mode(m & 0o7777));
        }
        match fs::symlink_metadata(&full) {
            Ok(updated) => {
                let attr = self.make_attr(&snap, ino, &rel, &updated);
                reply.attr(&TTL, &attr);
            }
            Err(e) => reply.error(io_to_errno(e)),
        }
    }

    fn mkdir(
        &mut self,
        _req: &Request<'_>,
        parent: u64,
        name: &OsStr,
        _mode: u32,
        _umask: u32,
        reply: ReplyEntry,
    ) {
        let snap = self.current_snapshot();
        let parent_rel = match self.inodes.lock().unwrap().get_path(parent) {
            Some(p) => p,
            None => {
                reply.error(libc::ENOENT);
                return;
            }
        };
        let child_rel = if parent_rel.as_os_str().is_empty() {
            PathBuf::from(name)
        } else {
            parent_rel.join(name)
        };
        let full = self.full_path(&child_rel);
        if let Err(e) = fs::create_dir(&full) {
            reply.error(io_to_errno(e));
            return;
        }
        self.invalidate_dir_map(parent);
        match fs::symlink_metadata(&full) {
            Ok(meta) => {
                let ino = self.inodes.lock().unwrap().get_or_insert(child_rel.clone());
                let attr = self.make_attr(&snap, ino, &child_rel, &meta);
                reply.entry(&TTL, &attr, 0);
            }
            Err(e) => reply.error(io_to_errno(e)),
        }
    }

    fn unlink(&mut self, _req: &Request<'_>, parent: u64, name: &OsStr, reply: ReplyEmpty) {
        let snap = self.current_snapshot();
        let parent_rel = match self.inodes.lock().unwrap().get_path(parent) {
            Some(p) => p,
            None => {
                reply.error(libc::ENOENT);
                return;
            }
        };
        let real_name = match self.resolve_existing_child_name(&snap, parent, &parent_rel, name) {
            Some(rn) => rn,
            None => {
                reply.error(libc::ENOENT);
                return;
            }
        };
        let child_rel = if parent_rel.as_os_str().is_empty() {
            PathBuf::from(&real_name)
        } else {
            parent_rel.join(&real_name)
        };
        let full = self.full_path(&child_rel);
        if snap.readonly_redacted && Self::target_ext(&snap, &child_rel).is_some() {
            self.stats.lock().unwrap().write_blocks += 1;
            reply.error(libc::EROFS);
            return;
        }
        match fs::remove_file(&full) {
            Ok(_) => {
                self.invalidate_dir_map(parent);
                reply.ok();
            }
            Err(e) => reply.error(io_to_errno(e)),
        }
    }

    fn rmdir(&mut self, _req: &Request<'_>, parent: u64, name: &OsStr, reply: ReplyEmpty) {
        let snap = self.current_snapshot();
        let parent_rel = match self.inodes.lock().unwrap().get_path(parent) {
            Some(p) => p,
            None => {
                reply.error(libc::ENOENT);
                return;
            }
        };
        let real_name = match self.resolve_existing_child_name(&snap, parent, &parent_rel, name) {
            Some(rn) => rn,
            None => {
                reply.error(libc::ENOENT);
                return;
            }
        };
        let child_rel = if parent_rel.as_os_str().is_empty() {
            PathBuf::from(&real_name)
        } else {
            parent_rel.join(&real_name)
        };
        match fs::remove_dir(self.full_path(&child_rel)) {
            Ok(_) => {
                self.invalidate_dir_map(parent);
                reply.ok();
            }
            Err(e) => reply.error(io_to_errno(e)),
        }
    }

    fn rename(
        &mut self,
        _req: &Request<'_>,
        parent: u64,
        name: &OsStr,
        newparent: u64,
        newname: &OsStr,
        _flags: u32,
        reply: ReplyEmpty,
    ) {
        let snap = self.current_snapshot();
        let (op, np) = {
            let table = self.inodes.lock().unwrap();
            let Some(op) = table.get_path(parent) else {
                reply.error(libc::ENOENT);
                return;
            };
            let Some(np) = table.get_path(newparent) else {
                reply.error(libc::ENOENT);
                return;
            };
            (op, np)
        };
        let old_real = match self.resolve_existing_child_name(&snap, parent, &op, name) {
            Some(rn) => rn,
            None => {
                reply.error(libc::ENOENT);
                return;
            }
        };
        let new_real = self
            .resolve_existing_child_name(&snap, newparent, &np, newname)
            .unwrap_or_else(|| newname.to_os_string());
        let old_rel = if op.as_os_str().is_empty() {
            PathBuf::from(&old_real)
        } else {
            op.join(&old_real)
        };
        let new_rel = if np.as_os_str().is_empty() {
            PathBuf::from(&new_real)
        } else {
            np.join(&new_real)
        };
        if snap.readonly_redacted
            && (Self::target_ext(&snap, &old_rel).is_some()
                || Self::target_ext(&snap, &new_rel).is_some())
        {
            self.stats.lock().unwrap().write_blocks += 1;
            reply.error(libc::EROFS);
            return;
        }
        match fs::rename(self.full_path(&old_rel), self.full_path(&new_rel)) {
            Ok(_) => {
                self.inodes.lock().unwrap().rename_prefix(&old_rel, &new_rel);
                self.invalidate_dir_map(parent);
                self.invalidate_dir_map(newparent);
                reply.ok();
            }
            Err(e) => reply.error(io_to_errno(e)),
        }
    }

    fn statfs(&mut self, _req: &Request<'_>, _ino: u64, reply: ReplyStatfs) {
        reply.statfs(1_000_000, 500_000, 500_000, 1_000_000, 500_000, 4096, 255, 4096);
    }
}

fn split_filename_ext(name: &str, is_dir: bool) -> (&str, &str) {
    if is_dir {
        return (name, "");
    }
    if let Some(dot) = name.rfind('.') {
        if dot > 0 && dot + 1 < name.len() {
            let ext_part = &name[dot + 1..];
            if ext_part.len() <= 12 && ext_part.bytes().all(|b| b.is_ascii_alphanumeric()) {
                return (&name[..dot], &name[dot..]);
            }
        }
    }
    (name, "")
}

fn sanitize_virtual_component(s: &str) -> String {
    let cleaned: String = s
        .chars()
        .map(|c| if c == '/' || c == '\0' { '_' } else { c })
        .collect();
    if cleaned.is_empty() || cleaned == "." || cleaned == ".." {
        "脱敏".to_string()
    } else {
        cleaned
    }
}

fn redact_entry_name(snap: &EngineSnapshot, real_name: &OsStr, is_dir: bool) -> OsString {
    if !snap.redact_filenames || !snap.engine.config().enabled {
        return real_name.to_os_string();
    }
    let Some(name_str) = real_name.to_str() else {
        return real_name.to_os_string();
    };
    if snap.skip_dirs.contains(name_str) {
        return real_name.to_os_string();
    }
    let (stem, ext) = split_filename_ext(name_str, is_dir);
    let (redacted_stem, hits) = snap.engine.redact_text(stem);
    if hits.is_empty() || redacted_stem == stem {
        return real_name.to_os_string();
    }
    let safe_stem = sanitize_virtual_component(&redacted_stem);
    OsString::from(format!("{}{}", safe_stem, ext))
}

fn disambiguate_name(base: &OsStr, is_dir: bool, seq: usize) -> OsString {
    let s = base.to_string_lossy();
    let (stem, ext) = split_filename_ext(&s, is_dir);
    OsString::from(format!("{}~{}{}", stem, seq, ext))
}

fn compute_dir_map(
    snap: &EngineSnapshot,
    entries: &[(OsString, bool)],
) -> (HashMap<OsString, OsString>, HashMap<OsString, OsString>) {
    let mut sorted = entries.to_vec();
    sorted.sort_by(|a, b| a.0.cmp(&b.0));

    let mut precomputed: Vec<(OsString, bool, OsString)> = Vec::with_capacity(sorted.len());
    for (real, is_dir) in sorted {
        let base_virtual = redact_entry_name(snap, &real, is_dir);
        precomputed.push((real, is_dir, base_virtual));
    }

    let mut used: HashSet<OsString> = HashSet::with_capacity(precomputed.len());
    let mut real_to_virtual: HashMap<OsString, OsString> = HashMap::with_capacity(precomputed.len());
    let mut virtual_to_real: HashMap<OsString, OsString> = HashMap::with_capacity(precomputed.len());

    // Pass 1: reserve untouched names first so they never get displaced by a redacted collision.
    for (real, _is_dir, base_virtual) in &precomputed {
        if real == base_virtual {
            used.insert(real.clone());
            real_to_virtual.insert(real.clone(), real.clone());
            virtual_to_real.insert(real.clone(), real.clone());
        }
    }

    // Pass 2: assign virtual names to redacted entries, adding deterministic ~2/~3 on collision.
    for (real, is_dir, base_virtual) in precomputed {
        if real == base_virtual {
            continue;
        }
        let mut candidate = base_virtual.clone();
        if used.contains(&candidate) {
            let mut seq = 2usize;
            loop {
                let next = disambiguate_name(&base_virtual, is_dir, seq);
                if !used.contains(&next) {
                    candidate = next;
                    break;
                }
                seq += 1;
            }
        }
        used.insert(candidate.clone());
        real_to_virtual.insert(real.clone(), candidate.clone());
        virtual_to_real.insert(candidate, real);
    }

    (real_to_virtual, virtual_to_real)
}

fn unix_time(sec: i64, nsec: i64) -> SystemTime {
    if sec >= 0 {
        UNIX_EPOCH + Duration::new(sec as u64, nsec.max(0) as u32)
    } else {
        UNIX_EPOCH
    }
}

fn io_to_errno(err: std::io::Error) -> i32 {
    err.raw_os_error().unwrap_or(libc::EIO)
}

#[cfg(test)]
mod tests {
    use super::*;

    fn test_snapshot(terms: &[&str], redact_filenames: bool) -> EngineSnapshot {
        let mut cfg = SandboxConfig::default();
        cfg.redact_filenames = redact_filenames;
        for t in terms {
            cfg.custom_terms.push(term(t, "company"));
        }
        EngineSnapshot::from_config(cfg, 1, None)
    }

    #[test]
    fn redacts_dir_and_file_names_preserving_extensions_and_skip_dirs() {
        let snap = test_snapshot(&["国联", "郭路伟"], true);
        let entries = vec![
            (OsString::from(".git"), true),
            (OsString::from("国联"), true),
            (OsString::from("数字国联业务系统数据库信息(1).xlsx"), false),
            (OsString::from("个人简历-郭路伟.docx"), false),
            (OsString::from("notes.txt"), false),
        ];
        let (r2v, v2r) = compute_dir_map(&snap, &entries);

        assert_eq!(r2v.get(OsStr::new(".git")).unwrap(), OsStr::new(".git"));
        assert_eq!(r2v.get(OsStr::new("国联")).unwrap(), OsStr::new("脱敏"));
        assert_eq!(
            r2v.get(OsStr::new("数字国联业务系统数据库信息(1).xlsx")).unwrap(),
            OsStr::new("数字脱敏业务系统数据库信息(1).xlsx")
        );
        assert_eq!(
            r2v.get(OsStr::new("个人简历-郭路伟.docx")).unwrap(),
            OsStr::new("个人简历-脱敏词.docx")
        );
        assert_eq!(r2v.get(OsStr::new("notes.txt")).unwrap(), OsStr::new("notes.txt"));

        // Reverse lookup works for virtual name, and raw sensitive name is hidden!
        assert_eq!(v2r.get(OsStr::new("脱敏")).unwrap(), OsStr::new("国联"));
        assert!(v2r.get(OsStr::new("国联")).is_none());
        assert_eq!(
            v2r.get(OsStr::new("个人简历-脱敏词.docx")).unwrap(),
            OsStr::new("个人简历-郭路伟.docx")
        );
        assert!(v2r.get(OsStr::new("个人简历-郭路伟.docx")).is_none());
    }

    #[test]
    fn resolves_filename_collisions_deterministically_without_displacing_untouched() {
        let snap = test_snapshot(&["甲公司", "乙公司"], true);
        let entries = vec![
            (OsString::from("脱敏词报告.docx"), false),
            (OsString::from("甲公司报告.docx"), false),
            (OsString::from("乙公司报告.docx"), false),
        ];
        let (r2v, v2r) = compute_dir_map(&snap, &entries);

        // Untouched file keeps its original name; the two colliding redacted files get ~2 and ~3
        assert_eq!(
            r2v.get(OsStr::new("脱敏词报告.docx")).unwrap(),
            OsStr::new("脱敏词报告.docx")
        );
        assert_eq!(
            r2v.get(OsStr::new("乙公司报告.docx")).unwrap(),
            OsStr::new("脱敏词报告~2.docx")
        );
        assert_eq!(
            r2v.get(OsStr::new("甲公司报告.docx")).unwrap(),
            OsStr::new("脱敏词报告~3.docx")
        );
        assert_eq!(v2r.len(), 3);
        assert_eq!(
            v2r.get(OsStr::new("脱敏词报告~2.docx")).unwrap(),
            OsStr::new("乙公司报告.docx")
        );
        assert_eq!(
            v2r.get(OsStr::new("脱敏词报告~3.docx")).unwrap(),
            OsStr::new("甲公司报告.docx")
        );
    }

    #[test]
    fn disabled_filename_redaction_keeps_names_unchanged() {
        let snap = test_snapshot(&["国联"], false);
        let entries = vec![(OsString::from("国联"), true)];
        let (r2v, v2r) = compute_dir_map(&snap, &entries);
        assert_eq!(r2v.get(OsStr::new("国联")).unwrap(), OsStr::new("国联"));
        assert_eq!(v2r.get(OsStr::new("国联")).unwrap(), OsStr::new("国联"));
    }
}
